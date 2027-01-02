package ai.pebble.android.ui.chat

import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleTheme
import android.Manifest
import android.content.Context
import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.LinearGradient
import android.graphics.Paint
import android.graphics.Shader
import android.net.Uri
import android.os.Build
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performSemanticsAction
import androidx.compose.ui.unit.dp
import androidx.test.core.app.ApplicationProvider
import org.junit.After
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.io.File
import java.io.FileOutputStream
import kotlin.math.abs

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w411dp-h915dp-xxhdpi")
class AttachmentBottomSheetTest {

    @get:Rule
    val composeRule = createComposeRule()

    @Before
    @After
    fun clearFileProviderCache() {
        resetRobolectricFileProviderCache()
    }

    private fun newStore(lang: String = "en"): PebbleStore {
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        return PebbleStore(ctx).apply { updateLangPref(lang) }
    }

    @Test
    fun policyEnforcesNonBlockingPermissionCollapseEmptyAndSelectionCap() {
        assertFalse(AttachmentSheetPolicy.shouldAutoRequestPhotoPermissionOnOpen())
        assertTrue(AttachmentSheetPolicy.shouldShowRecentPhotos(PhotoReadAccessState.AUTHORIZED, photoCount = 3))
        assertTrue(AttachmentSheetPolicy.shouldShowRecentPhotos(PhotoReadAccessState.LIMITED, photoCount = 1))
        assertFalse(AttachmentSheetPolicy.shouldShowRecentPhotos(PhotoReadAccessState.AUTHORIZED, photoCount = 0))
        assertFalse(AttachmentSheetPolicy.shouldShowRecentPhotos(PhotoReadAccessState.LIMITED, photoCount = 0))
        assertFalse(AttachmentSheetPolicy.shouldShowRecentPhotos(PhotoReadAccessState.NOT_GRANTED, photoCount = 5))

        assertEquals(
            listOf(
                AttachGridActionKind.PHOTOS,
                AttachGridActionKind.CAMERA,
                AttachGridActionKind.FILES,
                AttachGridActionKind.SCHEDULE_WAKEUP,
            ),
            AttachmentSheetPolicy.gridActions(hasWakeup = true),
        )
        assertEquals(
            listOf(
                AttachGridActionKind.PHOTOS,
                AttachGridActionKind.CAMERA,
                AttachGridActionKind.FILES,
            ),
            AttachmentSheetPolicy.gridActions(hasWakeup = false),
        )

        var selected = emptyList<Uri>()
        for (i in 1..5) {
            val (next, hitLimit) = AttachmentSheetPolicy.toggleSelection(selected, Uri.parse("content://media/img/$i"))
            assertFalse(hitLimit)
            selected = next
        }
        val (afterSixth, hitLimit) = AttachmentSheetPolicy.toggleSelection(selected, Uri.parse("content://media/img/6"))
        assertTrue(hitLimit)
        assertEquals(5, afterSixth.size)

        val (afterRemove, removeLimit) = AttachmentSheetPolicy.toggleSelection(afterSixth, Uri.parse("content://media/img/2"))
        assertFalse(removeLimit)
        assertEquals(4, afterRemove.size)
        val (afterAdd6, add6Limit) = AttachmentSheetPolicy.toggleSelection(afterRemove, Uri.parse("content://media/img/6"))
        assertFalse(add6Limit)
        assertEquals(5, afterAdd6.size)
        assertEquals(Uri.parse("content://media/img/6"), afterAdd6.last())
    }

    @Test
    fun photoPermissionRequestMatchesAndroidSdkLevel() {
        assertArrayEquals(
            arrayOf(Manifest.permission.READ_MEDIA_IMAGES, Manifest.permission.READ_MEDIA_VISUAL_USER_SELECTED),
            photoReadPermissionsToRequest(Build.VERSION_CODES.UPSIDE_DOWN_CAKE),
        )
        assertArrayEquals(
            arrayOf(Manifest.permission.READ_MEDIA_IMAGES),
            photoReadPermissionsToRequest(Build.VERSION_CODES.TIRAMISU),
        )
        assertArrayEquals(
            arrayOf(Manifest.permission.READ_EXTERNAL_STORAGE),
            photoReadPermissionsToRequest(Build.VERSION_CODES.S_V2),
        )
    }

    @Test
    fun cameraCaptureUriUsesFileProviderCameraCachePath() {
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        val uri = createCameraCaptureUri(ctx)
        assertNotNull(uri)
        assertEquals("content", uri!!.scheme)
        assertTrue(uri.toString().contains("pebble_camera"))
    }

