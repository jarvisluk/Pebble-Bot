package ai.pebble.android.ui.chat

import ai.pebble.android.data.MessageMedia
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.data.PendingAttachment
import ai.pebble.android.data.errText
import ai.pebble.android.data.sanitizeTempFileName
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.MonoFont
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.TagPill
import ai.pebble.android.ui.theme.copyToClipboard
import android.content.Intent
import android.util.LruCache
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.core.content.FileProvider
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.File
import java.text.NumberFormat

internal sealed interface TextAttachmentPreviewSource {
    data class Staged(val attachment: PendingAttachment) : TextAttachmentPreviewSource
    data class Sent(val media: MessageMedia) : TextAttachmentPreviewSource
}

private const val TEXT_ATTACHMENT_CACHE_MAX_CHARS = 2 * 1024 * 1024
private val sentTextAttachmentCache = object : LruCache<String, String>(TEXT_ATTACHMENT_CACHE_MAX_CHARS) {
    override fun sizeOf(key: String, value: String): Int = value.length.coerceAtLeast(1)
}

internal fun clearTextAttachmentPreviewCache() {
    sentTextAttachmentCache.evictAll()
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
internal fun TextAttachmentPreviewSheet(
    store: PebbleStore,
    source: TextAttachmentPreviewSource,
    currentDraftLength: Int = 0,
    onRevertToText: ((PendingAttachment, String) -> Unit)? = null,
    onRemoveStaged: ((PendingAttachment) -> Unit)? = null,
    onDismiss: () -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)

    val sourceKey = remember(source) {
        when (source) {
            is TextAttachmentPreviewSource.Staged -> "staged:${source.attachment.id}"
            is TextAttachmentPreviewSource.Sent -> "sent:${source.media.id}:${source.media.url}"
        }
    }
    val fileName = remember(source) {
        when (source) {
            is TextAttachmentPreviewSource.Staged -> source.attachment.name.trim().ifEmpty { "attachment.txt" }
            is TextAttachmentPreviewSource.Sent -> source.media.name?.trim()?.takeIf { it.isNotEmpty() } ?: source.media.id
        }
    }
    val mimeType = remember(source) {
        when (source) {
            is TextAttachmentPreviewSource.Staged -> source.attachment.mimeType
            is TextAttachmentPreviewSource.Sent -> source.media.mimeType
        }
    }
    val isMarkdown = remember(fileName, mimeType) { isMarkdownAttachment(fileName, mimeType) }
    val badgeLabel = remember(fileName, mimeType) { attachmentFormatBadge(fileName, mimeType) }

    val immediateText = remember(source) {
        when (source) {
            is TextAttachmentPreviewSource.Staged -> {
                source.attachment.pastedText ?: source.attachment.uploadBytes?.toString(Charsets.UTF_8)
            }
            is TextAttachmentPreviewSource.Sent -> {
                val cacheKey = "${store.activeServer?.id.orEmpty()}|${source.media.url}"
                sentTextAttachmentCache.get(cacheKey)
            }
        }
    }

    var content by remember(sourceKey) { mutableStateOf(immediateText) }
    var loading by remember(sourceKey) { mutableStateOf(immediateText == null) }
    var loadError by remember(sourceKey) { mutableStateOf("") }
    var reloadSeq by remember(sourceKey) { mutableIntStateOf(0) }
    var viewMode by remember(sourceKey, isMarkdown) { mutableStateOf(if (isMarkdown) "rendered" else "source") }
    var copied by remember(sourceKey) { mutableStateOf(false) }
    var revertWarning by remember(sourceKey) { mutableStateOf("") }
    var sharing by remember(sourceKey) { mutableStateOf(false) }
    var shareError by remember(sourceKey) { mutableStateOf("") }

    LaunchedEffect(sourceKey, reloadSeq) {
        if (immediateText != null && reloadSeq == 0) {
            content = immediateText
            loading = false
            loadError = ""
            return@LaunchedEffect
        }
        val remoteUrl = when (source) {
            is TextAttachmentPreviewSource.Staged -> source.attachment.media?.url.orEmpty().trim()
            is TextAttachmentPreviewSource.Sent -> source.media.url.trim()
        }
        if (remoteUrl.isEmpty()) {
            loading = false
            loadError = store.t("attachmentLoadFailed")
            return@LaunchedEffect
        }
        val cacheKey = "${store.activeServer?.id.orEmpty()}|$remoteUrl"
        if (reloadSeq == 0) {
            sentTextAttachmentCache.get(cacheKey)?.let { cached ->
                content = cached
                loading = false
                loadError = ""
                return@LaunchedEffect
            }
        }
        loading = true
        loadError = ""
        try {
            val bytes = store.fetchMediaBytes(remoteUrl)
            val decoded = withContext(Dispatchers.Default) { bytes.toString(Charsets.UTF_8) }
            if (decoded.length <= TEXT_ATTACHMENT_CACHE_MAX_CHARS / 2) {
                sentTextAttachmentCache.put(cacheKey, decoded)
            }
            content = decoded
        } catch (e: CancellationException) {
            throw e
        } catch (e: Throwable) {
            content = null
            loadError = errText(e, store.t("attachmentLoadFailed"))
        } finally {
            loading = false
        }
    }

    LaunchedEffect(copied) {
        if (copied) {
            delay(1_500L)
            copied = false
        }
    }

    val fullText = content
    val charCount = remember(fullText, source) {
        fullText?.length ?: when (source) {
            is TextAttachmentPreviewSource.Staged -> source.attachment.charCount ?: source.attachment.pastedText?.length
            is TextAttachmentPreviewSource.Sent -> null
        }
    }
    val lineCount = remember(fullText, source) {
        when {
            fullText != null -> countTextLines(fullText)
            source is TextAttachmentPreviewSource.Staged -> source.attachment.lineCount
            else -> null
        }
    }
    val isTruncated = (fullText?.length ?: 0) > MAX_TEXT_PREVIEW_CHARS
    val previewText = remember(fullText) {
        when {
            fullText == null -> ""
            fullText.length > MAX_TEXT_PREVIEW_CHARS -> fullText.substring(0, MAX_TEXT_PREVIEW_CHARS)
            else -> fullText
        }
    }
    val intFormat = remember(store.langRevision) { NumberFormat.getIntegerInstance() }
    val metaLabel = remember(charCount, lineCount, store.langRevision) {
        if (charCount != null && lineCount != null) {
            store.t(
                "attachmentTextMeta",
                mapOf(
                    "chars" to intFormat.format(charCount),
                    "lines" to intFormat.format(lineCount),
                ),
            )
        } else {
            ""
        }
    }

    fun shareSentAttachment(media: MessageMedia) {
        if (sharing) return
        sharing = true
        shareError = ""
        scope.launch {
            try {
                val bytes = fullText?.toByteArray(Charsets.UTF_8) ?: store.fetchMediaBytes(media.url)
                val uri = withContext(Dispatchers.IO) {
                    val rootDir = File(context.cacheDir, "pebble-files")
                    val dir = File(rootDir, sanitizeTempFileName(media.id, "media")).apply { mkdirs() }
                    val safeName = sanitizeTempFileName(fileName, sanitizeTempFileName(media.id, "file.txt"))
                    val dst = File(dir, safeName)
                    dst.writeBytes(bytes)
                    FileProvider.getUriForFile(context, "${context.packageName}.fileprovider", dst)
                }
                val shareMime = mimeType?.substringBefore(';')?.trim()?.takeIf { it.isNotEmpty() }
                    ?: if (isMarkdown) "text/markdown" else "text/plain"
                val shareIntent = Intent(Intent.ACTION_SEND).apply {
                    type = shareMime
                    putExtra(Intent.EXTRA_STREAM, uri)
                    addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION)
                }
                context.startActivity(Intent.createChooser(shareIntent, fileName))
            } catch (e: Throwable) {
                shareError = errText(e, store.t("downloadFailed"))
            } finally {
                sharing = false
            }
        }
    }

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState,
        containerColor = p.card,
        contentWindowInsets = { WindowInsets(0, 0, 0, 0) },
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
                .padding(horizontal = 16.dp)
                .padding(bottom = 20.dp)
                .testTag("textAttachmentPreview.sheet"),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            // Header
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Column(
                    modifier = Modifier.weight(1f),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(
                            text = fileName,
                            color = p.text,
                            fontSize = PebbleFont.cardTitle,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.weight(1f, fill = false),
                        )
                        TagPill(text = badgeLabel, bg = p.s1, fg = p.text2)
                    }
                    if (metaLabel.isNotEmpty()) {
                        Text(
                            text = metaLabel,
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
                IconButton(
                    onClick = onDismiss,
                    modifier = Modifier.testTag("textAttachmentPreview.close"),
                ) {
                    Icon(
                        painter = painterResource(PebbleIcons.Close),
                        contentDescription = store.t("close"),
                        tint = p.text2,
                    )
                }
            }

            if (isMarkdown && fullText != null) {
                SingleChoiceSegmentedButtonRow(
                    modifier = Modifier
                        .fillMaxWidth()
                        .testTag("textAttachmentPreview.modeToggle"),
                ) {
                    SegmentedButton(
                        selected = viewMode == "rendered",
                        onClick = { viewMode = "rendered" },
                        shape = SegmentedButtonDefaults.itemShape(index = 0, count = 2),
                        modifier = Modifier.testTag("textAttachmentPreview.modeRendered"),
                        label = {
                            Text(
                                text = store.t("previewRendered"),
                                fontSize = PebbleFont.secondary,
                                maxLines = 1,
                                softWrap = false,
                                overflow = TextOverflow.Ellipsis,
                            )
                        },
                    )
                    SegmentedButton(
                        selected = viewMode == "source",
                        onClick = { viewMode = "source" },
                        shape = SegmentedButtonDefaults.itemShape(index = 1, count = 2),
                        modifier = Modifier.testTag("textAttachmentPreview.modeSource"),
                        label = {
                            Text(
                                text = store.t("previewSource"),
                                fontSize = PebbleFont.secondary,
                                maxLines = 1,
                                softWrap = false,
                                overflow = TextOverflow.Ellipsis,
                            )
                        },
                    )
                }
            }

            if (isTruncated && fullText != null) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(10.dp))
                        .background(p.s1)
                        .border(0.5.dp, p.s2, RoundedCornerShape(10.dp))
                        .padding(horizontal = 12.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Icon(
                        painter = painterResource(PebbleIcons.Warning),
                        contentDescription = null,
                        tint = p.busyInk,
                        modifier = Modifier.size(16.dp),
                    )
                    Text(
                        text = store.t(
                            "attachmentPreviewTruncated",
                            mapOf(
                                "shown" to intFormat.format(MAX_TEXT_PREVIEW_CHARS),
                                "total" to intFormat.format(fullText.length),
                            ),
                        ),
                        color = p.text2,
                        fontSize = PebbleFont.caption,
                    )
                }
            }

            if (revertWarning.isNotEmpty()) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .clip(RoundedCornerShape(10.dp))
                        .background(p.pink)
                        .padding(horizontal = 12.dp, vertical = 10.dp)
                        .testTag("textAttachmentPreview.revertWarning"),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Icon(
                        painter = painterResource(PebbleIcons.Warning),
                        contentDescription = null,
                        tint = p.pinkInk,
                        modifier = Modifier.size(16.dp),
                    )
                    Text(
                        text = revertWarning,
                        color = p.pinkInk,
                        fontSize = PebbleFont.caption,
                        fontWeight = FontWeight.Medium,
                    )
                }
            }

            if (shareError.isNotEmpty()) {
                Text(
                    text = shareError,
                    color = p.danger,
                    fontSize = PebbleFont.caption,
                )
            }

            HorizontalDivider(color = p.s2, thickness = 0.5.dp)

            // Body content
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .weight(1f, fill = false)
                    .heightIn(min = 160.dp, max = 380.dp)
                    .clip(RoundedCornerShape(12.dp))
                    .background(p.s1)
                    .padding(14.dp),
            ) {
                when {
                    loading -> {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .align(Alignment.Center),
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            CircularProgressIndicator(color = p.accent, modifier = Modifier.size(24.dp), strokeWidth = 2.dp)
                            Text(text = store.t("loading"), color = p.mute, fontSize = PebbleFont.caption)
                        }
                    }
                    loadError.isNotEmpty() || fullText == null -> {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .align(Alignment.Center)
                                .padding(12.dp),
                            horizontalAlignment = Alignment.CenterHorizontally,
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            Text(
                                text = loadError.ifEmpty { store.t("attachmentLoadFailed") },
                                color = p.text2,
                                fontSize = PebbleFont.secondary,
                                textAlign = TextAlign.Center,
                            )
                            Button(
                                onClick = { reloadSeq += 1 },
                                colors = ButtonDefaults.buttonColors(
                                    containerColor = p.accent,
                                    contentColor = p.onAccent,
                                ),
                            ) {
                                Text(text = store.t("retry"), fontSize = PebbleFont.secondary)
                            }
                        }
                    }
                    isMarkdown && viewMode == "rendered" -> {
                        Box(
                            modifier = Modifier
                                .fillMaxWidth()
                                .verticalScroll(rememberScrollState())
                                .testTag("textAttachmentPreview.renderedBody"),
                        ) {
                            MarkdownText(text = previewText, selectable = true)
                        }
                    }
                    else -> {
                        Box(
                            modifier = Modifier
                                .fillMaxWidth()
                                .verticalScroll(rememberScrollState())
                                .testTag("textAttachmentPreview.sourceBody"),
                        ) {
                            SelectionContainer {
                                Text(
                                    text = previewText,
                                    color = p.text,
                                    fontFamily = MonoFont,
                                    fontSize = PebbleFont.secondary,
                                    lineHeight = PebbleFont.secondary * 1.48f,
                                    modifier = Modifier.fillMaxWidth(),
                                )
                            }
                        }
                    }
                }
            }

            // Action bar
            FlowRow(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                when (source) {
                    is TextAttachmentPreviewSource.Staged -> {
                        val staged = source.attachment
                        val revertCandidate = staged.pastedText
                        if (revertCandidate != null && onRevertToText != null) {
                            FilledTonalButton(
                                onClick = {
                                    if (canRevertPastedTextToDraft(revertCandidate, currentDraftLength)) {
                                        revertWarning = ""
                                        onRevertToText(staged, revertCandidate)
                                        onDismiss()
                                    } else {
                                        val projected = projectedRevertedDraftLength(revertCandidate, currentDraftLength)
                                        revertWarning = store.t(
                                            "attachmentRevertTooLong",
                                            mapOf(
                                                "count" to intFormat.format(projected),
                                                "limit" to intFormat.format(COMPOSER_REVERT_MAX_CHARS),
                                            ),
                                        )
                                    }
                                },
                                modifier = Modifier.testTag("textAttachmentPreview.revertToText"),
                            ) {
                                Text(
                                    text = store.t("attachmentRevertToText"),
                                    fontSize = PebbleFont.secondary,
                                    fontWeight = FontWeight.SemiBold,
                                )
                            }
                        }
                        if (fullText != null) {
                            OutlinedButton(
                                onClick = {
                                    copyToClipboard(context, fullText)
                                    copied = true
                                    store.showToast(store.t("contentCopied"))
                                },
                                modifier = Modifier.testTag("textAttachmentPreview.copy"),
                            ) {
                                Icon(
                                    painter = painterResource(if (copied) PebbleIcons.Check else PebbleIcons.ContentPaste),
                                    contentDescription = null,
                                    tint = if (copied) p.sageInk else p.text2,
                                    modifier = Modifier.size(16.dp),
                                )
                                Spacer(modifier = Modifier.size(6.dp))
                                Text(
                                    text = store.t(if (copied) "contentCopied" else "copyContent"),
                                    color = p.text,
                                    fontSize = PebbleFont.secondary,
                                )
                            }
                        }
                        if (onRemoveStaged != null) {
                            TextButton(
                                onClick = {
                                    onRemoveStaged(staged)
                                    onDismiss()
                                },
                                modifier = Modifier.testTag("textAttachmentPreview.remove"),
                            ) {
                                Icon(
                                    painter = painterResource(PebbleIcons.DeleteOutline),
                                    contentDescription = null,
                                    tint = p.danger,
                                    modifier = Modifier.size(16.dp),
                                )
                                Spacer(modifier = Modifier.size(4.dp))
                                Text(
                                    text = store.t("attachmentRemove"),
                                    color = p.danger,
                                    fontSize = PebbleFont.secondary,
                                )
                            }
                        }
                    }
                    is TextAttachmentPreviewSource.Sent -> {
                        if (fullText != null) {
                            Button(
                                onClick = {
                                    copyToClipboard(context, fullText)
                                    copied = true
                                    store.showToast(store.t("contentCopied"))
                                },
                                colors = ButtonDefaults.buttonColors(
                                    containerColor = p.accent,
                                    contentColor = p.onAccent,
                                ),
                                modifier = Modifier.testTag("textAttachmentPreview.copy"),
                            ) {
                                Icon(
                                    painter = painterResource(if (copied) PebbleIcons.Check else PebbleIcons.ContentPaste),
                                    contentDescription = null,
                                    modifier = Modifier.size(16.dp),
                                )
                                Spacer(modifier = Modifier.size(6.dp))
                                Text(
                                    text = store.t(if (copied) "contentCopied" else "copyContent"),
                                    fontSize = PebbleFont.secondary,
                                    fontWeight = FontWeight.SemiBold,
                                )
                            }
                        }
                        OutlinedButton(
                            onClick = { shareSentAttachment(source.media) },
                            enabled = !sharing,
                            modifier = Modifier.testTag("textAttachmentPreview.share"),
                        ) {
                            if (sharing) {
                                CircularProgressIndicator(
                                    modifier = Modifier.size(16.dp),
                                    strokeWidth = 2.dp,
                                    color = p.text2,
                                )
                            } else {
                                Icon(
                                    painter = painterResource(PebbleIcons.IosShare),
                                    contentDescription = null,
                                    tint = p.text2,
                                    modifier = Modifier.size(16.dp),
                                )
                            }
                            Spacer(modifier = Modifier.size(6.dp))
                            Text(
                                text = store.t("attachmentShareOrSave"),
                                color = p.text,
                                fontSize = PebbleFont.secondary,
                            )
                        }
                    }
                }
            }
        }
    }
}
