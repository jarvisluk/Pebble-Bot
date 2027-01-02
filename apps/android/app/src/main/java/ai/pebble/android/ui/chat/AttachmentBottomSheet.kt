package ai.pebble.android.ui.chat

import android.Manifest
import android.content.ContentResolver
import android.content.ContentUris
import android.content.Context
import android.content.pm.PackageManager
import android.graphics.BitmapFactory
import android.net.Uri
import android.os.Build
import android.os.Bundle
import android.provider.MediaStore
import android.util.Size
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicText
import androidx.compose.foundation.text.TextAutoSize
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.material3.rememberModalBottomSheetState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.produceState
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import androidx.core.content.FileProvider
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.BotAccent
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleFont
import ai.pebble.android.ui.theme.PebbleIcons
import ai.pebble.android.ui.theme.scaledIconDp
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.io.File
import java.util.UUID

internal enum class PhotoReadAccessState {
    AUTHORIZED,
    LIMITED,
    NOT_GRANTED,
}

internal enum class AttachGridActionKind {
    PHOTOS,
    CAMERA,
    FILES,
    SCHEDULE_WAKEUP,
}

internal object AttachmentSheetPolicy {
    const val DEFAULT_MAX_PHOTO_SELECTION = 5
    const val SHEET_CORNER_RADIUS_DP = 32
    const val PHOTO_TILE_SIZE_DP = 108
    const val PHOTO_CORNER_RADIUS_DP = 24
    const val PHOTO_STRIP_SPACING_DP = 10
    const val SECTION_SPACING_DP = 20
    const val ACTION_GRID_SPACING_DP = 12
    const val ACTION_TILE_MIN_HEIGHT_DP = 92
    const val ACTION_TILE_CORNER_RADIUS_DP = 20

    fun shouldAutoRequestPhotoPermissionOnOpen(): Boolean = false

    fun shouldShowRecentPhotos(access: PhotoReadAccessState, photoCount: Int = 1): Boolean =
        (access == PhotoReadAccessState.AUTHORIZED || access == PhotoReadAccessState.LIMITED) && photoCount > 0

    fun gridActions(hasWakeup: Boolean = true): List<AttachGridActionKind> = buildList {
        add(AttachGridActionKind.PHOTOS)
        add(AttachGridActionKind.CAMERA)
        add(AttachGridActionKind.FILES)
        if (hasWakeup) add(AttachGridActionKind.SCHEDULE_WAKEUP)
    }

    fun toggleSelection(
        current: List<Uri>,
        target: Uri,
        maxSelection: Int = DEFAULT_MAX_PHOTO_SELECTION,
    ): Pair<List<Uri>, Boolean> {
        val cap = maxSelection.coerceAtLeast(1)
        if (target in current) {
            return (current - target) to false
        }
        if (current.size >= cap) {
            return current to true
        }
        return (current + target) to false
    }
}

internal data class RecentPhotoEntry(
    val id: Long,
    val uri: Uri,
    val dateAddedSec: Long,
    val previewBitmap: ImageBitmap? = null,
)

internal fun detectPhotoReadAccess(
    context: Context,
    sdkInt: Int = Build.VERSION.SDK_INT,
): PhotoReadAccessState {
    if (sdkInt >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
        val full = ContextCompat.checkSelfPermission(context, Manifest.permission.READ_MEDIA_IMAGES) ==
            PackageManager.PERMISSION_GRANTED
        if (full) return PhotoReadAccessState.AUTHORIZED
        val partial = ContextCompat.checkSelfPermission(context, Manifest.permission.READ_MEDIA_VISUAL_USER_SELECTED) ==
            PackageManager.PERMISSION_GRANTED
        if (partial) return PhotoReadAccessState.LIMITED
        return PhotoReadAccessState.NOT_GRANTED
    }
    if (sdkInt >= Build.VERSION_CODES.TIRAMISU) {
        val full = ContextCompat.checkSelfPermission(context, Manifest.permission.READ_MEDIA_IMAGES) ==
            PackageManager.PERMISSION_GRANTED
        return if (full) PhotoReadAccessState.AUTHORIZED else PhotoReadAccessState.NOT_GRANTED
    }
    val legacy = ContextCompat.checkSelfPermission(context, Manifest.permission.READ_EXTERNAL_STORAGE) ==
        PackageManager.PERMISSION_GRANTED
    return if (legacy) PhotoReadAccessState.AUTHORIZED else PhotoReadAccessState.NOT_GRANTED
}

