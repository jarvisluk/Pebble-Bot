package ai.pebble.android

import ai.pebble.android.data.HubException
import ai.pebble.android.data.LANJoinRequestView
import ai.pebble.android.data.LocalOwnerAuthenticator
import ai.pebble.android.data.OwnerAuthLocalResult
import ai.pebble.android.data.OwnerAuthProtocol
import ai.pebble.android.data.OwnerAuthStrings
import ai.pebble.android.data.PebbleStore
import ai.pebble.android.ui.theme.MeshJoinApprovalDialog
import ai.pebble.android.ui.theme.PebbleTheme
import android.content.Context
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.performClick
import androidx.test.core.app.ApplicationProvider
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import java.time.Instant

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34], qualifiers = "w411dp-h915dp-xxhdpi")
class OwnerAuthLocalizationAndDialogTest {

    @get:Rule
    val composeRule = createComposeRule()

    private fun appContext(): Context = ApplicationProvider.getApplicationContext()

    @Test
    fun allBackendOwnerAuthErrorCodesHaveEnAndZhLocalizations() {
        val ctx = appContext()
        for (code in OwnerAuthProtocol.ALL_ERROR_CODES) {
            val en = OwnerAuthStrings.errorMessageForCode(ctx, "en", code)
            val zh = OwnerAuthStrings.errorMessageForCode(ctx, "zh-CN", code)
            assertNotNull("Missing EN localization for $code", en)
            assertNotNull("Missing ZH localization for $code", zh)
            assertTrue("Empty EN localization for $code", en!!.isNotBlank())
            assertTrue("Empty ZH localization for $code", zh!!.isNotBlank())
            assertNotEquals("EN and ZH should differ for $code", en, zh)
        }

        val lockedRetryEn = OwnerAuthStrings.errorMessageForThrowable(
            ctx,
            "en",
            HubException("locked", status = 403, code = OwnerAuthProtocol.CODE_LOCKED, retryAfterSec = 900),
            "fallback",
        )
        val lockedRetryZh = OwnerAuthStrings.errorMessageForThrowable(
            ctx,
            "zh-CN",
            HubException("locked", status = 403, code = OwnerAuthProtocol.CODE_LOCKED, retryAfterSec = 900),
            "fallback",
        )
        assertTrue(lockedRetryEn.contains("15m"))
        assertTrue(lockedRetryZh.contains("15m"))
        assertNotEquals(lockedRetryEn, lockedRetryZh)
    }

    @Test
    fun meshJoinApprovalDialogResetsOnBiometricCancelAndShowsLocalizedError() {
        val store = PebbleStore(appContext()).apply {
            updateLangPref("en", persist = false)
        }
        val req = LANJoinRequestView(
            id = "req-cancel-1",
            name = "Pixel Test",
            os = "android",
            role = "client_only",
            sasCode = "123456",
            expiresAt = Instant.now().plusSeconds(60).toString(),
        )
        store.lanJoinRequests = listOf(req)

        composeRule.setContent {
            PebbleTheme(dark = false) {
                MeshJoinApprovalDialog(
                    store = store,
                    req = req,
                    authenticator = LocalOwnerAuthenticator { _, _, _, _ -> OwnerAuthLocalResult.Cancelled },
                )
            }
        }

        composeRule.onNodeWithTag("lan_approve_confirm").assertIsEnabled().performClick()
        composeRule.waitForIdle()

        // Button must recover from busy state and display localized cancellation error.
        composeRule.onNodeWithTag("lan_approve_confirm").assertIsEnabled()
        composeRule.onNodeWithTag("lan_approve_error").assertIsDisplayed()
    }

    @Test
    fun meshJoinApprovalDialogExpiredRequestCanAlwaysBeDismissedCleanly() {
        val store = PebbleStore(appContext()).apply {
            updateLangPref("en", persist = false)
        }
        val expiredReq = LANJoinRequestView(
            id = "req-expired-1",
            name = "iPad Air",
            os = "ios",
            role = "client_only",
            sasCode = "654321",
            expiresAt = Instant.now().minusSeconds(10).toString(),
        )
        store.lanJoinRequests = listOf(expiredReq)

        composeRule.setContent {
            PebbleTheme(dark = false) {
                MeshJoinApprovalDialog(
                    store = store,
                    req = expiredReq,
                    authenticator = LocalOwnerAuthenticator { _, _, _, _ -> OwnerAuthLocalResult.Cancelled },
                )
            }
        }

        composeRule.waitForIdle()
        // Dismiss must remain enabled and remove the expired request immediately without hanging.
        if (store.lanJoinRequests.any { it.id == expiredReq.id }) {
            composeRule.onNodeWithTag("lan_approve_dismiss").assertIsEnabled().performClick()
            composeRule.waitForIdle()
        }
        assertFalse(store.lanJoinRequests.any { it.id == expiredReq.id })
    }
}
