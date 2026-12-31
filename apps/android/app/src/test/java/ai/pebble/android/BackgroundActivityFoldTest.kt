package ai.pebble.android

import ai.pebble.android.data.BotTask
import ai.pebble.android.data.ChatCard
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.Ripple
import ai.pebble.android.data.StageRef
import ai.pebble.android.i18n.L
import ai.pebble.android.ui.chat.ActivityCategoryResult
import ai.pebble.android.ui.chat.BACKGROUND_ACTIVITY_MIN_GROUP_SIZE
import ai.pebble.android.ui.chat.BackgroundActivityCategory
import ai.pebble.android.ui.chat.BackgroundActivityCounts
import ai.pebble.android.ui.chat.BackgroundActivitySegment
import ai.pebble.android.ui.chat.CollabGroupStatus
import ai.pebble.android.ui.chat.TimelineAnchoredOverlay
import ai.pebble.android.ui.chat.buildBackgroundActivityStreamSegments
import ai.pebble.android.ui.chat.buildBackgroundActivitySummaryParts
import ai.pebble.android.ui.chat.buildChatStreamSegmentIndex
import ai.pebble.android.ui.chat.buildTimelineEntries
import ai.pebble.android.ui.chat.classifyRippleActivityCategory
import ai.pebble.android.ui.chat.classifyTaskActivityCategory
import ai.pebble.android.ui.chat.findBackgroundActivityBundleForMessage
import ai.pebble.android.ui.chat.firstElementIdOf
import ai.pebble.android.ui.chat.isBackgroundActivityExpanded
import ai.pebble.android.ui.chat.toggleBackgroundActivityExpanded
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class BackgroundActivityFoldTest {
    private val originalLang = L.lang

    @After
    fun restoreLang() {
        L.lang = originalLang
    }

    private fun makeTask(
        id: String,
        status: String,
        stalledAt: String? = null,
        pendingSummary: Boolean = false,
        replyToBotId: String? = null,
        createdAt: String = "2026-12-31T10:00:00Z",
    ): BotTask = BotTask(
        id = id,
        botId = "forge",
        kind = "worker",
        prompt = "work $id",
        status = status,
        stalledAt = stalledAt,
        pendingSummary = pendingSummary,
        replyToBotId = replyToBotId,
        createdAt = createdAt,
    )

    private fun stageTaskMsg(
        id: String,
        taskId: String,
        createdAt: String,
        subtitle: String = "completed",
    ): ChatMessage = ChatMessage(
        id = id,
        botId = "forge",
        role = "stage",
        text = "",
        createdAt = createdAt,
        stage = StageRef(id = "st-$taskId", kind = "task", taskId = taskId, title = "Task $taskId", subtitle = subtitle),
    )

    private fun stageRippleMsg(
        id: String,
        rippleId: String,
        createdAt: String,
        subtitle: String = "active",
    ): ChatMessage = ChatMessage(
        id = id,
        botId = "forge",
        role = "stage",
        text = "",
        createdAt = createdAt,
        stage = StageRef(id = "sr-$rippleId", kind = "ripple", rippleId = rippleId, title = "Ripple $rippleId", subtitle = subtitle),
    )

    private fun taskErrorReceiptMsg(
        id: String,
        taskId: String,
        text: String,
        createdAt: String,
    ): ChatMessage = ChatMessage(
        id = id,
        botId = "forge",
        role = "system",
        from = "error",
        text = text,
        createdAt = createdAt,
        stage = StageRef(id = "st-$taskId", kind = "task", taskId = taskId, title = "Task $taskId"),
    )

    private fun translateFor(lang: String): (String, Map<String, Any>) -> String {
        L.lang = lang
        return { key, vars -> if (vars.isEmpty()) L.t(key) else L.t(key, vars) }
    }

    @Test
    fun zeroAndOneBackgroundItemBetweenProseBubblesAreNeverPacked() {
        assertEquals(2, BACKGROUND_ACTIVITY_MIN_GROUP_SIZE)
        val emptyBuilt = buildBackgroundActivityStreamSegments(entries = emptyList(), botId = "forge")
        assertTrue(emptyBuilt.segments.isEmpty())

        val tasksById = mapOf(
            "t-run" to makeTask("t-run", "running"),
            "t-cancel" to makeTask("t-cancel", "cancelled"),
            "t-fail" to makeTask("t-fail", "failed"),
        )
        val ripplesById = mapOf(
            "r-act" to Ripple(id = "r-act", botId = "forge", title = "R", status = "active"),
        )

        val msgs = listOf(
            ChatMessage(id = "u1", botId = "forge", role = "user", text = "hi", createdAt = "2026-12-31T10:00:00Z"),
            ChatMessage(id = "c1", botId = "forge", role = "bot_out", from = "bot:forge", to = "bot:prism", text = "ping", createdAt = "2026-12-31T10:00:01Z"),
            ChatMessage(id = "a1", botId = "forge", role = "assistant", text = "reply 1", createdAt = "2026-12-31T10:00:02Z"),
            stageTaskMsg("m-t1", "t-run", "2026-12-31T10:00:03Z", "running"),
            ChatMessage(id = "a2", botId = "forge", role = "assistant", text = "reply 2", createdAt = "2026-12-31T10:00:04Z"),
            stageTaskMsg("m-t2", "t-cancel", "2026-12-31T10:00:05Z", "cancelled"),
            ChatMessage(id = "a3", botId = "forge", role = "assistant", text = "reply 3", createdAt = "2026-12-31T10:00:06Z"),
            stageTaskMsg("m-t3", "t-fail", "2026-12-31T10:00:07Z", "failed"),
            ChatMessage(id = "a4", botId = "forge", role = "assistant", text = "reply 4", createdAt = "2026-12-31T10:00:08Z"),
            stageRippleMsg("m-r1", "r-act", "2026-12-31T10:00:09Z", "active"),
            ChatMessage(id = "a5", botId = "forge", role = "assistant", text = "reply 5", createdAt = "2026-12-31T10:00:10Z"),
        )
        val entries = buildTimelineEntries(msgs, showContextStats = false)
        val built = buildBackgroundActivityStreamSegments(
            entries = entries,
            trailingOverlays = listOf(TimelineAnchoredOverlay.Task(makeTask("t-live-only", "running"))),
            botId = "forge",
            taskLookup = { tid, _ -> tasksById[tid] },
            rippleLookup = { rid, _ -> ripplesById[rid] },
        )

        assertEquals(entries.size + 1, built.segments.size)
        assertFalse(
            "single background item between prose bubbles or at tail must stay unwrapped",
            built.segments.any { it is BackgroundActivitySegment.Bundle },
        )
    }

    @Test
    fun twoOrMoreMixedBackgroundItemsPackIntoOneSummaryRowWithRedFailureAlert() {
        val tasksById = mapOf(
            "t1" to makeTask("t1", "running"),
            "t2" to makeTask("t2", "queued"),
            "t3" to makeTask("t3", "cancelled"),
            "t4" to makeTask("t4", "failed"),
        )
        val msgs = listOf(
            ChatMessage(id = "u1", botId = "forge", role = "user", text = "ship wave", createdAt = "2026-12-31T10:00:00Z"),
            stageTaskMsg("m1", "t1", "2026-12-31T10:00:01Z", "running"),
            stageTaskMsg("m2", "t2", "2026-12-31T10:00:02Z", "queued"),
            ChatMessage(id = "c1a", botId = "forge", role = "bot_out", from = "bot:forge", to = "bot:prism", text = "p1", createdAt = "2026-12-31T10:00:03Z"),
            ChatMessage(id = "c1b", botId = "forge", role = "bot_in", from = "bot:prism", to = "bot:forge", text = "p2", createdAt = "2026-12-31T10:00:03Z"),
            ChatMessage(id = "c2a", botId = "forge", role = "bot_out", from = "bot:forge", to = "bot:radar", text = "r1", createdAt = "2026-12-31T10:00:04Z"),
            ChatMessage(id = "c3a", botId = "forge", role = "bot_out", from = "bot:forge", to = "bot:chief", text = "ch1", createdAt = "2026-12-31T10:00:05Z"),
            stageTaskMsg("m3", "t3", "2026-12-31T10:00:06Z", "cancelled"),
            stageTaskMsg("m4", "t4", "2026-12-31T10:00:07Z", "failed"),
            ChatMessage(id = "a1", botId = "forge", role = "assistant", text = "all checked", createdAt = "2026-12-31T10:00:08Z"),
        )
        val entries = buildTimelineEntries(msgs, showContextStats = false)
        val built = buildBackgroundActivityStreamSegments(
            entries = entries,
            botId = "forge",
            taskLookup = { tid, _ -> tasksById[tid] },
        )

        assertEquals(3, built.segments.size)
        val bundleSeg = built.segments[1] as? BackgroundActivitySegment.Bundle
        assertNotNull(bundleSeg)
        val bundle = bundleSeg!!.bundle
        assertEquals("bg:task:t1", bundle.id)
        assertEquals(7, bundle.items.size)
        assertEquals(
            BackgroundActivityCounts(
                total = 7,
                running = 2,
                crossBot = 3,
                completed = 0,
                cancelled = 1,
                failed = 1,
                hasActiveRunning = true,
            ),
            bundle.counts,
        )
        assertEquals(listOf("m1", "m2", "c1a", "c1b", "c2a", "c3a", "m3", "m4"), bundle.messageIds)

        val zh = buildBackgroundActivitySummaryParts(bundle.counts, translateFor("zh-CN"))
        assertEquals("后台动态", zh.title)
        assertEquals(listOf("2 运行中", "3 跨 Bot", "1 已取消"), zh.neutralParts)
        assertTrue(zh.hasFailed)
        assertEquals("1 失败", zh.failedLabel)
        assertEquals("后台动态 · 2 运行中 · 3 跨 Bot · 1 已取消 · 1 失败", zh.plainText)

        val en = buildBackgroundActivitySummaryParts(bundle.counts, translateFor("en"))
        assertEquals("Background activity", en.title)
        assertEquals(listOf("2 running", "3 cross-bot", "1 cancelled"), en.neutralParts)
        assertTrue(en.hasFailed)
        assertEquals("1 failed", en.failedLabel)
        assertEquals("Background activity · 2 running · 3 cross-bot · 1 cancelled · 1 failed", en.plainText)
    }

    @Test
    fun summaryOmitsZeroCountsAndMatchesSpecExampleVerbatim() {
        val counts = BackgroundActivityCounts(
            total = 6,
            running = 2,
            crossBot = 3,
            completed = 0,
            cancelled = 0,
            failed = 1,
            hasActiveRunning = true,
        )
        val zh = buildBackgroundActivitySummaryParts(counts, translateFor("zh-CN"))
        assertEquals("后台动态 · 2 运行中 · 3 跨 Bot · 1 失败", zh.plainText)
        assertTrue(zh.hasFailed)
        assertEquals("1 失败", zh.failedLabel)

        val en = buildBackgroundActivitySummaryParts(counts, translateFor("en"))
        assertEquals("Background activity · 2 running · 3 cross-bot · 1 failed", en.plainText)
        assertTrue(en.hasFailed)
        assertEquals("1 failed", en.failedLabel)

        val cancelledOnly = BackgroundActivityCounts(
            total = 2,
            running = 0,
            crossBot = 0,
            completed = 0,
            cancelled = 2,
            failed = 0,
            hasActiveRunning = false,
        )
        val zhCancel = buildBackgroundActivitySummaryParts(cancelledOnly, translateFor("zh-CN"))
        assertEquals("后台动态 · 2 已取消", zhCancel.plainText)
        assertFalse(zhCancel.hasFailed)
        assertNull(zhCancel.failedLabel)
    }

    @Test
    fun failedCrossBotCollabFailedRippleAndTaskErrorReceiptsTriggerAccurateCounts() {
        val tasksById = mapOf(
            "t-err" to makeTask("t-err", "failed"),
            "t-can" to makeTask("t-can", "cancelled"),
        )
        val ripplesById = mapOf(
            "r-fail" to Ripple(id = "r-fail", botId = "forge", title = "RF", status = "failed"),
            "r-can" to Ripple(id = "r-can", botId = "forge", title = "RC", status = "cancelled"),
        )
        val msgs = listOf(
            ChatMessage(id = "cb1", botId = "forge", role = "bot_out", from = "bot:forge", to = "bot:prism", text = "bad", createdAt = "2026-12-31T10:00:00Z"),
            ChatMessage(id = "cr1", botId = "forge", role = "bot_out", from = "bot:forge", to = "bot:radar", text = "run", createdAt = "2026-12-31T10:00:01Z"),
            stageRippleMsg("mr1", "r-fail", "2026-12-31T10:00:02Z", "failed"),
            stageRippleMsg("mr2", "r-can", "2026-12-31T10:00:03Z", "cancelled"),
            taskErrorReceiptMsg("me1", "t-err", "Task failed: timeout", "2026-12-31T10:00:04Z"),
            taskErrorReceiptMsg("me2", "t-can", "Task cancelled: user stop", "2026-12-31T10:00:05Z"),
        )
        val entries = buildTimelineEntries(msgs, showContextStats = false)
        val collabStatus = mapOf(
            "collab_cb1" to CollabGroupStatus.FAILED,
            "collab_cr1" to CollabGroupStatus.RUNNING,
        )
        val built = buildBackgroundActivityStreamSegments(
            entries = entries,
            botId = "forge",
            collabStatusByEntryId = collabStatus,
            taskLookup = { tid, _ -> tasksById[tid] },
            rippleLookup = { rid, _ -> ripplesById[rid] },
        )
        assertEquals(1, built.segments.size)
        val bundle = (built.segments[0] as BackgroundActivitySegment.Bundle).bundle
        assertEquals(
            BackgroundActivityCounts(
                total = 6,
                running = 0,
                crossBot = 1,
                completed = 0,
                cancelled = 2,
                failed = 3,
                hasActiveRunning = true,
            ),
            bundle.counts,
        )
    }

    @Test
    fun proseCardsUnreadDividerSplitCleanlyAndTrailingBackgroundPacks() {
        val tasksById = mapOf(
            "t1" to makeTask("t1", "completed"),
            "t2" to makeTask("t2", "completed"),
            "t3" to makeTask("t3", "running"),
            "t4" to makeTask("t4", "failed"),
            "t5" to makeTask("t5", "completed"),
        )
        val msgs = listOf(
            ChatMessage(id = "u1", botId = "forge", role = "user", text = "start", createdAt = "2026-12-31T10:00:00Z"),
            stageTaskMsg("m1", "t1", "2026-12-31T10:00:01Z"),
            stageTaskMsg("m2", "t2", "2026-12-31T10:00:02Z"),
            ChatMessage(id = "a1", botId = "forge", role = "assistant", text = "mid", createdAt = "2026-12-31T10:00:03Z"),
            stageTaskMsg("m3", "t3", "2026-12-31T10:00:04Z", "running"),
            ChatMessage(
                id = "card1",
                botId = "forge",
                role = "card",
                text = "",
                createdAt = "2026-12-31T10:00:05Z",
                card = ChatCard(id = "c1", kind = "confirm", title = "Confirm?", status = "pending"),
            ),
            stageTaskMsg("m4", "t4", "2026-12-31T10:00:06Z", "failed"),
            ChatMessage(id = "a2", botId = "forge", role = "assistant", text = "after confirm", createdAt = "2026-12-31T10:00:07Z"),
            stageTaskMsg("m5", "t5", "2026-12-31T10:00:08Z"),
        )
        val entries = buildTimelineEntries(msgs, showContextStats = false)
        val built = buildBackgroundActivityStreamSegments(
            entries = entries,
            trailingOverlays = listOf(TimelineAnchoredOverlay.Task(makeTask("t6", "running", createdAt = "2026-12-31T10:00:09Z"))),
            botId = "forge",
            taskLookup = { tid, _ -> tasksById[tid] },
        )
        val shape = built.segments.map { seg ->
            when (seg) {
                is BackgroundActivitySegment.Bundle -> "bg:${seg.bundle.items.size}"
                is BackgroundActivitySegment.Single -> seg.id
            }
        }
        assertEquals(listOf("u1", "bg:2", "a1", "m3", "card1", "m4", "a2", "bg:2"), shape)

        // Unread divider mid-run splits without swallowing boundary
        val unreadMsgs = listOf(
            ChatMessage(id = "u1", botId = "forge", role = "user", text = "go", createdAt = "2026-12-31T10:00:00Z"),
            stageTaskMsg("s1", "t1", "2026-12-31T10:00:01Z"),
            stageTaskMsg("s2", "t2", "2026-12-31T10:00:02Z"),
            stageTaskMsg("s3", "t3", "2026-12-31T10:00:03Z", "running"),
        )
        val unreadEntries = buildTimelineEntries(unreadMsgs, showContextStats = false)
        val unreadBuilt = buildBackgroundActivityStreamSegments(
            entries = unreadEntries,
            botId = "forge",
            unreadDividerEntryId = "s2",
            taskLookup = { tid, _ -> tasksById[tid] },
        )
        assertEquals("s2", unreadBuilt.unreadDividerElementId)
        assertEquals(3, unreadBuilt.segments.size)
        assertEquals("s1", unreadBuilt.segments[1].id)
        val unreadBundle = unreadBuilt.segments[2] as BackgroundActivitySegment.Bundle
        assertEquals("s2", firstElementIdOf(unreadBundle))
        assertEquals(2, unreadBundle.bundle.items.size)
    }

    @Test
    fun hiddenItemsAreSkippedWithoutFalselySplittingRuns() {
        val tasksById = mapOf(
            "t1" to makeTask("t1", "completed"),
            "t-xbot" to makeTask("t-xbot", "completed", replyToBotId = "prism"),
            "t2" to makeTask("t2", "running"),
        )
        val msgs = listOf(
            stageTaskMsg("m1", "t1", "2026-12-31T10:00:01Z"),
            stageTaskMsg("m-xbot", "t-xbot", "2026-12-31T10:00:02Z"),
            ChatMessage(id = "ar1", botId = "forge", role = "agent_reply", text = "", tools = listOf("rg"), createdAt = "2026-12-31T10:00:03Z"),
            stageTaskMsg("m2", "t2", "2026-12-31T10:00:04Z", "running"),
        )
        val entries = buildTimelineEntries(msgs, showContextStats = false)

        val noTools = buildBackgroundActivityStreamSegments(
            entries = entries,
            botId = "forge",
            showTools = false,
            showSubagents = true,
            taskLookup = { tid, _ -> tasksById[tid] },
        )
        assertEquals(1, noTools.segments.size)
        val bundle = noTools.segments[0] as BackgroundActivitySegment.Bundle
        assertEquals(2, bundle.bundle.items.size)

        val noSub = buildBackgroundActivityStreamSegments(
            entries = entries,
            botId = "forge",
            showTools = true,
            showSubagents = false,
            taskLookup = { tid, _ -> tasksById[tid] },
        )
        assertEquals(listOf("ar1"), noSub.segments.map { it.id })
    }

    @Test
    fun anchorKeyStaysStableAcrossLiveToStagePromotionAppendsAndTopPrepends() {
        val u1 = ChatMessage(id = "u1", botId = "forge", role = "user", text = "run", createdAt = "2026-12-31T10:00:00Z")
        val t1Live = makeTask("t1", "running", createdAt = "2026-12-31T10:00:01Z")
        val t2Live = makeTask("t2", "running", createdAt = "2026-12-31T10:00:02Z")

        val step1 = buildBackgroundActivityStreamSegments(
            entries = buildTimelineEntries(listOf(u1), showContextStats = false),
            trailingOverlays = listOf(
                TimelineAnchoredOverlay.Task(t1Live),
                TimelineAnchoredOverlay.Task(t2Live),
            ),
            botId = "forge",
        )
        val bg1 = (step1.segments[1] as BackgroundActivitySegment.Bundle).bundle
        assertEquals("bg:task:t1", bg1.id)

        var expandedMap: Map<String, Boolean> = emptyMap()
        assertFalse(isBackgroundActivityExpanded(expandedMap, bg1.id))
        expandedMap = toggleBackgroundActivityExpanded(expandedMap, bg1.id)
        assertTrue(isBackgroundActivityExpanded(expandedMap, bg1.id))

        val tasks2 = mapOf(
            "t1" to makeTask("t1", "completed", createdAt = "2026-12-31T10:00:01Z"),
            "t2" to makeTask("t2", "failed", createdAt = "2026-12-31T10:00:02Z"),
        )
        val step2Msgs = listOf(
            u1,
            stageTaskMsg("m-st-t1", "t1", "2026-12-31T10:00:01Z", "completed"),
            stageTaskMsg("m-st-t2", "t2", "2026-12-31T10:00:02Z", "failed"),
            ChatMessage(id = "c1", botId = "forge", role = "bot_out", from = "bot:forge", to = "bot:prism", text = "hi", createdAt = "2026-12-31T10:00:03Z"),
        )
        val step2 = buildBackgroundActivityStreamSegments(
            entries = buildTimelineEntries(step2Msgs, showContextStats = false),
            botId = "forge",
            taskLookup = { tid, _ -> tasks2[tid] },
        )
        val bg2 = (step2.segments[1] as BackgroundActivitySegment.Bundle).bundle
        assertEquals(bg1.id, bg2.id)
        assertTrue(isBackgroundActivityExpanded(expandedMap, bg2.id))
        assertEquals(1, bg2.counts.completed)
        assertEquals(1, bg2.counts.failed)
        assertEquals(1, bg2.counts.crossBot)

        val step3Msgs = listOf(
            ChatMessage(id = "u0", botId = "forge", role = "user", text = "earlier", createdAt = "2026-12-31T09:00:00Z"),
            ChatMessage(id = "a0", botId = "forge", role = "assistant", text = "earlier reply", createdAt = "2026-12-31T09:00:01Z"),
        ) + step2Msgs
        val step3 = buildBackgroundActivityStreamSegments(
            entries = buildTimelineEntries(step3Msgs, showContextStats = false),
            botId = "forge",
            taskLookup = { tid, _ -> tasks2[tid] },
        )
        val bg3 = (step3.segments[3] as BackgroundActivitySegment.Bundle).bundle
        assertEquals(bg1.id, bg3.id)
        assertTrue(isBackgroundActivityExpanded(expandedMap, bg3.id))

        assertEquals(bg1.id, findBackgroundActivityBundleForMessage(step3.segments, "c1")?.id)
        assertEquals(bg1.id, findBackgroundActivityBundleForMessage(step3.segments, "m-st-t2")?.id)
        assertNull(findBackgroundActivityBundleForMessage(step3.segments, "u1"))

        val segIdx = buildChatStreamSegmentIndex(
            beforeSegments = step3.segments,
            hasMidLiveIndicator = false,
            afterSegments = emptyList(),
            hasTrailingLiveOrCompacting = false,
            trailingSegments = emptyList(),
            topHeaderOffset = 1,
        )
        val collabTarget = segIdx.targetByMessageId["c1"]
        assertNotNull(collabTarget)
        assertEquals(4, collabTarget!!.lazyIndex) // topHeaderOffset 1 + segment index 3
        assertEquals(bg1.id, collabTarget.bundleId)
        assertEquals("collab_c1", collabTarget.collabId)

        expandedMap = toggleBackgroundActivityExpanded(expandedMap, bg3.id)
        assertFalse(isBackgroundActivityExpanded(expandedMap, bg3.id))
    }

    @Test
    fun taskAndRippleCategoryHelpersCoverAllActiveAndTerminalStates() {
        assertEquals(ActivityCategoryResult(BackgroundActivityCategory.RUNNING, true), classifyTaskActivityCategory(makeTask("t", "running")))
        assertEquals(ActivityCategoryResult(BackgroundActivityCategory.RUNNING, true), classifyTaskActivityCategory(makeTask("t", "queued")))
        assertEquals(ActivityCategoryResult(BackgroundActivityCategory.RUNNING, true), classifyTaskActivityCategory(makeTask("t", "waiting")))
        assertEquals(ActivityCategoryResult(BackgroundActivityCategory.RUNNING, true), classifyTaskActivityCategory(makeTask("t", "paused_quota")))
        assertEquals(ActivityCategoryResult(BackgroundActivityCategory.RUNNING, true), classifyTaskActivityCategory(makeTask("t", "paused_offline")))
        assertEquals(ActivityCategoryResult(BackgroundActivityCategory.RUNNING, true), classifyTaskActivityCategory(makeTask("t", "waiting_approval")))
        assertEquals(ActivityCategoryResult(BackgroundActivityCategory.RUNNING, true), classifyTaskActivityCategory(makeTask("t", "waiting_takeover")))
        assertEquals(ActivityCategoryResult(BackgroundActivityCategory.RUNNING, true), classifyTaskActivityCategory(makeTask("t", "running", stalledAt = "2026-12-31T10:00:00Z")))
        assertEquals(ActivityCategoryResult(BackgroundActivityCategory.RUNNING, true), classifyTaskActivityCategory(makeTask("t", "completed", pendingSummary = true)))
        assertEquals(ActivityCategoryResult(BackgroundActivityCategory.COMPLETED, false), classifyTaskActivityCategory(makeTask("t", "completed")))
        assertEquals(ActivityCategoryResult(BackgroundActivityCategory.CANCELLED, false), classifyTaskActivityCategory(makeTask("t", "cancelled")))
        assertEquals(ActivityCategoryResult(BackgroundActivityCategory.FAILED, false), classifyTaskActivityCategory(makeTask("t", "failed")))

        assertEquals(ActivityCategoryResult(BackgroundActivityCategory.RUNNING, true), classifyRippleActivityCategory(Ripple(id = "r", botId = "forge", status = "active")))
        assertEquals(ActivityCategoryResult(BackgroundActivityCategory.RUNNING, true), classifyRippleActivityCategory(Ripple(id = "r", botId = "forge", status = "paused")))
        assertEquals(ActivityCategoryResult(BackgroundActivityCategory.COMPLETED, false), classifyRippleActivityCategory(Ripple(id = "r", botId = "forge", status = "completed")))
        assertEquals(ActivityCategoryResult(BackgroundActivityCategory.CANCELLED, false), classifyRippleActivityCategory(Ripple(id = "r", botId = "forge", status = "cancelled")))
        assertEquals(ActivityCategoryResult(BackgroundActivityCategory.CANCELLED, false), classifyRippleActivityCategory(Ripple(id = "r", botId = "forge", status = "closed")))
        assertEquals(ActivityCategoryResult(BackgroundActivityCategory.FAILED, false), classifyRippleActivityCategory(Ripple(id = "r", botId = "forge", status = "failed")))
    }

    @Test
    fun allNineAndroidLocalesIncludeChatBgActivityKeys() {
        val keys = listOf(
            "chatBgActivityTitle",
            "chatBgActivityRunning",
            "chatBgActivityCrossBot",
            "chatBgActivityCompleted",
            "chatBgActivityCancelled",
            "chatBgActivityFailed",
            "chatBgActivityExpandHint",
            "chatBgActivityCollapseHint",
        )
        for (loc in L.supportedLangs) {
            L.lang = loc
            for (key in keys) {
                val resolved = L.t(key, mapOf("count" to 2))
                assertNotEquals("$loc missing translation for $key", key, resolved)
                assertTrue("$loc empty translation for $key", resolved.isNotBlank())
            }
        }
    }
}
