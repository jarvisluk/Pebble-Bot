package ai.pebble.android.ui.desktop

import ai.pebble.android.data.HubJson
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.WorkspaceFileContent
import ai.pebble.android.data.XlsxWorkbook
import ai.pebble.android.ui.chat.MarkdownText
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.copyToClipboard
import android.annotation.SuppressLint
import android.graphics.Bitmap
import android.graphics.pdf.PdfRenderer
import android.media.MediaPlayer
import android.net.Uri
import android.os.ParcelFileDescriptor
import android.webkit.WebResourceRequest
import android.webkit.WebView
import android.webkit.WebViewClient
import android.widget.MediaController
import android.widget.VideoView
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.gestures.detectTransformGestures
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.aspectRatio
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Slider
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableFloatStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import coil3.compose.SubcomposeAsyncImage
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import org.json.JSONTokener
import java.io.File

private const val MAX_SEARCH_MATCHES = 10_000
private const val FIND_DEBOUNCE_MS = 120L

private data class LineMatchSpan(
    val globalIndex: Int,
    val start: Int,
    val end: Int,
)

private data class SearchIndex(
    val total: Int = 0,
    val matchLines: List<Int> = emptyList(),
    val byLine: Map<Int, List<LineMatchSpan>> = emptyMap(),
)

internal data class CsvTableData(
    val rows: List<List<String>> = emptyList(),
    val colCount: Int = 0,
)

private val HTML_EXTS = setOf("html", "htm")
private val CSV_EXTS = setOf("csv", "tsv")
private val DIFF_EXTS = setOf("diff", "patch")
private val MD_EXTS = setOf("md", "markdown")
private val AUDIO_EXTS = setOf("mp3", "wav", "m4a", "ogg", "flac", "aac", "opus")
private val VIDEO_EXTS = setOf("mp4", "mov", "webm", "mkv", "m4v", "avi")
private val IMAGE_EXTS = setOf("png", "jpg", "jpeg", "gif", "webp", "bmp")
private val SOURCE_CONTROL_KINDS = setOf("code", "text", "diff", "html", "svg", "markdown", "csv")

internal fun effectivePreviewKind(preview: WorkspaceFileContent): String {
    val rawKind = preview.kind.trim().lowercase()
    if (rawKind.isNotEmpty() && rawKind != "text" && rawKind != "binary") return rawKind
    val ext = (preview.path.ifEmpty { preview.name }).substringAfterLast('.', "").lowercase()
    val mt = preview.mimeType.lowercase()
    return when {
        ext == "svg" || "image/svg" in mt -> "svg"
        ext in HTML_EXTS || "text/html" in mt -> "html"
        ext in CSV_EXTS || "text/csv" in mt || "tab-separated-values" in mt -> "csv"
        ext == "xlsx" || "spreadsheetml" in mt -> "xlsx"
        ext in DIFF_EXTS || "text/x-diff" in mt || "text/x-patch" in mt -> "diff"
        ext in MD_EXTS || "text/markdown" in mt -> "markdown"
        ext == "pdf" || mt == "application/pdf" -> "pdf"
        ext in AUDIO_EXTS || mt.startsWith("audio/") -> "audio"
        ext in VIDEO_EXTS || mt.startsWith("video/") -> "video"
        ext in IMAGE_EXTS || mt.startsWith("image/") -> "image"
        rawKind == "binary" -> "binary"
        SyntaxHighlighter.normalizeLang(preview.language, preview.path, preview.mimeType).isNotEmpty() -> "code"
        else -> rawKind.ifEmpty { "text" }
    }
}

private fun isJsonFile(preview: WorkspaceFileContent, lang: String): Boolean {
    if (lang == "json") return true
    val ext = (preview.path.ifEmpty { preview.name }).substringAfterLast('.', "").lowercase()
    return ext == "json" || ext == "jsonc" || "json" in preview.mimeType.lowercase()
}

private fun tryPrettyJson(raw: String): String? = runCatching {
    when (val parsed = JSONTokener(raw.trim()).nextValue()) {
        is JSONObject -> parsed.toString(2)
        is JSONArray -> parsed.toString(2)
        else -> null
    }
}.getOrNull()

private fun buildSearchIndex(lines: List<String>, query: String): SearchIndex {
    if (query.isEmpty() || lines.isEmpty()) return SearchIndex()
    val matchLines = mutableListOf<Int>()
    val byLine = HashMap<Int, MutableList<LineMatchSpan>>()
    var total = 0
    val qLen = query.length
    for (lineIdx in lines.indices) {
        if (total >= MAX_SEARCH_MATCHES) break
        val line = lines[lineIdx]
        if (line.length < qLen) continue
        var col = 0
        val limit = line.length - qLen
        while (col <= limit && total < MAX_SEARCH_MATCHES) {
            val found = line.indexOf(query, startIndex = col, ignoreCase = true)
            if (found < 0) break
            byLine.getOrPut(lineIdx) { mutableListOf() }.add(
                LineMatchSpan(globalIndex = total, start = found, end = found + qLen),
            )
            matchLines.add(lineIdx)
            total += 1
            col = found + qLen
        }
    }
    return SearchIndex(total = total, matchLines = matchLines, byLine = byLine)
}

private fun applyLineMatchStyles(
    base: AnnotatedString,
    spans: List<LineMatchSpan>?,
    activeMatchIdx: Int,
    matchStyle: SpanStyle,
    activeStyle: SpanStyle,
): AnnotatedString {
    if (spans.isNullOrEmpty()) return base
    return buildAnnotatedString {
        append(base)
        for (span in spans) {
            if (span.end <= base.length) {
                addStyle(if (span.globalIndex == activeMatchIdx) activeStyle else matchStyle, span.start, span.end)
            }
        }
    }
}

private fun gutterWidthFor(lineCount: Int): Dp {
    val digits = lineCount.coerceAtLeast(1).toString().length
    return (digits * 8 + 10).coerceAtLeast(28).dp
}