internal fun photoReadPermissionsToRequest(sdkInt: Int = Build.VERSION.SDK_INT): Array<String> = when {
    sdkInt >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE -> arrayOf(
        Manifest.permission.READ_MEDIA_IMAGES,
        Manifest.permission.READ_MEDIA_VISUAL_USER_SELECTED,
    )
    sdkInt >= Build.VERSION_CODES.TIRAMISU -> arrayOf(Manifest.permission.READ_MEDIA_IMAGES)
    else -> arrayOf(Manifest.permission.READ_EXTERNAL_STORAGE)
}

internal fun createCameraCaptureUri(context: Context): Uri? = runCatching {
    val dir = File(context.cacheDir, "camera").apply { mkdirs() }
    val file = File(dir, "camera_${System.currentTimeMillis()}_${UUID.randomUUID().toString().take(6)}.jpg")
    FileProvider.getUriForFile(context, "${context.packageName}.fileprovider", file)
}.getOrNull()

internal suspend fun queryRecentPhotos(
    context: Context,
    limit: Int = 24,
): List<RecentPhotoEntry> = withContext(Dispatchers.IO) {
    runCatching {
        val resolver = context.contentResolver
        val projection = arrayOf(
            MediaStore.Images.Media._ID,
            MediaStore.Images.Media.DATE_ADDED,
        )
        val cursor = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val queryArgs = Bundle().apply {
                putStringArray(
                    ContentResolver.QUERY_ARG_SORT_COLUMNS,
                    arrayOf(MediaStore.Images.Media.DATE_ADDED, MediaStore.Images.Media.DATE_MODIFIED),
                )
                putInt(
                    ContentResolver.QUERY_ARG_SORT_DIRECTION,
                    ContentResolver.QUERY_SORT_DIRECTION_DESCENDING,
                )
                putInt(ContentResolver.QUERY_ARG_LIMIT, limit)
            }
            resolver.query(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, projection, queryArgs, null)
        } else {
            val sortOrder = "${MediaStore.Images.Media.DATE_ADDED} DESC, ${MediaStore.Images.Media.DATE_MODIFIED} DESC"
            resolver.query(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, projection, null, null, sortOrder)
        }
        buildList {
            cursor?.use { c ->
                val idCol = c.getColumnIndexOrThrow(MediaStore.Images.Media._ID)
                val dateCol = c.getColumnIndexOrThrow(MediaStore.Images.Media.DATE_ADDED)
                while (c.moveToNext() && size < limit) {
                    val id = c.getLong(idCol)
                    val dateAdded = c.getLong(dateCol)
                    val uri = ContentUris.withAppendedId(MediaStore.Images.Media.EXTERNAL_CONTENT_URI, id)
                    add(RecentPhotoEntry(id = id, uri = uri, dateAddedSec = dateAdded))
                }
            }
        }
    }.getOrDefault(emptyList())
}

