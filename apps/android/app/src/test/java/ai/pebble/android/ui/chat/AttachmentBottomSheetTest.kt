package ai.pebble.android.ui.chat

import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.LocalPalette
import ai.pebble.android.ui.theme.PebbleTheme
import android.Manifest
import android.content.Context
import android.net.Uri
import android.os.Build
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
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
        assertTrue(stripBounds.bottom < gridBounds.top)
        assertTrue("First item in strip should start at left content padding", photo1Bounds.left < 24.dp)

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
}
