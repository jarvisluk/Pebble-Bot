package ai.pebble.android

import ai.pebble.android.data.ChatDetailVisibility
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.HubJson
import ai.pebble.android.data.LiveTimelineItem
import ai.pebble.android.data.LiveTurn
import ai.pebble.android.data.LiveTurnSegment
import ai.pebble.android.data.LiveTurnStep
import ai.pebble.android.data.ResolvedUIMode
import ai.pebble.android.data.SessionContextConfig
import ai.pebble.android.data.buildLiveTurnTimeline
import ai.pebble.android.data.filterLiveTimelineItems
import ai.pebble.android.data.visibleLiveTimelineItems
import ai.pebble.android.ui.chat.formatReplyContextMeta
import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ChatDetailRouteATest {

    private fun androidMainFile(relativePath: String): File {
        val candidates = listOf(
            File("src/main/java/ai/pebble/android/$relativePath"),
            File("app/src/main/java/ai/pebble/android/$relativePath"),
            File("apps/android/app/src/main/java/ai/pebble/android/$relativePath"),
        )
        return candidates.first { it.isFile }
    }

    @Test
    fun contextCacheSingleGateAndDevChipsTelemetry() {
        // Legacy configs with showContextStats must continue deserializing cleanly.
        val legacyCfg = HubJson.decodeFromString<SessionContextConfig>(
            """{"autoRotate":true,"showContextStats":true}""",
        )
        assertEquals(true, legacyCfg.showContextStats)

        // Preset single-gate checks.
        val minimalMode = ResolvedUIMode(
            mode = "focus",
            chatDetail = "minimal",
            chatFlags = ResolvedUIMode.presetChatFlags("minimal"),
        )
        val compactMode = ResolvedUIMode(
            mode = "focus",
            chatDetail = "compact",
            chatFlags = ResolvedUIMode.presetChatFlags("compact"),
        )
        val standardMode = ResolvedUIMode(
            mode = "focus",
            chatDetail = "standard",
            chatFlags = ResolvedUIMode.presetChatFlags("standard"),
        )
        val detailedMode = ResolvedUIMode(
            mode = "developer",
            chatDetail = "detailed",
            chatFlags = ResolvedUIMode.presetChatFlags("detailed"),
        )

        assertFalse(ChatDetailVisibility.showContextCache(minimalMode))
        assertFalse(ChatDetailVisibility.showRotationDividerMetrics(minimalMode))
        assertFalse(ChatDetailVisibility.showRotationDebugTelemetry(minimalMode))

        assertFalse(ChatDetailVisibility.showContextCache(compactMode))
        assertFalse(ChatDetailVisibility.showRotationDividerMetrics(compactMode))
        assertFalse(ChatDetailVisibility.showRotationDebugTelemetry(compactMode))

        assertTrue(ChatDetailVisibility.showContextCache(standardMode))
        assertTrue(ChatDetailVisibility.showRotationDividerMetrics(standardMode))
        assertFalse(ChatDetailVisibility.showRotationDebugTelemetry(standardMode))

        assertTrue(ChatDetailVisibility.showContextCache(detailedMode))
        assertTrue(ChatDetailVisibility.showRotationDividerMetrics(detailedMode))
        assertTrue(ChatDetailVisibility.showRotationDebugTelemetry(detailedMode))

        // Custom flag combinations keep contextCache and devChips strictly independent.
        val customDevOnly = ResolvedUIMode(
            mode = "focus",
            chatDetail = "compact",
            chatFlags = mapOf(
                "tools" to true,
                "thinking" to false,
                "subagents" to true,
                "usageMetrics" to false,
                "contextCache" to false,
                "devChips" to true,
            ),
            chatCustom = true,
        )
        assertFalse(ChatDetailVisibility.showContextCache(customDevOnly))
        assertFalse(ChatDetailVisibility.showRotationDividerMetrics(customDevOnly))
        assertTrue(ChatDetailVisibility.showRotationDebugTelemetry(customDevOnly))

        // Cold reason in reply footer follows devChips strictly.
        val coldMsg = ChatMessage(
            id = "a1",
            role = "assistant",
            contextTokens = 12000,
            cacheHitRate = 0.0,
            coldReason = "provider_ttl_expired",
        )
        val fakeT: (String, Map<String, Any>) -> String = { k, vars ->
            when (k) {
                "msgCtxTokens" -> "${vars["tokens"]} ctx"
                "msgCacheCold" -> "cold"
                "msgColdReason_provider_ttl_expired" -> "TTL expired"
                else -> k
            }
        }
        val stdMeta = formatReplyContextMeta(
            fakeT,
            coldMsg,
            includeColdReason = ChatDetailVisibility.showRotationDebugTelemetry(standardMode),
        )
        assertEquals(listOf("12K ctx", "cold"), stdMeta)

        val devMeta = formatReplyContextMeta(
            fakeT,
            coldMsg,
            includeColdReason = ChatDetailVisibility.showRotationDebugTelemetry(detailedMode),
        )
        assertEquals(listOf("12K ctx", "cold \u00b7 TTL expired"), devMeta)
    }

    @Test
    fun thinkingFlagFiltersLiveTurnThoughtsPreservingProseAndTools() {
        val minimalMode = ResolvedUIMode(mode = "focus", chatDetail = "minimal")
        val compactMode = ResolvedUIMode(mode = "focus", chatDetail = "compact")
        val standardMode = ResolvedUIMode(mode = "focus", chatDetail = "standard")
        val detailedMode = ResolvedUIMode(mode = "developer", chatDetail = "detailed")
        val customThinkingOn = ResolvedUIMode(
            mode = "focus",
            chatDetail = "compact",
            chatFlags = mapOf(
                "tools" to true,
                "thinking" to true,
                "subagents" to true,
                "usageMetrics" to false,
                "contextCache" to false,
                "devChips" to false,
            ),
            chatCustom = true,
        )
        val customThinkingOff = ResolvedUIMode(
            mode = "focus",
            chatDetail = "standard",
            chatFlags = mapOf(
                "tools" to true,
                "thinking" to false,
                "subagents" to true,
                "usageMetrics" to true,
                "contextCache" to true,
                "devChips" to false,
            ),
            chatCustom = true,
        )

        assertFalse(ChatDetailVisibility.showThinking(minimalMode))
        assertFalse(ChatDetailVisibility.showThinking(compactMode))
        assertTrue(ChatDetailVisibility.showThinking(standardMode))
        assertTrue(ChatDetailVisibility.showThinking(detailedMode))
        assertTrue(ChatDetailVisibility.showThinking(customThinkingOn))
        assertFalse(ChatDetailVisibility.showThinking(customThinkingOff))

        val live = LiveTurn(
            turnId = "turn-think-1",
            startedAt = 1000L,
            steps = listOf(
                LiveTurnStep(seq = 1L, kind = "tool", tool = "read_file", createdAt = 1010L, order = 2L),
                LiveTurnStep(seq = 2L, kind = "tool", tool = "edit_file", createdAt = 1040L, order = 5L),
            ),
            segmentSeq = 4L,
            interimKind = "thought",
            interimText = "Checking edge cases...",
            interimOrder = 6L,
            segments = listOf(
                LiveTurnSegment(seq = 1L, kind = "thought", text = "Inspecting files", createdAt = 1005L, order = 1L),
                LiveTurnSegment(seq = 2L, kind = "prose", text = "Applying patch now.", createdAt = 1020L, order = 3L),
                LiveTurnSegment(seq = 3L, kind = "thought", text = "Verifying imports", createdAt = 1030L, order = 4L),
            ),
        )
        val rawTimeline = buildLiveTurnTimeline(live)

        val shown = filterLiveTimelineItems(rawTimeline, showThinking = ChatDetailVisibility.showThinking(standardMode))
        assertEquals(6, shown.size)
        assertTrue(shown.any { it is LiveTimelineItem.Segment && it.kind == "thought" })

        val hidden = filterLiveTimelineItems(rawTimeline, showThinking = ChatDetailVisibility.showThinking(compactMode))
        assertEquals(3, hidden.size)
        assertFalse(hidden.any { it is LiveTimelineItem.Segment && it.kind == "thought" })
        assertEquals(listOf("tools_2_1", "seg_2", "tools_5_2"), hidden.map { it.id })

        val collapsedHidden = visibleLiveTimelineItems(rawTimeline, expanded = false, showThinking = false)
        assertEquals(listOf("seg_2", "tools_5_2"), collapsedHidden.map { it.id })

        val expandedHidden = visibleLiveTimelineItems(rawTimeline, expanded = true, showThinking = false)
        assertEquals(listOf("tools_2_1", "seg_2", "tools_5_2"), expandedHidden.map { it.id })

        // Collapsed thought + tool burst must not pair a thought when showThinking=false.
        val thoughtAndTool = listOf(
            LiveTimelineItem.Segment(id = "t1", seq = 1L, kind = "thought", text = "Analyzing", createdAt = 1000L, order = 1L),
            LiveTimelineItem.ToolBurst(
                id = "b1",
                steps = listOf(LiveTurnStep(seq = 1L, kind = "tool", tool = "grep", createdAt = 1010L, order = 2L)),
                chips = listOf("grep"),
                createdAt = 1010L,
                order = 2L,
            ),
        )
        assertEquals(listOf("t1", "b1"), visibleLiveTimelineItems(thoughtAndTool, expanded = false, showThinking = true).map { it.id })
        assertEquals(listOf("b1"), visibleLiveTimelineItems(thoughtAndTool, expanded = false, showThinking = false).map { it.id })

        // Thought-only live turn becomes empty when showThinking=false.
        val thoughtOnly = listOf(
            LiveTimelineItem.Segment(id = "t1", seq = 1L, kind = "thought", text = "Streaming thought", createdAt = 1000L, order = 1L, isActive = true),
        )
        assertTrue(filterLiveTimelineItems(thoughtOnly, showThinking = false).isEmpty())
        assertTrue(visibleLiveTimelineItems(thoughtOnly, expanded = false, showThinking = false).isEmpty())
        assertTrue(visibleLiveTimelineItems(thoughtOnly, expanded = true, showThinking = false).isEmpty())
        assertEquals(listOf("t1"), visibleLiveTimelineItems(thoughtOnly, expanded = false, showThinking = true).map { it.id })
    }

    @Test
    fun routeAStaticGuardsForSingleGateAndUnifiedCaptionFooter() {
        val storeSrc = androidMainFile("data/PebbleStore.kt").readText()
        assertFalse(storeSrc.contains("settings?.sessionContext?.showContextStats"))
        assertTrue(storeSrc.contains("ChatDetailVisibility.showContextCache(resolvedUIMode)"))

        val contextTabSrc = androidMainFile("ui/settings/ContextSettingsTab.kt").readText()
        assertFalse(contextTabSrc.contains("sessionCtxShowStats"))
        assertFalse(contextTabSrc.contains("""patch["showContextStats"]"""))

        val contextStatsUiSrc = androidMainFile("ui/chat/ContextStatsUi.kt").readText()
        assertFalse(contextStatsUiSrc.contains("showContextStatsInChatFor"))
        assertTrue(contextStatsUiSrc.contains("ChatDetailVisibility.showRotationDividerMetrics(store.resolvedUIMode)"))
        assertTrue(contextStatsUiSrc.contains("ChatDetailVisibility.showRotationDebugTelemetry(store.resolvedUIMode)"))

        val messageBubbleSrc = androidMainFile("ui/chat/MessageBubble.kt").readText()
        assertFalse(messageBubbleSrc.contains("showContextStatsInChatFor"))
        assertFalse(messageBubbleSrc.contains("Text(text = clock, color = p.mute, fontSize = PebbleFont.secondary)"))
        val footerStart = messageBubbleSrc.indexOf("private fun AssistantMetaFooter(")
        val footerEnd = messageBubbleSrc.indexOf("internal fun formatAgentReplyPillMeta(")
        assertTrue(footerStart >= 0 && footerEnd > footerStart)
        val footerBlock = messageBubbleSrc.substring(footerStart, footerEnd)
        assertTrue(footerBlock.contains("fontSize = PebbleFont.caption"))
        assertFalse(footerBlock.contains("fontSize = PebbleFont.secondary"))

        val chatListSrc = androidMainFile("ui/chat/ChatMessageList.kt").readText()
        assertFalse(chatListSrc.contains("if (entry.showStamp) { Text(text = entry.stampText.ifEmpty { formatStamp(entry.createdAt) }, color = p.mute, fontSize = PebbleFont.secondary"))
        assertTrue(chatListSrc.contains("if (entry.showStamp) { Text(text = entry.stampText.ifEmpty { formatStamp(entry.createdAt) }, color = p.mute, fontSize = PebbleFont.caption"))

        val liveTurnCardSrc = androidMainFile("ui/chat/LiveTurnCard.kt").readText()
        assertTrue(liveTurnCardSrc.contains("ChatDetailVisibility.showThinking(store.resolvedUIMode)"))
        assertTrue(liveTurnCardSrc.contains("filterLiveTimelineItems(rawTimeline, showThinking = showThinking)"))
    }
}
