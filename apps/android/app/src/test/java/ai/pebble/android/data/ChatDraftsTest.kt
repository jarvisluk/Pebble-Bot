package ai.pebble.android.data
import org.junit.Assert.assertEquals; import org.junit.Assert.assertNull; import org.junit.Test
class ChatDraftsTest {
    @Test fun draftKeysNormalizeIds() { assertEquals("bot:alpha", botDraftKey(" alpha ")); assertEquals("", botDraftKey("   ")); assertEquals("task:t-1", taskDraftKey("t-1")); assertEquals("ripple:r-2", rippleDraftKey("r-2")) }; @Test fun encodeAndDecodeRoundTripAndDropsEmptyEntries() { val raw = encodeChatDraftsJson(mapOf("bot:a" to "hello world", "task:1" to "keep me", "bot:empty" to "", "" to "ignored")); val decoded = decodeChatDraftsJson(raw); assertEquals(mapOf("bot:a" to "hello world", "task:1" to "keep me"), decoded); assertNull(encodeChatDraftsJson(mapOf("bot:empty" to ""))); assertEquals(emptyMap<String, String>(), decodeChatDraftsJson("not-json")) }
    @Test fun encodeSkipsOversizedDraftsAbovePersistenceCap() {
        val okDraft = "a".repeat(MAX_PERSISTED_DRAFT_CHARS)
        val hugeDraft = "b".repeat(MAX_PERSISTED_DRAFT_CHARS + 1)
        val raw = encodeChatDraftsJson(mapOf("bot:ok" to okDraft, "bot:huge" to hugeDraft))
        val decoded = decodeChatDraftsJson(raw)
        assertEquals(mapOf("bot:ok" to okDraft), decoded)
        assertNull(encodeChatDraftsJson(mapOf("bot:huge" to hugeDraft)))
    }
}