@Composable
internal fun RichFilePreviewContent(
    store: PebbleStore,
    preview: WorkspaceFileContent,
    imageUrl: String?,
    rawUrl: String?,
    onShare: () -> Unit,
    onLoadFullFile: (() -> Unit)? = null,
    loadingFullFile: Boolean = false,
    onDownloadTempFile: (suspend () -> File)? = null,
    onToast: (String) -> Unit = {},
    modifier: Modifier = Modifier,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val fileKey = preview.path.ifEmpty { preview.name }
    val kind = remember(preview.kind, preview.path, preview.name, preview.mimeType, preview.language) {
        effectivePreviewKind(preview)
    }
    val resolvedLang = remember(preview.language, fileKey, preview.mimeType, kind) {
        if (kind == "diff") "diff"
        else SyntaxHighlighter.normalizeLang(preview.language, fileKey, preview.mimeType)
    }
    val isJson = remember(preview.path, preview.name, preview.mimeType, resolvedLang) {
        isJsonFile(preview, resolvedLang)
    }
    val hasModeToggle = kind == "html" || kind == "svg" || kind == "markdown" || kind == "csv"
    val supportsSourceControls = kind in SOURCE_CONTROL_KINDS

    var showSource by remember(preview.path, kind) { mutableStateOf(false) }
    var prettyJson by remember(preview.path) { mutableStateOf(false) }
    var wordWrap by remember(preview.path) { mutableStateOf(false) }
    var showLineNumbers by remember(preview.path) { mutableStateOf(true) }
    var findOpen by remember(preview.path) { mutableStateOf(false) }
    var findQuery by remember(preview.path) { mutableStateOf("") }
    var findMatchIdx by remember(preview.path) { mutableIntStateOf(0) }

    val rawContent = preview.content.orEmpty()
    var formattedJson by remember(rawContent, isJson) { mutableStateOf<String?>(null) }
    LaunchedEffect(rawContent, isJson) {
        formattedJson = if (isJson) {
            withContext(Dispatchers.Default) { tryPrettyJson(rawContent) }
        } else null
    }
    var xlsxWorkbook by remember(rawContent, kind) { mutableStateOf<XlsxWorkbook?>(null) }
    var xlsxLoaded by remember(rawContent, kind) { mutableStateOf(kind != "xlsx") }
    var xlsxSheetIdx by remember(preview.path, rawContent) { mutableIntStateOf(0) }
    LaunchedEffect(rawContent, kind) {
        if (kind == "xlsx") {
            xlsxLoaded = false
            xlsxWorkbook = withContext(Dispatchers.Default) {
                runCatching { HubJson.decodeFromString(XlsxWorkbook.serializer(), rawContent) }.getOrNull()
            }
            xlsxLoaded = true
        } else {
            xlsxWorkbook = null
            xlsxLoaded = true
        }
    }

    val displaySource = if (isJson && prettyJson && formattedJson != null) formattedJson!! else rawContent
    val showingSourceText = (kind == "code" || kind == "text" || kind == "diff") || (hasModeToggle && showSource)
    val lines = remember(displaySource) { displaySource.split('\n') }

    var searchIndex by remember(displaySource) { mutableStateOf(SearchIndex()) }
    LaunchedEffect(lines, findQuery, findOpen) {
        if (!findOpen || findQuery.isEmpty()) {
            searchIndex = SearchIndex()
            return@LaunchedEffect
        }
        delay(FIND_DEBOUNCE_MS)
        searchIndex = withContext(Dispatchers.Default) { buildSearchIndex(lines, findQuery) }
    }
    val clampedMatchIdx = if (searchIndex.total == 0) 0 else findMatchIdx.coerceIn(0, searchIndex.total - 1)
    val activeMatchLine = if (findOpen && searchIndex.matchLines.isNotEmpty()) searchIndex.matchLines[clampedMatchIdx] else -1

    Column(modifier = modifier.fillMaxSize()) {
        if (preview.truncated == true) {
            val activeSheet = xlsxWorkbook?.sheets?.takeIf { it.isNotEmpty() }?.let { sheets ->
                sheets[xlsxSheetIdx.coerceIn(0, sheets.lastIndex)]
            }
            val shownRows = activeSheet?.rows?.size ?: 0
            val shownCols = activeSheet?.rows?.maxOfOrNull { it.size } ?: activeSheet?.totalCols ?: 0
            TruncatedFileBanner(
                store = store,
                kind = kind,
                content = preview.content,
                xlsxShownRows = shownRows,
                xlsxShownCols = shownCols,
                onLoadFullFile = onLoadFullFile,
                loadingFullFile = loadingFullFile,
            )
        }

        if (hasModeToggle || supportsSourceControls) {
            PreviewToolbar(
                store = store,
                kind = kind,
                hasModeToggle = hasModeToggle,
                showSource = showSource,
                onShowSourceChange = { showSource = it },
                showingSourceText = showingSourceText,
                showJsonToggle = showingSourceText && isJson && formattedJson != null,
                prettyJson = prettyJson,
                onTogglePrettyJson = { prettyJson = !prettyJson },
                showLineNumbers = showLineNumbers,
                onToggleLineNumbers = { showLineNumbers = !showLineNumbers },
                wordWrap = wordWrap,
                onToggleWordWrap = { wordWrap = !wordWrap },
                findOpen = findOpen,
                onToggleFind = {
                    findOpen = !findOpen
                    if (!findOpen) findQuery = ""
                },
                onCopy = {
                    copyToClipboard(context, displaySource)
                    onToast(store.t("contentCopied"))
                },
            )
            HorizontalDivider(thickness = 0.5.dp, color = p.s2)
        }

        if (showingSourceText && findOpen) {
            FindInFileBar(
                store = store,
                query = findQuery,
                onQueryChange = { findQuery = it; findMatchIdx = 0 },
                matchCount = searchIndex.total,
                currentMatchIdx = clampedMatchIdx,
                onPrev = {
                    if (searchIndex.total > 0) findMatchIdx = (clampedMatchIdx - 1 + searchIndex.total) % searchIndex.total
                },
                onNext = {
                    if (searchIndex.total > 0) findMatchIdx = (clampedMatchIdx + 1) % searchIndex.total
                },
                onClose = { findOpen = false; findQuery = "" },
            )
        }

        Box(modifier = Modifier.weight(1f).fillMaxWidth()) {
            when {
                kind == "image" && imageUrl != null -> ZoomableImagePreview(
                    url = imageUrl,
                    contentDescription = preview.name,
                    resetLabel = store.t("zoomReset"),
                    errorLabel = store.t("downloadFailed"),
                )
                kind == "markdown" && !showSource -> Column(
                    modifier = Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(16.dp),
                ) {
                    MarkdownText(text = rawContent)
                }
                kind == "html" && !showSource -> SandboxedWebView(html = rawContent, isSvg = false, dark = p.dark)
                kind == "svg" && !showSource -> SandboxedWebView(html = rawContent, isSvg = true, dark = p.dark)
                kind == "csv" && !showSource -> CsvTablePreview(
                    content = rawContent,
                    delimiter = if (fileKey.lowercase().endsWith(".tsv")) '\t' else ',',
                )
                kind == "xlsx" -> XlsxWorkbookPreview(
                    store = store,
                    workbook = xlsxWorkbook,
                    loaded = xlsxLoaded,
                    activeSheetIdx = xlsxSheetIdx,
                    onSelectSheet = { xlsxSheetIdx = it },
                )
                kind == "diff" -> VirtualizedLinePreview(
                    lines = lines,
                    lang = "diff",
                    showLineNumbers = showLineNumbers,
                    wordWrap = wordWrap,
                    searchByLine = if (findOpen) searchIndex.byLine else emptyMap(),
                    activeMatchIdx = clampedMatchIdx,
                    activeMatchLine = activeMatchLine,
                    isDiff = true,
                )
                kind == "pdf" -> PdfFilePreview(store = store, onDownloadTempFile = onDownloadTempFile, onShare = onShare)
                kind == "video" -> VideoFilePreview(store = store, url = rawUrl ?: imageUrl, onShare = onShare)
                kind == "audio" -> AudioFilePreview(store = store, url = rawUrl ?: imageUrl, name = preview.name, onShare = onShare)
                showingSourceText -> VirtualizedLinePreview(
                    lines = lines,
                    lang = resolvedLang,
                    showLineNumbers = showLineNumbers,
                    wordWrap = wordWrap,
                    searchByLine = if (findOpen) searchIndex.byLine else emptyMap(),
                    activeMatchIdx = clampedMatchIdx,
                    activeMatchLine = activeMatchLine,
                    isDiff = false,
                )
                else -> BinaryFallbackPreview(store = store, preview = preview, onShare = onShare)
            }
        }
    }
}