private suspend fun loadRecentPhotoThumbnail(
    context: Context,
    uri: Uri,
    sizePx: Int = 320,
): ImageBitmap? = withContext(Dispatchers.IO) {
    runCatching {
        val bitmap = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            context.contentResolver.loadThumbnail(uri, Size(sizePx, sizePx), null)
        } else {
            val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
            context.contentResolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, bounds) }
            val maxSide = maxOf(bounds.outWidth, bounds.outHeight).coerceAtLeast(1)
            var sample = 1
            while (maxSide / (sample * 2) >= sizePx) sample *= 2
            val opts = BitmapFactory.Options().apply { inSampleSize = sample }
            context.contentResolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, opts) }
        }
        bitmap?.asImageBitmap()
    }.getOrNull()
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun AttachmentBottomSheet(
    store: PebbleStore,
    pal: BotAccent,
    canPasteClipboard: Boolean,
    onDismiss: () -> Unit,
    onPickPhotos: () -> Unit,
    onTakePhoto: () -> Unit,
    onAddRecentPhotos: (List<Uri>) -> Unit,
    onPasteClipboard: () -> Unit,
    onPickFiles: () -> Unit,
    onScheduleWakeup: () -> Unit,
    initialAccessOverride: PhotoReadAccessState? = null,
    initialPhotosOverride: List<RecentPhotoEntry>? = null,
    maxPhotoSelection: Int = AttachmentSheetPolicy.DEFAULT_MAX_PHOTO_SELECTION,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)

    val accessState = remember(initialAccessOverride, context) {
        initialAccessOverride ?: detectPhotoReadAccess(context)
    }
    var recentPhotos by remember(initialPhotosOverride) {
        mutableStateOf(initialPhotosOverride.orEmpty())
    }
    var selectedUris by remember { mutableStateOf<List<Uri>>(emptyList()) }
    var hitLimit by remember { mutableStateOf(false) }

    LaunchedEffect(accessState, initialPhotosOverride) {
        if (initialPhotosOverride != null) {
            recentPhotos = initialPhotosOverride
            return@LaunchedEffect
        }
        recentPhotos = if (AttachmentSheetPolicy.shouldShowRecentPhotos(accessState)) {
            queryRecentPhotos(context)
        } else {
            emptyList()
        }
    }

    val showRecentStrip = AttachmentSheetPolicy.shouldShowRecentPhotos(accessState, recentPhotos.size)
    val gridActions = remember { AttachmentSheetPolicy.gridActions(hasWakeup = true) }
    val photoShape = RoundedCornerShape(AttachmentSheetPolicy.PHOTO_CORNER_RADIUS_DP.dp)
    val photoSize = AttachmentSheetPolicy.PHOTO_TILE_SIZE_DP.dp
    val gridTileShape = RoundedCornerShape(AttachmentSheetPolicy.ACTION_TILE_CORNER_RADIUS_DP.dp)
    val gridTileBg = if (p.dark) p.s1 else p.page
    val handleColor = if (p.dark) p.s3 else p.mute.copy(alpha = 0.45f)

    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState,
        containerColor = p.sheet,
        contentColor = p.text,
        scrimColor = Color.Black.copy(alpha = if (p.dark) 0.56f else 0.32f),
        shape = RoundedCornerShape(
            topStart = AttachmentSheetPolicy.SHEET_CORNER_RADIUS_DP.dp,
            topEnd = AttachmentSheetPolicy.SHEET_CORNER_RADIUS_DP.dp,
        ),
        dragHandle = {
            Box(
                modifier = Modifier
                    .testTag("chat.attach.dragHandle")
                    .fillMaxWidth()
                    .padding(top = 14.dp, bottom = 20.dp),
                contentAlignment = Alignment.Center,
            ) {
                Box(
                    modifier = Modifier
                        .size(width = 40.dp, height = 4.dp)
                        .clip(CircleShape)
                        .background(handleColor),
                )
            }
        },
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .navigationBarsPadding()
                .padding(bottom = 34.dp)
                .testTag("chat.attach.sheet"),
            verticalArrangement = Arrangement.spacedBy(AttachmentSheetPolicy.SECTION_SPACING_DP.dp),
        ) {
            if (showRecentStrip) {
                LazyRow(
                    modifier = Modifier
                        .fillMaxWidth()
                        .testTag("chat.attach.recentStrip"),
                    contentPadding = PaddingValues(horizontal = 16.dp),
                    horizontalArrangement = Arrangement.spacedBy(AttachmentSheetPolicy.PHOTO_STRIP_SPACING_DP.dp),
                ) {
                    items(recentPhotos, key = { it.id }) { entry ->
                        val isSelected = entry.uri in selectedUris
                        RecentPhotoCard(
                            entry = entry,
                            selected = isSelected,
                            tileShape = photoShape,
                            tileSize = photoSize,
                            contentDescription = store.t("attachRecentPhotoItem"),
                            onClick = {
                                val (next, reachedLimit) = AttachmentSheetPolicy.toggleSelection(
                                    current = selectedUris,
                                    target = entry.uri,
                                    maxSelection = maxPhotoSelection,
                                )
                                selectedUris = next
                                hitLimit = reachedLimit
                            },
                        )
                    }
                }
            }

            AnimatedVisibility(
                visible = showRecentStrip && selectedUris.isNotEmpty(),
                enter = fadeIn() + expandVertically(),
                exit = fadeOut() + shrinkVertically(),
            ) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .padding(horizontal = 16.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Button(
                        onClick = {
                            val chosen = selectedUris
                            onDismiss()
                            if (chosen.isNotEmpty()) {
                                onAddRecentPhotos(chosen)
                            }
                        },
                        shape = RoundedCornerShape(16.dp),
                        colors = ButtonDefaults.buttonColors(
                            containerColor = pal.accent,
                            contentColor = pal.onAccent,
                        ),
                        contentPadding = PaddingValues(horizontal = 16.dp, vertical = 12.dp),
                        modifier = Modifier
                            .fillMaxWidth()
                            .heightIn(min = 48.dp)
                            .testTag("chat.attach.addSelected"),
                    ) {
                        Text(
                            text = store.t("attachAddSelected", mapOf("n" to selectedUris.size)),
                            fontSize = PebbleFont.body,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    if (hitLimit || selectedUris.size >= maxPhotoSelection) {
                        Text(
                            text = store.t("attachPhotoLimitHint", mapOf("max" to maxPhotoSelection)),
                            color = p.mute,
                            fontSize = PebbleFont.caption,
                            textAlign = TextAlign.Center,
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }
                }
            }

            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 16.dp)
                    .testTag("chat.attach.grid"),
                horizontalArrangement = Arrangement.spacedBy(AttachmentSheetPolicy.ACTION_GRID_SPACING_DP.dp),
            ) {
                gridActions.forEach { action ->
                    when (action) {
                        AttachGridActionKind.PHOTOS -> AttachGridTile(
                            iconRes = PebbleIcons.PhotoLibrary,
                            label = store.t("attachPhotosCard"),
                            tileShape = gridTileShape,
                            tileBg = gridTileBg,
                            testTag = "chat.attach.photos",
                            modifier = Modifier.weight(1f),
                            onClick = {
                                onDismiss()
                                onPickPhotos()
                            },
                        )
                        AttachGridActionKind.CAMERA -> AttachGridTile(
                            iconRes = PebbleIcons.PhotoCamera,
                            label = store.t("attachCameraCard"),
                            tileShape = gridTileShape,
                            tileBg = gridTileBg,
                            testTag = "chat.attach.camera",
                            modifier = Modifier.weight(1f),
                            onClick = {
                                onDismiss()
                                onTakePhoto()
                            },
                        )
                        AttachGridActionKind.FILES -> AttachGridTile(
                            iconRes = PebbleIcons.Folder,
                            label = store.t("stageFilesTab"),
                            tileShape = gridTileShape,
                            tileBg = gridTileBg,
                            testTag = "chat.attach.files",
                            modifier = Modifier.weight(1f),
                            onClick = {
                                onDismiss()
                                onPickFiles()
                            },
                        )
                        AttachGridActionKind.SCHEDULE_WAKEUP -> AttachGridTile(
                            iconRes = PebbleIcons.Schedule,
                            label = store.t("wakeupConfirm"),
                            tileShape = gridTileShape,
                            tileBg = gridTileBg,
                            testTag = "chat.attach.wakeup",
                            modifier = Modifier.weight(1f),
                            onClick = {
                                onDismiss()
                                onScheduleWakeup()
                            },
                        )
                    }
                }
            }

            if (canPasteClipboard) {
                AttachClipboardBar(
                    label = store.t("pasteClipboard"),
                    tileShape = RoundedCornerShape(16.dp),
                    tileBg = gridTileBg,
                    onClick = {
                        onDismiss()
                        onPasteClipboard()
                    },
                )
            }
        }
    }
}

