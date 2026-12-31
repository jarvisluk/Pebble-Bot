package ai.pebble.android.ui.desktop
import android.content.Intent; import androidx.compose.foundation.background; import androidx.compose.foundation.layout.Box; import androidx.compose.foundation.layout.fillMaxSize; import androidx.compose.foundation.layout.padding; import androidx.compose.foundation.shape.RoundedCornerShape; import androidx.compose.material3.Surface; import androidx.compose.runtime.Composable; import androidx.compose.runtime.CompositionLocalProvider; import androidx.compose.runtime.LaunchedEffect; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableIntStateOf; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.remember; import androidx.compose.runtime.rememberCoroutineScope; import androidx.compose.runtime.setValue; import androidx.compose.ui.Modifier; import androidx.compose.ui.platform.LocalContext; import androidx.compose.ui.unit.dp; import androidx.core.content.FileProvider; import ai.pebble.android.data.PebbleStore; import ai.pebble.android.data.WorkspaceFileContent; import ai.pebble.android.data.errText; import ai.pebble.android.ui.chat.LocalMarkdownFileLinkHandler; import ai.pebble.android.ui.chat.ResolvedWorkspaceLink; import ai.pebble.android.ui.chat.WorkspaceLinkResolver; import ai.pebble.android.ui.theme.LocalPalette; import ai.pebble.android.ui.theme.copyToClipboard; import kotlinx.coroutines.CancellationException; import kotlinx.coroutines.launch
@Composable internal fun StageFilePreviewView(store: PebbleStore, botId: String, path: String, refreshTrigger: Int, inWideStage: Boolean, onQuotePath: (String) -> Unit, onCloseTab: () -> Unit, modifier: Modifier = Modifier, onOpenFile: ((String) -> Unit)? = null, onOpenDir: ((String) -> Unit)? = null, isFullscreen: Boolean = false, onToggleFullscreen: (() -> Unit)? = null, mediaUrl: String? = null, mediaTitle: String? = null) { Unit;
    val p = LocalPalette.current; val context = LocalContext.current; val scope = rememberCoroutineScope(); val cleanMediaUrl = mediaUrl?.trim().orEmpty(); val isMediaAttachment = cleanMediaUrl.startsWith("/api/media/"); val displayPath = if (isMediaAttachment) mediaTitle?.trim().orEmpty().ifEmpty { path.substringAfterLast('/').ifEmpty { "preview.html" } } else path
    val isXlsxMedia = isMediaAttachment && (displayPath.lowercase(java.util.Locale.ROOT).endsWith(".xlsx") || cleanMediaUrl.substringBefore('?').lowercase(java.util.Locale.ROOT).endsWith(".xlsx"))
    var preview by remember(botId, path, cleanMediaUrl) { mutableStateOf<WorkspaceFileContent?>(null) }; var imageUrl by remember(botId, path, cleanMediaUrl) { mutableStateOf<String?>(null) }; var rawUrl by remember(botId, path, cleanMediaUrl) { mutableStateOf<String?>(null) }; var loading by remember(botId, path, cleanMediaUrl) { mutableStateOf(false) }; var loadingFullFile by remember(botId, path, cleanMediaUrl) { mutableStateOf(false) }; var error by remember(botId, path, cleanMediaUrl) { mutableStateOf("") }; var seq by remember(botId, path, cleanMediaUrl) { mutableIntStateOf(0) }; var downloading by remember(botId, path, cleanMediaUrl) { mutableStateOf(false) }; var toastMsg by remember(botId, path, cleanMediaUrl) { mutableStateOf("") }
    suspend fun loadFile(maxBytes: Int? = null) {
        if (isMediaAttachment) {
            seq += 1; val cur = seq; if (maxBytes != null) loadingFullFile = true else loading = true; error = ""; if (maxBytes == null) { imageUrl = null; rawUrl = null; toastMsg = "" }
            try {
                if (isXlsxMedia) {
                    val doc = store.readMediaPreview(cleanMediaUrl, displayPath, full = maxBytes != null)
                    if (cur != seq) return
                    preview = doc
                } else {
                    val bytes = store.fetchMediaBytes(cleanMediaUrl)
                    if (cur != seq) return
                    val text = bytes.toString(Charsets.UTF_8)
                    val name = displayPath
                    val ext = name.substringAfterLast('.', "").lowercase(java.util.Locale.ROOT)
                    val inferredMime = when (ext) {
                        "html", "htm", "xhtml" -> "text/html; charset=utf-8"
                        "md", "markdown" -> "text/markdown; charset=utf-8"
                        "json" -> "application/json; charset=utf-8"
                        "csv" -> "text/csv; charset=utf-8"
                        "svg" -> "image/svg+xml"
                        else -> "text/plain; charset=utf-8"
                    }
                    val baseDoc = WorkspaceFileContent(botId = botId, path = name, name = name, size = bytes.size.toLong(), mimeType = inferredMime, kind = "text", content = text, truncated = false)
                    val kind = effectivePreviewKind(baseDoc)
                    val resolvedMime = when (kind) {
                        "html" -> "text/html; charset=utf-8"
                        "markdown" -> "text/markdown; charset=utf-8"
                        "svg" -> "image/svg+xml"
                        else -> inferredMime
                    }
                    preview = baseDoc.copy(kind = kind, mimeType = resolvedMime)
                }
            } catch (e: CancellationException) { throw e } catch (e: Throwable) { if (cur != seq) return; if (maxBytes == null) preview = null; error = errText(e, store.t("downloadFailed")) }
            if (cur == seq) { loading = false; loadingFullFile = false }
            return
        }
        if (botId.isEmpty() || path.isEmpty()) return; seq += 1; val cur = seq; if (maxBytes != null) loadingFullFile = true else loading = true; error = ""; if (maxBytes == null) { imageUrl = null; rawUrl = null; toastMsg = "" }; try { val doc = store.readWorkspaceFile(botId, path, maxBytes = maxBytes); if (cur != seq) return; preview = doc; val kind = effectivePreviewKind(doc); if (kind == "image" || kind == "audio" || kind == "video" || kind == "pdf") { val url = store.workspaceFileRawURL(botId, path, download = false); if (cur != seq) return; rawUrl = url; if (kind == "image") imageUrl = url } } catch (e: CancellationException) { throw e } catch (e: Throwable) { if (cur != seq) return; val msg = errText(e, store.t("opFailed")); if (onOpenDir != null && msg.contains("path is a directory", ignoreCase = true)) { onOpenDir(path); return }; if (maxBytes == null) preview = null; error = msg }; if (cur == seq) { loading = false; loadingFullFile = false }
    }
    fun downloadAndShare() {
        if (downloading) return; downloading = true; toastMsg = ""
        scope.launch {
            try {
                val fileName = preview?.name?.ifEmpty { null } ?: displayPath.substringAfterLast('/')
                val file = if (isMediaAttachment) {
                    val bytes = store.fetchMediaBytes(cleanMediaUrl)
                    kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.IO) {
                        val rootDir = java.io.File(context.cacheDir, "pebble-files")
                        val rawId = cleanMediaUrl.substringBefore('?').substringAfterLast('/')
                        val dir = java.io.File(rootDir, ai.pebble.android.data.sanitizeTempFileName(rawId, "media")).apply { mkdirs() }
                        val safeName = ai.pebble.android.data.sanitizeTempFileName(fileName, "file")
                        java.io.File(dir, safeName).also { it.writeBytes(bytes) }
                    }
                } else {
                    store.downloadWorkspaceFileToTemp(botId, path, fileName)
                }
                val uri = FileProvider.getUriForFile(context, "${context.packageName}.fileprovider", file)
                val intent = Intent(if (isMediaAttachment) Intent.ACTION_SEND else Intent.ACTION_VIEW).apply {
                    if (isMediaAttachment) {
                        type = preview?.mimeType?.substringBefore(';')?.trim()?.takeIf { it.isNotBlank() } ?: "text/plain"
                        putExtra(Intent.EXTRA_STREAM, uri)
                    } else {
                        setDataAndType(uri, preview?.mimeType?.takeIf { it.isNotBlank() } ?: "*/*")
                    }
                    addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                }
                val chooser = Intent.createChooser(intent, fileName)
                runCatching { context.startActivity(chooser) }
                    .onFailure { toastMsg = store.t("downloadFailed") }
            } catch (e: Throwable) { toastMsg = errText(e, store.t("downloadFailed")) } finally { downloading = false }
        }
    }
    LaunchedEffect(botId, path, cleanMediaUrl, refreshTrigger) { loadFile() }
    LaunchedEffect(botId, isMediaAttachment) { if (!isMediaAttachment && botId.isNotEmpty() && store.pinnedArtifacts[botId] == null) { runCatching { store.fetchPinnedArtifacts(botId) } } }
    val isPinned = !isMediaAttachment && botId.isNotEmpty() && path.isNotEmpty() && store.isArtifactPinned(botId, path)
    val botWorkspace = store.botById(botId)?.workspace; val effectivePath = preview?.path?.takeIf { it.isNotBlank() } ?: displayPath; val fileLinkHandler: (String) -> Unit = remember(botId, botWorkspace, effectivePath, onOpenFile, onOpenDir, context) { { rawHref -> when (val resolved = WorkspaceLinkResolver.resolve(rawHref, botId, botWorkspace, effectivePath)) { is ResolvedWorkspaceLink.File -> onOpenFile?.invoke(resolved.relPath); is ResolvedWorkspaceLink.Files -> onOpenDir?.invoke(resolved.relPath); is ResolvedWorkspaceLink.UnmappedFile -> { copyToClipboard(context, resolved.path); toastMsg = store.t("filePathCopied") }; null -> Unit } } }; CompositionLocalProvider(LocalMarkdownFileLinkHandler provides fileLinkHandler) { Box(modifier = modifier .fillMaxSize() .background(p.page)) { WorkspacePreviewPanel(store = store, path = displayPath, preview = preview, imageUrl = imageUrl, rawUrl = rawUrl, loading = loading, error = error, downloading = downloading, toastMsg = toastMsg, isSplit = true, inCard = inWideStage, isFullscreen = isFullscreen, onToggleFullscreen = onToggleFullscreen, onBack = onCloseTab, onRetry = { scope.launch { loadFile() } }, onQuotePath = if (isMediaAttachment) null else ({ onQuotePath(path) }), isPinned = isPinned, onTogglePin = if (isMediaAttachment || botId.isEmpty() || path.isEmpty()) null else ({ scope.launch { runCatching { if (isPinned) { store.unpinArtifact(botId, path); toastMsg = store.t("artifactUnpinned") } else { store.pinArtifact(botId = botId, path = path); toastMsg = store.t("artifactPinned") } }.onFailure { toastMsg = errText(it, store.t("opFailed")) } } }), onShare = { downloadAndShare() }, onLoadFullFile = if (isMediaAttachment && !isXlsxMedia) null else ({ scope.launch { loadFile(maxBytes = 4 * 1024 * 1024) } }), loadingFullFile = loadingFullFile, onDownloadTempFile = { val fileName = preview?.name?.ifEmpty { null } ?: displayPath.substringAfterLast('/'); store.downloadWorkspaceFileToTemp(botId, path, fileName) }, onToast = { toastMsg = it }) } }
}