@Composable
private fun TruncatedFileBanner(
    store: PebbleStore,
    kind: String,
    content: String?,
    xlsxShownRows: Int = 0,
    xlsxShownCols: Int = 0,
    onLoadFullFile: (() -> Unit)?,
    loadingFullFile: Boolean,
) {
    val p = LocalPalette.current
    val sizeStr = remember(content) { formatByteSize(utf8ByteLength(content)) }
    val hintText = if (kind == "xlsx") {
        store.t("xlsxTruncatedHint", mapOf("rows" to xlsxShownRows, "cols" to xlsxShownCols))
    } else {
        store.t("fileTruncatedHint", mapOf("size" to sizeStr))
    }
    Surface(
        color = p.s1,
        shape = RoundedCornerShape(10.dp),
        modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 6.dp),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(
                text = hintText,
                color = p.text2,
                fontSize = PebbleFont.secondary,
                modifier = Modifier.weight(1f),
            )
            if (onLoadFullFile != null) {
                OutlinedButton(
                    onClick = onLoadFullFile,
                    enabled = !loadingFullFile,
                    contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                ) {
                    if (loadingFullFile) {
                        CircularProgressIndicator(modifier = Modifier.size(14.dp), strokeWidth = 2.dp, color = p.accent)
                    } else {
                        Text(store.t("loadFullFile"), fontSize = PebbleFont.caption, color = p.accent)
                    }
                }
            }
        }
    }
}

@Composable
private fun PreviewToolbar(
    store: PebbleStore,
    kind: String,
    hasModeToggle: Boolean,
    showSource: Boolean,
    onShowSourceChange: (Boolean) -> Unit,
    showingSourceText: Boolean,
    showJsonToggle: Boolean,
    prettyJson: Boolean,
    onTogglePrettyJson: () -> Unit,
    showLineNumbers: Boolean,
    onToggleLineNumbers: () -> Unit,
    wordWrap: Boolean,
    onToggleWordWrap: () -> Unit,
    findOpen: Boolean,
    onToggleFind: () -> Unit,
    onCopy: () -> Unit,
) {
    val p = LocalPalette.current
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .horizontalScroll(rememberScrollState())
            .padding(horizontal = 12.dp, vertical = 6.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        if (hasModeToggle) {
            val primaryLabel = if (kind == "csv") store.t("previewTable") else store.t("previewRendered")
            ToolbarChip(selected = !showSource, label = primaryLabel, onClick = { onShowSourceChange(false) })
            ToolbarChip(selected = showSource, label = store.t("previewSource"), onClick = { onShowSourceChange(true) })
        }
        if (showJsonToggle) {
            ToolbarChip(
                selected = prettyJson,
                label = if (prettyJson) store.t("rawJson") else store.t("formatJson"),
                onClick = onTogglePrettyJson,
            )
        }
        if (showingSourceText) {
            ToolbarChip(selected = showLineNumbers, label = store.t("lineNumbers"), onClick = onToggleLineNumbers)
            ToolbarChip(selected = wordWrap, label = store.t("wordWrap"), onClick = onToggleWordWrap)
            ToolbarChip(selected = findOpen, label = store.t("findInFile"), onClick = onToggleFind)
            IconButton(onClick = onCopy) {
                Icon(
                    painter = painterResource(PebbleIcons.ContentPaste),
                    contentDescription = store.t("copyContent"),
                    tint = p.text2,
                    modifier = Modifier.size(18.dp),
                )
            }
        }
    }
}

