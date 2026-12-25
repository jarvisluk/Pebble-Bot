package ai.pebble.android

import ai.pebble.android.ui.chat.shouldCollapseAssistantMessage
import ai.pebble.android.ui.chat.shouldCollapseBubbleText
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class MessageBubbleCollapseTest {
    @Test
    fun emptyTextDoesNotCollapse() {
        assertFalse(shouldCollapseBubbleText(""))
    }

    @Test
    fun shortTextDoesNotCollapse() {
        assertFalse(shouldCollapseBubbleText("Hello, world!"))
    }

    @Test
    fun charThresholdBoundary() {
        assertFalse(shouldCollapseBubbleText("a".repeat(450)))
        assertTrue(shouldCollapseBubbleText("a".repeat(451)))
    }

    @Test
    fun newlineThresholdBoundary() {
        assertFalse(shouldCollapseBubbleText("line\n".repeat(11) + "last"))
        assertTrue(shouldCollapseBubbleText("line\n".repeat(12) + "last"))
    }

    @Test
    fun onlyLongAssistantMessagesCollapse() {
        val longText = "a".repeat(460)
        assertTrue(shouldCollapseAssistantMessage("assistant", longText))
        assertFalse(shouldCollapseAssistantMessage("assistant", "short reply"))
        assertFalse(shouldCollapseAssistantMessage("user", longText))
        assertFalse(shouldCollapseAssistantMessage("system", longText))
    }
}