    @Test
    fun sheetWithoutPermissionCollapsesRecentStripAndShowsFourColumnGrid() {
        val store = newStore("en")
        var pickedPhotos = false
        var tookPhoto = false
        var pickedFiles = false
        var scheduledWakeup = false

        composeRule.setContent {
            PebbleTheme(dark = true) {
                val pal = LocalPalette.current.bot("bot-1", 0)
                AttachmentBottomSheet(
                    store = store,
                    pal = pal,
                    canPasteClipboard = false,
                    onDismiss = {},
                    onPickPhotos = { pickedPhotos = true },
                    onTakePhoto = { tookPhoto = true },
                    onAddRecentPhotos = {},
                    onPasteClipboard = {},
                    onPickFiles = { pickedFiles = true },
                    onScheduleWakeup = { scheduledWakeup = true },
                    initialAccessOverride = PhotoReadAccessState.NOT_GRANTED,
                    initialPhotosOverride = emptyList(),
                )
            }
        }

        composeRule.onNodeWithTag("chat.attach.sheet").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.attach.dragHandle", useUnmergedTree = true).assertIsDisplayed()
        composeRule.onNodeWithTag("chat.attach.recentStrip").assertDoesNotExist()
        composeRule.onNodeWithTag("chat.attach.recentPermission").assertDoesNotExist()
        composeRule.onNodeWithTag("chat.attach.paste").assertDoesNotExist()

        composeRule.onNodeWithTag("chat.attach.grid").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.attach.photos").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.attach.camera").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.attach.files").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.attach.wakeup").assertIsDisplayed()

        // Old verbose list subtitles must be completely gone.
        composeRule.onNodeWithText("Documents, archives, code, or any file").assertDoesNotExist()
        composeRule.onNodeWithText("Deferred / Dependency Wakeup...").assertDoesNotExist()

        // Verify all 4 tiles align in a single horizontal row with equal widths.
        val photosBounds = composeRule.onNodeWithTag("chat.attach.photos").getUnclippedBoundsInRoot()
        val cameraBounds = composeRule.onNodeWithTag("chat.attach.camera").getUnclippedBoundsInRoot()
        val filesBounds = composeRule.onNodeWithTag("chat.attach.files").getUnclippedBoundsInRoot()
        val wakeupBounds = composeRule.onNodeWithTag("chat.attach.wakeup").getUnclippedBoundsInRoot()
        assertTrue(abs((photosBounds.top - wakeupBounds.top).value) < 1f)
        assertTrue(abs((cameraBounds.top - filesBounds.top).value) < 1f)
        val photosW = (photosBounds.right - photosBounds.left).value
        val wakeupW = (wakeupBounds.right - wakeupBounds.left).value
        assertTrue("Expected equal 4-column tile widths, got $photosW vs $wakeupW", abs(photosW - wakeupW) <= 2f)
        assertTrue(photosBounds.right < cameraBounds.left)
        assertTrue(cameraBounds.right < filesBounds.left)
        assertTrue(filesBounds.right < wakeupBounds.left)

        composeRule.onNodeWithTag("chat.attach.camera").performSemanticsAction(SemanticsActions.OnClick)
        composeRule.waitForIdle()
        assertTrue(tookPhoto)
        assertFalse(pickedPhotos)
        assertFalse(pickedFiles)
        assertFalse(scheduledWakeup)
    }

    @Test
    fun sheetWithAuthorizedEmptyGalleryAlsoCollapsesRecentStrip() {
        val store = newStore("zh-CN")
        composeRule.setContent {
            PebbleTheme(dark = false) {
                val pal = LocalPalette.current.bot("bot-1", 0)
                AttachmentBottomSheet(
                    store = store,
                    pal = pal,
                    canPasteClipboard = false,
                    onDismiss = {},
                    onPickPhotos = {},
                    onTakePhoto = {},
                    onAddRecentPhotos = {},
                    onPasteClipboard = {},
                    onPickFiles = {},
                    onScheduleWakeup = {},
                    initialAccessOverride = PhotoReadAccessState.AUTHORIZED,
                    initialPhotosOverride = emptyList(),
                )
            }
        }

        composeRule.onNodeWithTag("chat.attach.recentStrip").assertDoesNotExist()
        composeRule.onNodeWithTag("chat.attach.grid").assertIsDisplayed()
        composeRule.onNodeWithText("相册").assertIsDisplayed()
        composeRule.onNodeWithText("拍照").assertIsDisplayed()
        composeRule.onNodeWithText("文件").assertIsDisplayed()
        composeRule.onNodeWithText("设定唤醒").assertIsDisplayed()
    }

    @Test
    fun sheetWithRecentPhotosRendersPurePhotoStripAboveFourGridAndMultiSelectsInOrder() {
        val store = newStore("en")
        val uri1 = Uri.parse("content://media/external/images/media/101")
        val uri2 = Uri.parse("content://media/external/images/media/102")
        val uri3 = Uri.parse("content://media/external/images/media/103")
        val uri4 = Uri.parse("content://media/external/images/media/104")
        val entries = listOf(
            RecentPhotoEntry(id = 101L, uri = uri1, dateAddedSec = 400L),
            RecentPhotoEntry(id = 102L, uri = uri2, dateAddedSec = 300L),
            RecentPhotoEntry(id = 103L, uri = uri3, dateAddedSec = 200L),
            RecentPhotoEntry(id = 104L, uri = uri4, dateAddedSec = 100L),
        )
        var addedUris: List<Uri> = emptyList()
        var pasted = false

        composeRule.setContent {
            PebbleTheme(dark = false) {
                val pal = LocalPalette.current.bot("bot-1", 0)
                AttachmentBottomSheet(
                    store = store,
                    pal = pal,
                    canPasteClipboard = true,
                    onDismiss = {},
                    onPickPhotos = {},
                    onTakePhoto = {},
                    onAddRecentPhotos = { addedUris = it },
                    onPasteClipboard = { pasted = true },
                    onPickFiles = {},
                    onScheduleWakeup = {},
                    initialAccessOverride = PhotoReadAccessState.LIMITED,
                    initialPhotosOverride = entries,
                )
            }
        }

        composeRule.onNodeWithTag("chat.attach.recentStrip").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.attach.grid").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.attach.paste").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.attach.addSelected").assertDoesNotExist()

        // Photo strip sits cleanly above the 4-column action grid (no mixed-in Photos/Camera tiles).
        val stripBounds = composeRule.onNodeWithTag("chat.attach.recentStrip").getUnclippedBoundsInRoot()
        val gridBounds = composeRule.onNodeWithTag("chat.attach.grid").getUnclippedBoundsInRoot()
        val photo1Bounds = composeRule.onNodeWithTag("chat.attach.recent.101").getUnclippedBoundsInRoot()
        val photosTileBounds = composeRule.onNodeWithTag("chat.attach.photos").getUnclippedBoundsInRoot()
        val sheetBounds = composeRule.onNodeWithTag("chat.attach.sheet").getUnclippedBoundsInRoot()
        val dragHandleBounds = composeRule.onNodeWithTag("chat.attach.dragHandle", useUnmergedTree = true).getUnclippedBoundsInRoot()

        assertTrue(stripBounds.bottom < gridBounds.top)
        assertTrue("First item in strip should start at left content padding", photo1Bounds.left < 24.dp)
        // Plan B geometry invariants: 108dp square photo tiles, >=92dp tall 4-grid tiles, airy 20dp section gap.
        val photoWidth = (photo1Bounds.right - photo1Bounds.left).value
        val photoHeight = (photo1Bounds.bottom - photo1Bounds.top).value
        assertTrue("Expected ~108dp photo width, got $photoWidth", abs(photoWidth - 108f) <= 2f)
        assertTrue("Expected ~108dp photo height, got $photoHeight", abs(photoHeight - 108f) <= 2f)
        val gridTileHeight = (photosTileBounds.bottom - photosTileBounds.top).value
        assertTrue("Expected >=92dp action tile height, got $gridTileHeight", gridTileHeight >= 91.5f)
        val sectionGap = (gridBounds.top - stripBounds.bottom).value
        assertTrue("Expected >=18dp section gap, got $sectionGap", sectionGap >= 18f)
        val totalVisualHeight = (sheetBounds.bottom - dragHandleBounds.top).value
        assertTrue("Expected airy Plan B sheet height >=285dp, got $totalVisualHeight", totalVisualHeight >= 285f)

        composeRule.onNodeWithTag("chat.attach.recent.102").performSemanticsAction(SemanticsActions.OnClick)
        composeRule.onNodeWithTag("chat.attach.recent.101").performSemanticsAction(SemanticsActions.OnClick)
        composeRule.waitForIdle()

        composeRule.onNodeWithTag("chat.attach.addSelected").assertIsDisplayed()
        composeRule.onNodeWithText("Add (2)").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.attach.addSelected").performSemanticsAction(SemanticsActions.OnClick)
        composeRule.waitForIdle()

        assertEquals(listOf(uri2, uri1), addedUris)
        assertFalse(pasted)
    }

    private fun makeSamplePhotoBitmap(topColor: Int, bottomColor: Int, accentColor: Int): androidx.compose.ui.graphics.ImageBitmap {
        val size = 240
        val bmp = Bitmap.createBitmap(size, size, Bitmap.Config.ARGB_8888)
        val canvas = Canvas(bmp)
        val bgPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            shader = LinearGradient(0f, 0f, size.toFloat(), size.toFloat(), topColor, bottomColor, Shader.TileMode.CLAMP)
        }
        canvas.drawRect(0f, 0f, size.toFloat(), size.toFloat(), bgPaint)
        val circlePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = accentColor }
        canvas.drawCircle(size * 0.34f, size * 0.62f, size * 0.24f, circlePaint)
        canvas.drawCircle(size * 0.72f, size * 0.42f, size * 0.16f, circlePaint)
        return bmp.asImageBitmap()
    }

    @Test
    @GraphicsMode(GraphicsMode.Mode.NATIVE)
    @Config(sdk = [34], qualifiers = "w390dp-h844dp-xxhdpi")
    fun planBLightAndDarkSheetProportionAndOptionalCapture() {
        val outDirPath = System.getenv("PEBBLE_ANDROID_SCREENSHOT_DIR")?.trim().orEmpty()
        val entries = listOf(
            RecentPhotoEntry(101L, Uri.parse("content://media/external/images/media/101"), 500L, makeSamplePhotoBitmap(0xFF4A90D9.toInt(), 0xFF1F4E79.toInt(), 0xFFF4D03F.toInt())),
            RecentPhotoEntry(102L, Uri.parse("content://media/external/images/media/102"), 400L, makeSamplePhotoBitmap(0xFFE67E22.toInt(), 0xFF935116.toInt(), 0xFFFDEBD0.toInt())),
            RecentPhotoEntry(103L, Uri.parse("content://media/external/images/media/103"), 300L, makeSamplePhotoBitmap(0xFF27AE60.toInt(), 0xFF145A32.toInt(), 0xFFD5F5E3.toInt())),
            RecentPhotoEntry(104L, Uri.parse("content://media/external/images/media/104"), 200L, makeSamplePhotoBitmap(0xFF8E44AD.toInt(), 0xFF4A235A.toInt(), 0xFFE8DAEF.toInt())),
            RecentPhotoEntry(105L, Uri.parse("content://media/external/images/media/105"), 100L, makeSamplePhotoBitmap(0xFFC0392B.toInt(), 0xFF641E16.toInt(), 0xFFFADBD8.toInt())),
        )
        val store = newStore("zh-CN")
        var darkState by mutableStateOf(false)
        composeRule.setContent {
            PebbleTheme(dark = darkState) {
                val pal = LocalPalette.current.bot("bot-1", 3)
                Box(
                    modifier = Modifier
                        .fillMaxSize()
                        .background(LocalPalette.current.page)
                        .testTag("chat.attach.previewHost"),
                ) {
                    AttachmentBottomSheet(
                        store = store,
                        pal = pal,
                        canPasteClipboard = false,
                        onDismiss = {},
                        onPickPhotos = {},
                        onTakePhoto = {},
                        onAddRecentPhotos = {},
                        onPasteClipboard = {},
                        onPickFiles = {},
                        onScheduleWakeup = {},
                        initialAccessOverride = PhotoReadAccessState.AUTHORIZED,
                        initialPhotosOverride = entries,
                    )
                }
            }
        }
        composeRule.waitForIdle()
        // Verify 3-3.5 photos visible on 390dp phone width: 3rd photo fully visible, 4th peeking cleanly.
        val p3 = composeRule.onNodeWithTag("chat.attach.recent.103").getUnclippedBoundsInRoot()
        val p4 = composeRule.onNodeWithTag("chat.attach.recent.104").getUnclippedBoundsInRoot()
        assertTrue("3rd photo should fit within 390dp width (right=${p3.right})", p3.right <= 390.dp)
        assertTrue("4th photo should peek inside 390dp width (left=${p4.left})", p4.left < 390.dp && p4.right > 390.dp)

        if (outDirPath.isNotEmpty()) {
            val outDir = File(outDirPath).apply { mkdirs() }
            val captureNode = { composeRule.onNode(isDialog(), useUnmergedTree = true) }
            val lightBmp = captureNode().captureToImage().asAndroidBitmap()
            assertTrue(lightBmp.width > 0 && lightBmp.height > 0)
            FileOutputStream(File(outDir, "android_attach_sheet_light.png")).use {
                lightBmp.compress(Bitmap.CompressFormat.PNG, 100, it)
            }
            darkState = true
            composeRule.waitForIdle()
            val darkBmp = captureNode().captureToImage().asAndroidBitmap()
            assertTrue(darkBmp.width > 0 && darkBmp.height > 0)
            FileOutputStream(File(outDir, "android_attach_sheet_dark.png")).use {
                darkBmp.compress(Bitmap.CompressFormat.PNG, 100, it)
            }
        }
    }
}