@Composable
private fun ToolbarChip(selected: Boolean, label: String, onClick: () -> Unit) {
    FilterChip(
        selected = selected,
        onClick = onClick,
        label = { Text(label, fontSize = PebbleFont.caption) },
    )
}

@Composable
private fun FindInFileBar(
    store: PebbleStore,
    query: String,
    onQueryChange: (String) -> Unit,
    matchCount: Int,
    currentMatchIdx: Int,
    onPrev: () -> Unit,
    onNext: () -> Unit,
    onClose: () -> Unit,
) {
    val p = LocalPalette.current
    Surface(
        color = p.s1,
        modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 6.dp),
        shape = RoundedCornerShape(10.dp),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth().padding(horizontal = 10.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Icon(
                painter = painterResource(PebbleIcons.Search),
                contentDescription = store.t("findInFile"),
                tint = p.mute,
                modifier = Modifier.size(16.dp),
            )
            Box(modifier = Modifier.weight(1f)) {
                if (query.isEmpty()) {
                    Text(
                        text = store.t("findInFilePh"),
                        color = p.mute,
                        fontSize = PebbleFont.secondary,
                        maxLines = 1,
                    )
                }
                BasicTextField(
                    value = query,
                    onValueChange = onQueryChange,
                    singleLine = true,
                    textStyle = TextStyle(color = p.text, fontSize = PebbleFont.secondary, fontFamily = MonoFont),
                    cursorBrush = SolidColor(p.accent),
                    modifier = Modifier.fillMaxWidth(),
                )
            }
            if (query.isNotEmpty()) {
                Text(
                    text = if (matchCount == 0) store.t("findNoMatch")
                    else store.t("findMatches", mapOf("cur" to "${currentMatchIdx + 1}", "total" to "$matchCount")),
                    color = p.text2,
                    fontSize = PebbleFont.caption,
                    fontFamily = MonoFont,
                )
                IconButton(onClick = onPrev, enabled = matchCount > 0) {
                    Icon(painterResource(PebbleIcons.ExpandLess), contentDescription = "Previous", tint = p.text2, modifier = Modifier.size(18.dp))
                }
                IconButton(onClick = onNext, enabled = matchCount > 0) {
                    Icon(painterResource(PebbleIcons.ExpandMore), contentDescription = "Next", tint = p.text2, modifier = Modifier.size(18.dp))
                }
            }
            IconButton(onClick = onClose) {
                Icon(painterResource(PebbleIcons.Close), contentDescription = store.t("close"), tint = p.text2, modifier = Modifier.size(18.dp))
            }
        }
    }
}

@Composable
private fun VirtualizedLinePreview(
    lines: List<String>,
    lang: String,
    showLineNumbers: Boolean,
    wordWrap: Boolean,
    searchByLine: Map<Int, List<LineMatchSpan>>,
    activeMatchIdx: Int,
    activeMatchLine: Int,
    isDiff: Boolean,
) {
    val p = LocalPalette.current
    val listState = rememberLazyListState()
    val hScroll = rememberScrollState()
    val gutterWidth = remember(lines.size) { gutterWidthFor(lines.size) }
    val matchStyle = remember(p.dark) { SpanStyle(background = p.quotaWarn.copy(alpha = 0.28f)) }
    val activeStyle = remember(p.dark) {
        SpanStyle(background = p.quotaWarn, color = p.page, fontWeight = FontWeight.SemiBold)
    }

    LaunchedEffect(activeMatchLine, activeMatchIdx) {
        if (activeMatchLine in lines.indices) {
            listState.animateScrollToItem(activeMatchLine)
        }
    }

    val listContent: @Composable () -> Unit = {
        LazyColumn(
            state = listState,
            modifier = Modifier
                .fillMaxSize()
                .then(if (wordWrap) Modifier else Modifier.horizontalScroll(hScroll)),
            contentPadding = PaddingValues(vertical = 8.dp),
        ) {
            items(
                count = lines.size,
                key = { it },
                contentType = { if (isDiff) "diff_line" else "code_line" },
            ) { idx ->
                val line = lines[idx]
                val baseAnnotated = remember(line, lang, p.dark, isDiff) {
                    if (isDiff) AnnotatedString(line)
                    else SyntaxHighlighter.highlightLine(line, lang, p)
                }
                val lineMatches = searchByLine[idx]
                val rendered = remember(baseAnnotated, lineMatches, activeMatchIdx, p.dark) {
                    applyLineMatchStyles(baseAnnotated, lineMatches, activeMatchIdx, matchStyle, activeStyle)
                }

                val diffBg = if (isDiff) when {
                    line.startsWith("@@") -> p.diffHunkBg
                    line.startsWith("+") && !line.startsWith("+++") -> p.diffAddBg
                    line.startsWith("-") && !line.startsWith("---") -> p.diffDelBg
                    else -> Color.Transparent
                } else Color.Transparent

                val textColor = if (isDiff) when {
                    line.startsWith("@@") -> p.synFunc
                    line.startsWith("+++") || line.startsWith("---") || line.startsWith("diff ") || line.startsWith("index ") -> p.text2
                    line.startsWith("+") -> p.sageInk
                    line.startsWith("-") -> p.danger
                    else -> p.text
                } else p.text

                Row(
                    modifier = Modifier
                        .then(if (wordWrap) Modifier.fillMaxWidth() else Modifier.widthIn(min = 600.dp))
                        .background(diffBg)
                        .padding(horizontal = 10.dp, vertical = 1.dp),
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    if (showLineNumbers) {
                        Text(
                            text = "${idx + 1}",
                            fontFamily = MonoFont,
                            fontSize = PebbleFont.caption,
                            lineHeight = PebbleFont.secondary * 1.4f,
                            color = p.mute,
                            textAlign = TextAlign.End,
                            modifier = Modifier.width(gutterWidth),
                        )
                    }
                    Text(
                        text = if (rendered.isEmpty()) AnnotatedString(" ") else rendered,
                        fontFamily = MonoFont,
                        fontSize = PebbleFont.secondary,
                        lineHeight = PebbleFont.secondary * 1.4f,
                        color = textColor,
                        softWrap = wordWrap,
                    )
                }
            }
        }
    }

    if (isDiff) {
        listContent()
    } else {
        SelectionContainer(modifier = Modifier.fillMaxSize()) {
            listContent()
        }
    }
}

