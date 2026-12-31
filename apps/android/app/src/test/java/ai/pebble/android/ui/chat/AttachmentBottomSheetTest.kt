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
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performSemanticsAction
import androidx.test.core.app.ApplicationProvider
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w411dp-h915dp-xxhdpi")
class AttachmentBottomSheetTest {

    @get:Rule
    val composeRule = createComposeRule()

    private fun newStore(): PebbleStore {
        val ctx = ApplicationProvider.getApplicationContext<Context>()
        return PebbleStore(ctx).apply { updateLangPref("en") }
    }

    @Test
    fun policyEnforcesNonBlockingPermissionAndSelectionCap() {
        assertFalse(AttachmentSheetPolicy.shouldAutoRequestPhotoPermissionOnOpen())
        assertTrue(AttachmentSheetPolicy.shouldShowRecentPhotos(PhotoReadAccessState.AUTHORIZED))
        assertTrue(AttachmentSheetPolicy.shouldShowRecentPhotos(PhotoReadAccessState.LIMITED))
        assertFalse(AttachmentSheetPolicy.shouldShowRecentPhotos(PhotoReadAccessState.NOT_GRANTED))
        assertTrue(AttachmentSheetPolicy.shouldShowAccessPromptCard(PhotoReadAccessState.NOT_GRANTED))
        assertFalse(AttachmentSheetPolicy.shouldShowAccessPromptCard(PhotoReadAccessState.LIMITED))

        assertEquals(
            listOf(AttachActionKind.PASTE_CLIPBOARD, AttachActionKind.CHOOSE_FILE, AttachActionKind.SCHEDULE_WAKEUP),
            AttachmentSheetPolicy.actionListOrder(hasClipboardAttachment = true, hasWakeup = true),
        )
        assertEquals(
            listOf(AttachActionKind.CHOOSE_FILE, AttachActionKind.SCHEDULE_WAKEUP),
            AttachmentSheetPolicy.actionListOrder(hasClipboardAttachment = false, hasWakeup = true),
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
    fun sheetWithoutPermissionShowsPhotosCameraAndPromptWithoutPasteRow() {
        val store = newStore()
        var pickedPhotos = false
        var tookPhoto = false

        composeRule.setContent {
            PebbleTheme(dark = false) {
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
                    onPickFiles = {},
                    onScheduleWakeup = {},
                    initialAccessOverride = PhotoReadAccessState.NOT_GRANTED,
                    initialPhotosOverride = emptyList(),
                )
            }
        }

        composeRule.onNodeWithTag("chat.attach.sheet").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.attach.photos").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.attach.camera").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.attach.recentPermission").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.attach.paste").assertDoesNotExist()
        composeRule.onNodeWithTag("chat.attach.files").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.attach.wakeup").assertIsDisplayed()
        composeRule.onNodeWithText("Documents, archives, code, or any file").assertIsDisplayed()

        composeRule.onNodeWithTag("chat.attach.camera").performSemanticsAction(SemanticsActions.OnClick)
        composeRule.waitForIdle()
        assertTrue(tookPhoto)
        assertFalse(pickedPhotos)
    }

    @Test
    fun sheetWithLimitedAccessSelectsRecentPhotosAndAddsInOrder() {
        val store = newStore()
        val uri1 = Uri.parse("content://media/external/images/media/101")
        val uri2 = Uri.parse("content://media/external/images/media/102")
        val entries = listOf(
            RecentPhotoEntry(id = 101L, uri = uri1, dateAddedSec = 200L),
            RecentPhotoEntry(id = 102L, uri = uri2, dateAddedSec = 100L),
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

        composeRule.onNodeWithTag("chat.attach.recentPermission").assertDoesNotExist()
        composeRule.onNodeWithTag("chat.attach.paste").assertIsDisplayed()
        composeRule.onNodeWithTag("chat.attach.addSelected").assertDoesNotExist()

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
