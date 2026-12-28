package ai.pebble.android.ui.desktop

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class DesktopSoftKeyboardPolicyTest {
    @Test
    fun accessoryBarRequiresEditableFocusedWindowVisibleImeAndOwnedInput() {
        assertTrue(
            DesktopSoftKeyboardPolicy.shouldShowAccessoryBar(
                isReadOnly = false,
                isWindowFocused = true,
                isImeVisible = true,
                isInputOwned = true,
            ),
        )
        // IME hidden (dismissed, hardware keyboard, or not yet open)
        assertFalse(
            DesktopSoftKeyboardPolicy.shouldShowAccessoryBar(
                isReadOnly = false,
                isWindowFocused = true,
                isImeVisible = false,
                isInputOwned = true,
            ),
        )
        // Another pane (e.g. tablet split-view Chat composer) owns focus
        assertFalse(
            DesktopSoftKeyboardPolicy.shouldShowAccessoryBar(
                isReadOnly = false,
                isWindowFocused = true,
                isImeVisible = true,
                isInputOwned = false,
            ),
        )
        // Window lost focus / backgrounded
        assertFalse(
            DesktopSoftKeyboardPolicy.shouldShowAccessoryBar(
                isReadOnly = false,
                isWindowFocused = false,
                isImeVisible = true,
                isInputOwned = true,
            ),
        )
        // Read-only or inactive tab
        assertFalse(
            DesktopSoftKeyboardPolicy.shouldShowAccessoryBar(
                isReadOnly = true,
                isWindowFocused = true,
                isImeVisible = true,
                isInputOwned = true,
            ),
        )
    }

    @Test
    fun autoDismissesRequestedInputOnlyAfterImeWasShownAndThenHidden() {
        assertTrue(
            DesktopSoftKeyboardPolicy.shouldAutoDismissRequestedInput(
                isRequested = true,
                wasImeVisible = true,
                isImeVisible = false,
            ),
        )
        // Do not prematurely dismiss while waiting for IME to animate open
        assertFalse(
            DesktopSoftKeyboardPolicy.shouldAutoDismissRequestedInput(
                isRequested = true,
                wasImeVisible = false,
                isImeVisible = false,
            ),
        )
        // Do not dismiss while IME remains open
        assertFalse(
            DesktopSoftKeyboardPolicy.shouldAutoDismissRequestedInput(
                isRequested = true,
                wasImeVisible = true,
                isImeVisible = true,
            ),
        )
    }
}