@SuppressLint("SetJavaScriptEnabled")
@Composable
internal fun SandboxedWebView(html: String, isSvg: Boolean, dark: Boolean, reloadToken: Int = 0) {
    val wrapped = remember(html, isSvg, dark) {
        if (!isSvg) html
        else {
            val c1 = if (dark) "#242429" else "#f4f4f5"
            val c2 = if (dark) "#1b1b1f" else "#e4e4e7"
            """
            <!doctype html>
            <html>
            <head>
              <meta name="viewport" content="width=device-width,initial-scale=1">
              <style>
                html, body {
                  margin: 0; padding: 16px; min-height: 100vh; box-sizing: border-box;
                  display: flex; align-items: center; justify-content: center;
                  background-color: $c1;
                  background-image: linear-gradient(45deg, $c2 25%, transparent 25%),
                    linear-gradient(-45deg, $c2 25%, transparent 25%),
                    linear-gradient(45deg, transparent 75%, $c2 75%),
                    linear-gradient(-45deg, transparent 75%, $c2 75%);
                  background-size: 20px 20px;
                  background-position: 0 0, 0 10px, 10px -10px, -10px 0px;
                }
                svg { max-width: 100%; height: auto; }
              </style>
            </head>
            <body>$html</body>
            </html>
            """.trimIndent()
        }
    }
    val loadKey = remember(wrapped, reloadToken) { reloadToken to wrapped }
    AndroidView(
        factory = { ctx ->
            WebView(ctx).apply {
                settings.javaScriptEnabled = !isSvg
                settings.allowFileAccess = false
                settings.allowContentAccess = false
                settings.domStorageEnabled = false
                settings.useWideViewPort = true
                settings.loadWithOverviewMode = true
                settings.builtInZoomControls = true
                settings.displayZoomControls = false
                webViewClient = object : WebViewClient() {
                    override fun shouldOverrideUrlLoading(view: WebView?, request: WebResourceRequest?): Boolean {
                        val url = request?.url?.toString().orEmpty()
                        return !(url == "about:blank" || url.startsWith("about:blank#"))
                    }
                }
                tag = loadKey
                loadDataWithBaseURL("about:blank", wrapped, "text/html", "utf-8", null)
            }
        },
        update = { view ->
            if (view.tag != loadKey) {
                view.tag = loadKey
                view.loadDataWithBaseURL("about:blank", wrapped, "text/html", "utf-8", null)
            }
        },
        modifier = Modifier.fillMaxSize(),
    )
}

internal fun parseCsvTable(content: String, delimiter: Char): CsvTableData {
    val n = content.length
    if (n == 0) return CsvTableData()
    val rows = ArrayList<List<String>>()
    var row = ArrayList<String>()
    var sb: StringBuilder? = null
    var cellStart = 0
    var inQuotes = false
    var maxCols = 0
    var i = 0
    while (i < n) {
        val c = content[i]
        if (inQuotes) {
            if (c == '"') {
                if (i + 1 < n && content[i + 1] == '"') {
                    sb!!.append('"')
                    i += 1
                } else {
                    inQuotes = false
                    cellStart = i + 1
                }
            } else {
                sb!!.append(c)
            }
        } else {
            when (c) {
                '"' -> {
                    val buf = sb ?: StringBuilder().also { sb = it }
                    if (i > cellStart) buf.append(content, cellStart, i)
                    inQuotes = true
                }
                delimiter -> {
                    val buf = sb
                    if (buf != null) {
                        if (i > cellStart) buf.append(content, cellStart, i)
                        row.add(buf.toString())
                        buf.setLength(0)
                        sb = null
                    } else {
                        row.add(content.substring(cellStart, i))
                    }
                    cellStart = i + 1
                }
                '\n' -> {
                    val end = if (i > cellStart && content[i - 1] == '\r') i - 1 else i
                    val buf = sb
                    if (buf != null) {
                        if (end > cellStart) buf.append(content, cellStart, end)
                        row.add(buf.toString())
                        buf.setLength(0)
                        sb = null
                    } else {
                        row.add(content.substring(cellStart, end))
                    }
                    if (row.size > maxCols) maxCols = row.size
                    rows.add(row)
                    row = ArrayList(maxCols.coerceAtLeast(4))
                    cellStart = i + 1
                }
                '\r' -> {
                    if (i + 1 < n && content[i + 1] == '\n') {
                        // Trailing CR handled on the immediately following LF.
                    } else {
                        val buf = sb ?: StringBuilder().also { sb = it }
                        if (i > cellStart) buf.append(content, cellStart, i)
                        cellStart = i + 1
                    }
                }
            }
        }
        i += 1
    }
    val buf = sb
    val hasTail = buf != null || cellStart < n || row.isNotEmpty()
    if (hasTail) {
        val end = if (n > cellStart && content[n - 1] == '\r') n - 1 else n
        if (buf != null) {
            if (end > cellStart) buf.append(content, cellStart, end)
            row.add(buf.toString())
        } else {
            row.add(content.substring(cellStart, end))
        }
        if (row.size > maxCols) maxCols = row.size
        rows.add(row)
    }
    return CsvTableData(rows = rows, colCount = maxCols)
}

