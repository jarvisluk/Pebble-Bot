package ai.pebble.android

import ai.pebble.android.ui.chat.shouldCollapseBubbleText
import ai.pebble.android.ui.chat.shouldCollapseMessage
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
    fun longAssistantAndUserMessagesCollapse() {
        val longText = "a".repeat(460)
        assertTrue(shouldCollapseMessage("assistant", longText))
        assertTrue(shouldCollapseMessage("user", longText))
        assertFalse(shouldCollapseMessage("assistant", "short reply"))
        assertFalse(shouldCollapseMessage("user", "short user prompt"))
        assertFalse(shouldCollapseMessage("system", longText))
        assertFalse(shouldCollapseMessage("card", longText))
    }
}