@Composable
private fun AttachGridTile(
    iconRes: Int,
    label: String,
    tileShape: RoundedCornerShape,
    tileBg: Color,
    testTag: String,
    modifier: Modifier = Modifier,
    onClick: () -> Unit,
) {
    val p = LocalPalette.current
    val iconSize = scaledIconDp(24.dp, maxScale = 1.25f)
    Column(
        modifier = modifier
            .heightIn(min = AttachmentSheetPolicy.ACTION_TILE_MIN_HEIGHT_DP.dp)
            .clip(tileShape)
            .background(tileBg)
            .border(0.5.dp, p.s2, tileShape)
            .clickable(role = Role.Button, onClick = onClick)
            .padding(horizontal = 6.dp, vertical = 14.dp)
            .testTag(testTag),
        verticalArrangement = Arrangement.spacedBy(9.dp, Alignment.CenterVertically),
        horizontalAlignment = Alignment.CenterHorizontally,
    ) {
        Icon(
            painter = painterResource(iconRes),
            contentDescription = null,
            tint = p.text,
            modifier = Modifier.size(iconSize),
        )
        BasicText(
            text = label,
            maxLines = 1,
            softWrap = false,
            overflow = TextOverflow.Clip,
            autoSize = TextAutoSize.StepBased(
                minFontSize = PebbleFont.caption * 0.75f,
                maxFontSize = PebbleFont.secondary,
                stepSize = PebbleFont.caption * 0.05f,
            ),
            style = TextStyle(
                color = p.text2,
                fontSize = PebbleFont.secondary,
                fontWeight = FontWeight.Medium,
                textAlign = TextAlign.Center,
            ),
        )
    }
}