@Composable
private fun CsvTablePreview(content: String, delimiter: Char) {
    val p = LocalPalette.current
    var table by remember(content, delimiter) { mutableStateOf<CsvTableData?>(null) }
    LaunchedEffect(content, delimiter) {
        table = withContext(Dispatchers.Default) { parseCsvTable(content, delimiter) }
    }
    val data = table
    if (data == null) {
        Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            CircularProgressIndicator(color = p.accent, modifier = Modifier.size(24.dp), strokeWidth = 2.dp)
        }
        return
    }
    if (data.rows.isEmpty() || data.colCount == 0) {
        Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            Text(text = content, color = p.text2, fontSize = PebbleFont.secondary, fontFamily = MonoFont)
        }
        return
    }
    val hScroll = rememberScrollState()
    LazyColumn(
        modifier = Modifier.fillMaxSize().horizontalScroll(hScroll),
        contentPadding = PaddingValues(12.dp),
    ) {
        items(count = data.rows.size, key = { it }, contentType = { "csv_row" }) { rIdx ->
            val r = data.rows[rIdx]
            val isHeader = rIdx == 0
            Row(
                modifier = Modifier
                    .background(if (isHeader) p.s1 else if (rIdx % 2 == 0) p.card else Color.Transparent)
                    .border(0.5.dp, p.s2),
            ) {
                for (cIdx in 0 until data.colCount) {
                    Text(
                        text = r.getOrNull(cIdx).orEmpty(),
                        color = p.text,
                        fontSize = PebbleFont.secondary,
                        fontWeight = if (isHeader) FontWeight.SemiBold else FontWeight.Normal,
                        fontFamily = MonoFont,
                        maxLines = 2,
                        overflow = TextOverflow.Ellipsis,
                        modifier = Modifier
                            .widthIn(min = 96.dp, max = 260.dp)
                            .padding(horizontal = 10.dp, vertical = 7.dp),
                    )
                }
            }
        }
    }
}

@Composable
private fun XlsxWorkbookPreview(
    store: PebbleStore,
    workbook: XlsxWorkbook?,
    loaded: Boolean,
    activeSheetIdx: Int,
    onSelectSheet: (Int) -> Unit,
) {
    val p = LocalPalette.current
    if (!loaded) {
        Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            CircularProgressIndicator(color = p.accent, modifier = Modifier.size(24.dp), strokeWidth = 2.dp)
        }
        return
    }
    val wb = workbook
    if (wb == null || wb.sheets.isEmpty()) {
        Box(modifier = Modifier.fillMaxSize().padding(24.dp), contentAlignment = Alignment.Center) {
            Text(text = store.t("xlsxEmptySheet"), color = p.text2, fontSize = PebbleFont.secondary)
        }
        return
    }
    val sheetIdx = activeSheetIdx.coerceIn(0, wb.sheets.lastIndex)
    val sheet = wb.sheets[sheetIdx]
    val colCount = remember(sheet) {
        val maxRowLen = sheet.rows.maxOfOrNull { it.size } ?: 0
        maxOf(sheet.totalCols, maxRowLen)
    }
    Column(modifier = Modifier.fillMaxSize()) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .horizontalScroll(rememberScrollState())
                .padding(horizontal = 12.dp, vertical = 6.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            if (wb.sheets.size > 1) {
                wb.sheets.forEachIndexed { idx, sh ->
                    FilterChip(
                        selected = idx == sheetIdx,
                        onClick = { onSelectSheet(idx) },
                        label = { Text(sh.name.ifBlank { "Sheet ${idx + 1}" }, fontSize = PebbleFont.caption, maxLines = 1) },
                    )
                }
            } else {
                Text(
                    text = sheet.name.ifBlank { store.t("previewSpreadsheet") },
                    color = p.text,
                    fontSize = PebbleFont.secondary,
                    fontWeight = FontWeight.Medium,
                    maxLines = 1,
                )
            }
            Text(
                text = "${sheet.totalRows} × $colCount",
                color = p.mute,
                fontSize = PebbleFont.caption,
                fontFamily = MonoFont,
                modifier = Modifier.padding(start = 6.dp),
            )
        }
        HorizontalDivider(thickness = 0.5.dp, color = p.s2)
        if (sheet.rows.isEmpty() || colCount == 0) {
            Box(modifier = Modifier.weight(1f).fillMaxWidth().padding(24.dp), contentAlignment = Alignment.Center) {
                Text(text = store.t("xlsxEmptySheet"), color = p.text2, fontSize = PebbleFont.secondary)
            }
        } else {
            key(sheetIdx) {
                val hScroll = rememberScrollState()
                LazyColumn(
                    modifier = Modifier.weight(1f).fillMaxWidth().horizontalScroll(hScroll),
                    contentPadding = PaddingValues(12.dp),
                ) {
                    items(count = sheet.rows.size, key = { it }, contentType = { "xlsx_row" }) { rIdx ->
                        val r = sheet.rows[rIdx]
                        val isHeader = rIdx == 0
                        Row(
                            modifier = Modifier
                                .background(if (isHeader) p.s1 else if (rIdx % 2 == 0) p.card else Color.Transparent)
                                .border(0.5.dp, p.s2),
                        ) {
                            for (cIdx in 0 until colCount) {
                                Text(
                                    text = r.getOrNull(cIdx).orEmpty(),
                                    color = p.text,
                                    fontSize = PebbleFont.secondary,
                                    fontWeight = if (isHeader) FontWeight.SemiBold else FontWeight.Normal,
                                    fontFamily = MonoFont,
                                    maxLines = 2,
                                    overflow = TextOverflow.Ellipsis,
                                    modifier = Modifier
                                        .widthIn(min = 96.dp, max = 260.dp)
                                        .padding(horizontal = 10.dp, vertical = 7.dp),
                                )
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun ZoomableImagePreview(
    url: String,
    contentDescription: String,
    resetLabel: String,
    errorLabel: String,
) {
    val p = LocalPalette.current
    var scale by remember(url) { mutableFloatStateOf(1f) }
    var offset by remember(url) { mutableStateOf(Offset.Zero) }

    Box(
        modifier = Modifier
            .fillMaxSize()
            .pointerInput(url) {
                detectTapGestures(
                    onDoubleTap = {
                        if (scale > 1.05f) {
                            scale = 1f
                            offset = Offset.Zero
                        } else {
                            scale = 2.5f
                        }
                    },
                )
            }
            .pointerInput(url) {
                detectTransformGestures { _, pan, zoom, _ ->
                    val newScale = (scale * zoom).coerceIn(1f, 5f)
                    scale = newScale
                    offset = if (newScale > 1.02f) offset + pan else Offset.Zero
                }
            },
        contentAlignment = Alignment.Center,
    ) {
        SubcomposeAsyncImage(
            model = url,
            contentDescription = contentDescription,
            contentScale = ContentScale.Fit,
            modifier = Modifier
                .fillMaxSize()
                .padding(12.dp)
                .graphicsLayer(
                    scaleX = scale,
                    scaleY = scale,
                    translationX = offset.x,
                    translationY = offset.y,
                ),
            loading = {
                Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
                    CircularProgressIndicator(color = p.accent)
                }
            },
            error = {
                Text(errorLabel, color = p.pinkInk, fontSize = PebbleFont.secondary)
            },
        )
        if (scale > 1.05f) {
            OutlinedButton(
                onClick = { scale = 1f; offset = Offset.Zero },
                modifier = Modifier.align(Alignment.BottomCenter).padding(16.dp),
            ) {
                Text(resetLabel, fontSize = PebbleFont.secondary, color = p.text)
            }
        }
    }
}

@Composable
private fun UnsupportedMediaFallback(store: PebbleStore, onShare: () -> Unit) {
    val p = LocalPalette.current
    Column(
        modifier = Modifier.fillMaxSize().padding(24.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.Center,
    ) {
        Text(store.t("previewUnsupportedMedia"), color = p.text2, fontSize = PebbleFont.secondary, textAlign = TextAlign.Center)
        Spacer(Modifier.height(12.dp))
        Button(onClick = onShare, colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent)) {
            Text(store.t("openQuickLook"))
        }
    }
}

@Composable
private fun PdfFilePreview(
    store: PebbleStore,
    onDownloadTempFile: (suspend () -> File)?,
    onShare: () -> Unit,
) {
    val p = LocalPalette.current
    var loading by remember { mutableStateOf(onDownloadTempFile != null) }
    var failed by remember { mutableStateOf(false) }
    var pdfFile by remember { mutableStateOf<File?>(null) }

    LaunchedEffect(onDownloadTempFile) {
        if (onDownloadTempFile == null) {
            loading = false
            failed = true
            return@LaunchedEffect
        }
        loading = true
        failed = false
        val res = runCatching { onDownloadTempFile() }
        pdfFile = res.getOrNull()
        failed = res.isFailure
        loading = false
    }

    if (loading) {
        Box(modifier = Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
            CircularProgressIndicator(color = p.accent)
        }
        return
    }
    val file = pdfFile
    if (failed || file == null) {
        UnsupportedMediaFallback(store, onShare)
        return
    }

    val rendererState = remember(file.absolutePath) {
        runCatching {
            val fd = ParcelFileDescriptor.open(file, ParcelFileDescriptor.MODE_READ_ONLY)
            fd to PdfRenderer(fd)
        }.getOrNull()
    }
    DisposableEffect(rendererState) {
        onDispose {
            runCatching { rendererState?.second?.close() }
            runCatching { rendererState?.first?.close() }
        }
    }
    val renderer = rendererState?.second
    if (renderer == null || renderer.pageCount == 0) {
        UnsupportedMediaFallback(store, onShare)
        return
    }

    LazyColumn(
        modifier = Modifier.fillMaxSize().background(p.s1),
        contentPadding = PaddingValues(12.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        items(count = renderer.pageCount, key = { it }, contentType = { "pdf_page" }) { pageIndex ->
            PdfPageCard(renderer = renderer, pageIndex = pageIndex)
        }
    }
}

@Composable
private fun PdfPageCard(renderer: PdfRenderer, pageIndex: Int) {
    val p = LocalPalette.current
    var bitmap by remember(renderer, pageIndex) { mutableStateOf<Bitmap?>(null) }
    LaunchedEffect(renderer, pageIndex) {
        bitmap = withContext(Dispatchers.IO) {
            synchronized(renderer) {
                runCatching {
                    val page = renderer.openPage(pageIndex)
                    try {
                        val targetW = 1080
                        val targetH = (page.height * (targetW.toFloat() / page.width.coerceAtLeast(1))).toInt().coerceAtLeast(1)
                        val bmp = Bitmap.createBitmap(targetW, targetH, Bitmap.Config.ARGB_8888)
                        bmp.eraseColor(android.graphics.Color.WHITE)
                        page.render(bmp, null, null, PdfRenderer.Page.RENDER_MODE_FOR_DISPLAY)
                        bmp
                    } finally {
                        page.close()
                    }
                }.getOrNull()
            }
        }
    }
    Surface(
        color = p.card,
        shape = RoundedCornerShape(8.dp),
        modifier = Modifier.fillMaxWidth(),
    ) {
        val bmp = bitmap
        if (bmp != null) {
            Image(
                bitmap = bmp.asImageBitmap(),
                contentDescription = "Page ${pageIndex + 1}",
                contentScale = ContentScale.FillWidth,
                modifier = Modifier.fillMaxWidth().aspectRatio(bmp.width.toFloat() / bmp.height.coerceAtLeast(1)),
            )
        } else {
            Box(
                modifier = Modifier.fillMaxWidth().height(260.dp),
                contentAlignment = Alignment.Center,
            ) {
                CircularProgressIndicator(color = p.accent, modifier = Modifier.size(24.dp), strokeWidth = 2.dp)
            }
        }
    }
}

@Composable
private fun VideoFilePreview(store: PebbleStore, url: String?, onShare: () -> Unit) {
    var error by remember(url) { mutableStateOf(url.isNullOrBlank()) }
    if (error || url.isNullOrBlank()) {
        UnsupportedMediaFallback(store, onShare)
        return
    }
    AndroidView(
        factory = { ctx ->
            VideoView(ctx).apply {
                val controller = MediaController(ctx)
                controller.setAnchorView(this)
                setMediaController(controller)
                setOnErrorListener { _, _, _ -> error = true; true }
                setVideoURI(Uri.parse(url))
                setOnPreparedListener { mp ->
                    mp.isLooping = false
                    start()
                }
            }
        },
        modifier = Modifier.fillMaxSize().padding(12.dp),
    )
}

@Composable
private fun AudioFilePreview(store: PebbleStore, url: String?, name: String, onShare: () -> Unit) {
    val p = LocalPalette.current
    if (url.isNullOrBlank()) {
        UnsupportedMediaFallback(store, onShare)
        return
    }
    var prepared by remember(url) { mutableStateOf(false) }
    var playing by remember(url) { mutableStateOf(false) }
    var failed by remember(url) { mutableStateOf(false) }
    var durationMs by remember(url) { mutableIntStateOf(0) }
    var positionMs by remember(url) { mutableIntStateOf(0) }

    val player = remember(url) {
        MediaPlayer().apply {
            setOnPreparedListener {
                prepared = true
                durationMs = duration.coerceAtLeast(0)
            }
            setOnCompletionListener {
                playing = false
                positionMs = 0
            }
            setOnErrorListener { _, _, _ -> failed = true; true }
            runCatching {
                setDataSource(url)
                prepareAsync()
            }.onFailure { failed = true }
        }
    }
    DisposableEffect(player) {
        onDispose {
            runCatching {
                if (player.isPlaying) player.stop()
                player.release()
            }
        }
    }
    LaunchedEffect(playing, prepared) {
        while (playing && prepared) {
            positionMs = runCatching { player.currentPosition }.getOrDefault(0)
            delay(250)
        }
    }

    if (failed) {
        UnsupportedMediaFallback(store, onShare)
        return
    }

    Column(
        modifier = Modifier.fillMaxSize().padding(24.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.Center,
    ) {
        Surface(
            color = p.card,
            shape = RoundedCornerShape(16.dp),
            modifier = Modifier.fillMaxWidth().widthIn(max = 420.dp),
        ) {
            Column(
                modifier = Modifier.fillMaxWidth().padding(20.dp),
                verticalArrangement = Arrangement.spacedBy(12.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
            ) {
                Text(text = name, color = p.text, fontSize = PebbleFont.cardTitle, fontWeight = FontWeight.SemiBold, maxLines = 2, overflow = TextOverflow.Ellipsis)
                if (!prepared) {
                    CircularProgressIndicator(color = p.accent, modifier = Modifier.size(28.dp))
                } else {
                    Slider(
                        value = if (durationMs > 0) positionMs.toFloat() / durationMs else 0f,
                        onValueChange = { frac ->
                            val target = (frac * durationMs).toInt()
                            positionMs = target
                            runCatching { player.seekTo(target) }
                        },
                        modifier = Modifier.fillMaxWidth(),
                    )
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        Text(formatMediaTime(positionMs), color = p.text2, fontSize = PebbleFont.caption, fontFamily = MonoFont)
                        Text(formatMediaTime(durationMs), color = p.text2, fontSize = PebbleFont.caption, fontFamily = MonoFont)
                    }
                    IconButton(
                        onClick = {
                            if (playing) {
                                runCatching { player.pause() }
                                playing = false
                            } else {
                                runCatching { player.start() }
                                playing = true
                            }
                        },
                    ) {
                        Icon(
                            painter = painterResource(if (playing) PebbleIcons.Pause else PebbleIcons.PlayArrow),
                            contentDescription = if (playing) "Pause" else "Play",
                            tint = p.accent,
                            modifier = Modifier.size(32.dp),
                        )
                    }
                }
            }
        }
    }
}

private fun formatMediaTime(ms: Int): String {
    val totalSec = (ms / 1000).coerceAtLeast(0)
    return "%d:%02d".format(totalSec / 60, totalSec % 60)
}

@Composable
private fun BinaryFallbackPreview(store: PebbleStore, preview: WorkspaceFileContent, onShare: () -> Unit) {
    val p = LocalPalette.current
    Column(
        modifier = Modifier.fillMaxWidth().padding(vertical = 32.dp, horizontal = 24.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        Icon(painterResource(PebbleIcons.FolderZip), contentDescription = null, tint = p.mute, modifier = Modifier.size(40.dp))
        Text(preview.name, color = p.text, fontSize = PebbleFont.title, fontWeight = FontWeight.Bold)
        Text(
            text = "${preview.mimeType} · ${formatByteSize(preview.size)}",
            color = p.text2,
            fontSize = PebbleFont.secondary,
            fontFamily = MonoFont,
        )
        Text(
            text = store.t("binaryFileHint"),
            color = p.text2,
            fontSize = PebbleFont.secondary,
            textAlign = TextAlign.Center,
        )
        Button(
            onClick = onShare,
            colors = ButtonDefaults.buttonColors(containerColor = p.accent, contentColor = p.onAccent),
        ) {
            Text(store.t("openQuickLook"))
        }
    }
}