@Composable
private fun AttachClipboardBar(
    label: String,
    tileShape: RoundedCornerShape,
    tileBg: Color,
    onClick: () -> Unit,
) {
    val p = LocalPalette.current
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = 16.dp)
            .heightIn(min = 48.dp)
            .clip(tileShape)
            .background(tileBg)
            .border(0.5.dp, p.s2, tileShape)
            .clickable(role = Role.Button, onClick = onClick)
            .padding(horizontal = 14.dp, vertical = 10.dp)
            .testTag("chat.attach.paste"),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(10.dp, Alignment.CenterHorizontally),
    ) {
        Icon(
            painter = painterResource(PebbleIcons.ContentPaste),
            contentDescription = null,
            tint = p.text2,
            modifier = Modifier.size(scaledIconDp(18.dp, maxScale = 1.25f)),
        )
        Text(
            text = label,
            color = p.text,
            fontSize = PebbleFont.secondary,
            fontWeight = FontWeight.Medium,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

@Composable
private fun RecentPhotoCard(
    entry: RecentPhotoEntry,
    selected: Boolean,
    tileShape: RoundedCornerShape,
    tileSize: Dp,
    contentDescription: String,
    onClick: () -> Unit,
) {
    val p = LocalPalette.current
    val context = LocalContext.current
    val thumb by produceState<ImageBitmap?>(initialValue = entry.previewBitmap, key1 = entry.uri, key2 = entry.previewBitmap) {
        value = entry.previewBitmap ?: loadRecentPhotoThumbnail(context, entry.uri)
    }
    Box(
        modifier = Modifier
            .size(tileSize)
            .clip(tileShape)
            .background(p.s1)
            .border(
                width = if (selected) 2.dp else 0.5.dp,
                color = if (selected) p.photoSelect else p.s2,
                shape = tileShape,
            )
            .semantics {
                this.selected = selected
                this.contentDescription = contentDescription
            }
            .clickable(role = Role.Checkbox, onClick = onClick)
            .testTag("chat.attach.recent.${entry.id}"),
    ) {
        if (thumb != null) {
            Image(
                bitmap = thumb!!,
                contentDescription = null,
                contentScale = ContentScale.Crop,
                modifier = Modifier.fillMaxSize(),
            )
        }
        Box(
            modifier = Modifier
                .align(Alignment.TopEnd)
                .padding(8.dp)
                .size(22.dp)
                .clip(CircleShape)
                .background(if (selected) p.photoSelect else Color.Black.copy(alpha = 0.28f))
                .then(
                    if (!selected) {
                        Modifier.border(1.5.dp, Color.White.copy(alpha = 0.92f), CircleShape)
                    } else {
                        Modifier
                    },
                ),
            contentAlignment = Alignment.Center,
        ) {
            if (selected) {
                Icon(
                    painter = painterResource(PebbleIcons.Check),
                    contentDescription = null,
                    tint = p.onPhotoSelect,
                    modifier = Modifier.size(13.dp),
                )
            }
        }
    }
}
