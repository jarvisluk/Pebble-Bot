package ai.pebble.android.ui.chat

import ai.pebble.android.data.BotTask
import ai.pebble.android.data.ChatMessage
import ai.pebble.android.data.Ripple
import ai.pebble.android.data.StageKind
import androidx.compose.runtime.Immutable

internal const val BACKGROUND_ACTIVITY_MIN_GROUP_SIZE: Int = 2

internal enum class BackgroundActivityCategory {
    RUNNING,
    CROSS_BOT,
    COMPLETED,
    CANCELLED,
    FAILED,
}

@Immutable
internal data class BackgroundActivityCounts(
    val total: Int,
    val running: Int,
    val crossBot: Int,
    val completed: Int,
    val cancelled: Int,
    val failed: Int,
    val hasActiveRunning: Boolean,
) {
    val hasFailed: Boolean get() = failed > 0
}

@Immutable
internal data class BackgroundActivitySummaryView(
    val title: String,
    val neutralParts: List<String>,
    val failedLabel: String?,
    val hasFailed: Boolean,
    val hasActiveRunning: Boolean,
    val plainText: String,
) {
    val neutralLine: String get() = neutralParts.joinToString(" \u00b7 ")
}

@Immutable
internal sealed interface ChatStreamElement {
    val id: String
    val createdAt: String?

    @Immutable
    data class Entry(
        val entry: TimelineEntry,
        val origIndex: Int,
    ) : ChatStreamElement {
        override val id: String get() = entry.id
        override val createdAt: String? get() = entry.createdAt
    }

    @Immutable
    data class Overlay(
        val overlay: TimelineAnchoredOverlay,
    ) : ChatStreamElement {
        override val id: String get() = overlay.key
        override val createdAt: String? get() = overlay.createdAt
    }
}

@Immutable
internal data class BackgroundActivityClassification(
    val category: BackgroundActivityCategory,
    val isActiveRunning: Boolean,
    val anchorId: String,
    val createdAt: String?,
    val messageIds: List<String>,
)

internal sealed interface ChatStreamClassification {
    data class Background(val info: BackgroundActivityClassification) : ChatStreamClassification
    data object Boundary : ChatStreamClassification
    data object Hidden : ChatStreamClassification
}

@Immutable
internal data class BgActivityBundleItem(
    val element: ChatStreamElement,
    val classification: BackgroundActivityClassification,
)

@Immutable
internal data class BackgroundActivityBundle(
    val id: String,
    val anchorKey: String,
    val createdAt: String?,
    val items: List<BgActivityBundleItem>,
    val counts: BackgroundActivityCounts,
    val messageIds: List<String>,
    val firstElementId: String,
)

@Immutable
internal sealed interface BackgroundActivitySegment {
    val id: String
    val contentType: String

    @Immutable
    data class Single(val element: ChatStreamElement) : BackgroundActivitySegment {
        override val id: String get() = element.id
        override val contentType: String
            get() = when (element) {
                is ChatStreamElement.Entry -> when (val e = element.entry) {
                    is TimelineEntry.Collab -> "collab"
                    is TimelineEntry.Message -> "msg_${e.msg.role}"
                }
                is ChatStreamElement.Overlay -> element.overlay.contentType
            }
    }

    @Immutable
    data class Bundle(val bundle: BackgroundActivityBundle) : BackgroundActivitySegment {
        override val id: String get() = bundle.id
        override val contentType: String get() = "bg_activity_bundle"
    }
}

@Immutable
internal data class BuiltStreamSegments(
    val segments: List<BackgroundActivitySegment>,
    val unreadDividerElementId: String?,
)

@Immutable
internal data class SegmentMessageTarget(
    val lazyIndex: Int,
    val segmentKey: String,
    val entryId: String,
    val bundleId: String? = null,
    val collabId: String? = null,
)

@Immutable
internal data class ChatStreamSegmentIndex(
    val lazyIndexByKey: Map<String, Int>,
    val displayIndexByKey: Map<String, Int>,
    val lastDisplayIndex: Int,
    val targetByMessageId: Map<String, SegmentMessageTarget>,
    val targetByEntryId: Map<String, SegmentMessageTarget>,
)

internal data class ActivityCategoryResult(
    val category: BackgroundActivityCategory,
    val isActiveRunning: Boolean,
)

private val ACTIVE_BG_TASK_STATUSES: Set<String> = setOf(
    "queued",
    "running",
    "waiting",
    "paused_quota",
    "paused_offline",
    "waiting_approval",
    "waiting_question",
    "waiting_secret",
    "waiting_takeover",
    "waiting_confirm",
)

private fun isTaskCancelledText(text: String?): Boolean {
    if (text.isNullOrBlank()) return false
    val trimmed = text.trimStart()
    if (!trimmed.startsWith("Task cancelled", ignoreCase = true) &&
        !trimmed.startsWith("Task canceled", ignoreCase = true)
    ) {
        return false
    }
    val prefixLen = if (trimmed.startsWith("Task cancelled", ignoreCase = true)) 14 else 13
    return trimmed.length == prefixLen || !trimmed[prefixLen].isLetterOrDigit()
}

internal fun classifyTaskActivityCategory(
    task: BotTask? = null,
    fallbackStatus: String? = null,
): ActivityCategoryResult {
    val rawStatus = (task?.status?.takeIf { it.isNotBlank() } ?: fallbackStatus ?: "completed")
        .trim()
        .lowercase()
    val stalled = task?.isStalled == true
    val pendingSummary = task?.isPendingSummary == true
    if (stalled || pendingSummary || rawStatus in ACTIVE_BG_TASK_STATUSES || isSubBotLive(rawStatus, task?.stalledAt)) {
        return ActivityCategoryResult(BackgroundActivityCategory.RUNNING, isActiveRunning = true)
    }
    return when (rawStatus) {
        "failed" -> ActivityCategoryResult(BackgroundActivityCategory.FAILED, isActiveRunning = false)
        "cancelled", "canceled" -> ActivityCategoryResult(BackgroundActivityCategory.CANCELLED, isActiveRunning = false)
        else -> ActivityCategoryResult(BackgroundActivityCategory.COMPLETED, isActiveRunning = false)
    }
}

internal fun classifyRippleActivityCategory(
    ripple: Ripple? = null,
    fallbackStatus: String? = null,
): ActivityCategoryResult {
    val rawStatus = (ripple?.status?.takeIf { it.isNotBlank() } ?: fallbackStatus ?: "active")
        .trim()
        .lowercase()
    return when (rawStatus) {
        "failed" -> ActivityCategoryResult(BackgroundActivityCategory.FAILED, isActiveRunning = false)
        "cancelled", "canceled", "closed" -> ActivityCategoryResult(BackgroundActivityCategory.CANCELLED, isActiveRunning = false)
        "completed" -> ActivityCategoryResult(BackgroundActivityCategory.COMPLETED, isActiveRunning = false)
        "active", "paused", "" -> ActivityCategoryResult(BackgroundActivityCategory.RUNNING, isActiveRunning = true)
        else -> ActivityCategoryResult(BackgroundActivityCategory.COMPLETED, isActiveRunning = false)
    }
}

internal fun classifyChatStreamElement(
    element: ChatStreamElement,
    botId: String,
    showTools: Boolean = true,
    showSubagents: Boolean = true,
    startsNewSection: Boolean = false,
    collabStatusByEntryId: Map<String, CollabGroupStatus> = emptyMap(),
    taskLookup: (taskId: String, targetBotId: String) -> BotTask? = { _, _ -> null },
    rippleLookup: (rippleId: String, targetBotId: String) -> Ripple? = { _, _ -> null },
): ChatStreamClassification {
    when (element) {
        is ChatStreamElement.Overlay -> {
            return when (val ov = element.overlay) {
                is TimelineAnchoredOverlay.Task -> {
                    if (!showSubagents || ov.task.isCrossBotCollab) {
                        if (startsNewSection) ChatStreamClassification.Boundary else ChatStreamClassification.Hidden
                    } else {
                        val cat = classifyTaskActivityCategory(ov.task)
                        ChatStreamClassification.Background(
                            BackgroundActivityClassification(
                                category = cat.category,
                                isActiveRunning = cat.isActiveRunning,
                                anchorId = "task:${ov.task.id}",
                                createdAt = ov.task.createdAt,
                                messageIds = emptyList(),
                            ),
                        )
                    }
                }
                is TimelineAnchoredOverlay.Approval,
                is TimelineAnchoredOverlay.Question,
                is TimelineAnchoredOverlay.Secret -> ChatStreamClassification.Boundary
            }
        }
        is ChatStreamElement.Entry -> {
            return when (val entry = element.entry) {
                is TimelineEntry.Collab -> {
                    val status = collabStatusByEntryId[entry.id] ?: CollabGroupStatus.COMPLETED
                    val msgIds = ArrayList<String>(entry.items.size)
                    for (m in entry.items) {
                        if (m.id.isNotEmpty()) msgIds.add(m.id)
                    }
                    ChatStreamClassification.Background(
                        BackgroundActivityClassification(
                            category = if (status == CollabGroupStatus.FAILED) {
                                BackgroundActivityCategory.FAILED
                            } else {
                                BackgroundActivityCategory.CROSS_BOT
                            },
                            isActiveRunning = status == CollabGroupStatus.RUNNING,
                            anchorId = "collab:${entry.id}",
                            createdAt = entry.createdAt,
                            messageIds = msgIds,
                        ),
                    )
                }
                is TimelineEntry.Message -> {
                    val m: ChatMessage = entry.msg
                    when (m.role) {
                        "agent_reply" -> {
                            if (!showTools) {
                                val hasTools = m.tools.orEmpty().any { it.isNotBlank() }
                                val hasText = m.body.isNotBlank()
                                if ((hasTools || !hasText) && !startsNewSection) {
                                    return ChatStreamClassification.Hidden
                                }
                            }
                            ChatStreamClassification.Boundary
                        }
                        "stage" -> {
                            val st = m.stage
                                ?: return if (startsNewSection) ChatStreamClassification.Boundary else ChatStreamClassification.Hidden
                            val targetBotId = m.botId.orEmpty().ifEmpty { botId }
                            if (st.resolvedKind == StageKind.TASK) {
                                val rawTaskId = st.taskId?.trim().orEmpty()
                                if (rawTaskId.isNotEmpty()) {
                                    val liveTask = taskLookup(rawTaskId, targetBotId)
                                    if (liveTask?.isCrossBotCollab == true || !showSubagents) {
                                        return if (startsNewSection) ChatStreamClassification.Boundary else ChatStreamClassification.Hidden
                                    }
                                    val cat = classifyTaskActivityCategory(liveTask, st.subtitle)
                                    return ChatStreamClassification.Background(
                                        BackgroundActivityClassification(
                                            category = cat.category,
                                            isActiveRunning = cat.isActiveRunning,
                                            anchorId = "task:$rawTaskId",
                                            createdAt = m.createdAt,
                                            messageIds = if (m.id.isNotEmpty()) listOf(m.id) else emptyList(),
                                        ),
                                    )
                                }
                            }
                            if (st.resolvedKind == StageKind.RIPPLE) {
                                val rawRippleId = st.rippleId?.trim().orEmpty()
                                if (rawRippleId.isNotEmpty()) {
                                    if (!showSubagents) {
                                        return if (startsNewSection) ChatStreamClassification.Boundary else ChatStreamClassification.Hidden
                                    }
                                    val liveRipple = rippleLookup(rawRippleId, targetBotId)
                                    val cat = classifyRippleActivityCategory(liveRipple, st.subtitle)
                                    return ChatStreamClassification.Background(
                                        BackgroundActivityClassification(
                                            category = cat.category,
                                            isActiveRunning = cat.isActiveRunning,
                                            anchorId = "ripple:$rawRippleId",
                                            createdAt = m.createdAt,
                                            messageIds = if (m.id.isNotEmpty()) listOf(m.id) else emptyList(),
                                        ),
                                    )
                                }
                            }
                            ChatStreamClassification.Boundary
                        }
                        "system" -> {
                            val errTaskId = m.stage?.taskId?.trim().orEmpty()
                            if (m.from == "error" && errTaskId.isNotEmpty()) {
                                val targetBotId = m.botId.orEmpty().ifEmpty { botId }
                                val liveTask = taskLookup(errTaskId, targetBotId)
                                val isCancelled = liveTask?.status?.trim()?.lowercase() in setOf("cancelled", "canceled") ||
                                    isTaskCancelledText(m.body)
                                ChatStreamClassification.Background(
                                    BackgroundActivityClassification(
                                        category = if (isCancelled) BackgroundActivityCategory.CANCELLED else BackgroundActivityCategory.FAILED,
                                        isActiveRunning = false,
                                        anchorId = "msg:${m.id}",
                                        createdAt = m.createdAt,
                                        messageIds = if (m.id.isNotEmpty()) listOf(m.id) else emptyList(),
                                    ),
                                )
                            } else {
                                ChatStreamClassification.Boundary
                            }
                        }
                        else -> ChatStreamClassification.Boundary
                    }
                }
            }
        }
    }
}

internal fun summarizeBackgroundActivityCounts(
    items: List<BgActivityBundleItem>,
): BackgroundActivityCounts {
    var running = 0
    var crossBot = 0
    var completed = 0
    var cancelled = 0
    var failed = 0
    var hasActiveRunning = false

    for (item in items) {
        val cls = item.classification
        if (cls.isActiveRunning) hasActiveRunning = true
        when (cls.category) {
            BackgroundActivityCategory.RUNNING -> running += 1
            BackgroundActivityCategory.CROSS_BOT -> crossBot += 1
            BackgroundActivityCategory.COMPLETED -> completed += 1
            BackgroundActivityCategory.CANCELLED -> cancelled += 1
            BackgroundActivityCategory.FAILED -> failed += 1
        }
    }

    return BackgroundActivityCounts(
        total = items.size,
        running = running,
        crossBot = crossBot,
        completed = completed,
        cancelled = cancelled,
        failed = failed,
        hasActiveRunning = hasActiveRunning,
    )
}

internal fun buildBackgroundActivitySummaryParts(
    counts: BackgroundActivityCounts,
    t: (key: String, vars: Map<String, Any>) -> String,
): BackgroundActivitySummaryView {
    val title = t("chatBgActivityTitle", emptyMap())
    val neutralParts = ArrayList<String>(4)
    if (counts.running > 0) {
        neutralParts.add(t("chatBgActivityRunning", mapOf("count" to counts.running)))
    }
    if (counts.crossBot > 0) {
        neutralParts.add(t("chatBgActivityCrossBot", mapOf("count" to counts.crossBot)))
    }
    if (counts.completed > 0) {
        neutralParts.add(t("chatBgActivityCompleted", mapOf("count" to counts.completed)))
    }
    if (counts.cancelled > 0) {
        neutralParts.add(t("chatBgActivityCancelled", mapOf("count" to counts.cancelled)))
    }
    val hasFailed = counts.failed > 0
    val failedLabel = if (hasFailed) {
        t("chatBgActivityFailed", mapOf("count" to counts.failed))
    } else {
        null
    }
    val allParts = ArrayList<String>(neutralParts.size + 2)
    allParts.add(title)
    allParts.addAll(neutralParts)
    if (failedLabel != null) allParts.add(failedLabel)
    return BackgroundActivitySummaryView(
        title = title,
        neutralParts = neutralParts,
        failedLabel = failedLabel,
        hasFailed = hasFailed,
        hasActiveRunning = counts.hasActiveRunning,
        plainText = allParts.joinToString(" \u00b7 "),
    )
}

internal fun groupBackgroundActivityElements(
    elements: List<ChatStreamElement>,
    botId: String,
    showTools: Boolean = true,
    showSubagents: Boolean = true,
    boundaryBeforeIndices: Set<Int> = emptySet(),
    collabStatusByEntryId: Map<String, CollabGroupStatus> = emptyMap(),
    taskLookup: (taskId: String, targetBotId: String) -> BotTask? = { _, _ -> null },
    rippleLookup: (rippleId: String, targetBotId: String) -> Ripple? = { _, _ -> null },
    minGroupSize: Int = BACKGROUND_ACTIVITY_MIN_GROUP_SIZE,
): List<BackgroundActivitySegment> {
    if (elements.isEmpty()) return emptyList()
    val threshold = minGroupSize.coerceAtLeast(2)
    val out = ArrayList<BackgroundActivitySegment>(elements.size)
    var run = ArrayList<BgActivityBundleItem>()

    fun flushRun() {
        if (run.isEmpty()) return
        if (run.size < threshold) {
            for (item in run) {
                out.add(BackgroundActivitySegment.Single(item.element))
            }
            run = ArrayList()
            return
        }
        val first = run[0]
        val counts = summarizeBackgroundActivityCounts(run)
        val msgIds = ArrayList<String>(run.size)
        for (item in run) {
            msgIds.addAll(item.classification.messageIds)
        }
        val anchorKey = first.classification.anchorId
        out.add(
            BackgroundActivitySegment.Bundle(
                BackgroundActivityBundle(
                    id = "bg:$anchorKey",
                    anchorKey = anchorKey,
                    createdAt = first.classification.createdAt,
                    items = run,
                    counts = counts,
                    messageIds = msgIds,
                    firstElementId = first.element.id,
                ),
            ),
        )
        run = ArrayList()
    }

    for (i in elements.indices) {
        val startsNew = i in boundaryBeforeIndices
        if (startsNew) {
            flushRun()
        }
        val element = elements[i]
        when (
            val cls = classifyChatStreamElement(
                element = element,
                botId = botId,
                showTools = showTools,
                showSubagents = showSubagents,
                startsNewSection = startsNew,
                collabStatusByEntryId = collabStatusByEntryId,
                taskLookup = taskLookup,
                rippleLookup = rippleLookup,
            )
        ) {
            ChatStreamClassification.Hidden -> continue
            ChatStreamClassification.Boundary -> {
                flushRun()
                out.add(BackgroundActivitySegment.Single(element))
            }
            is ChatStreamClassification.Background -> {
                run.add(BgActivityBundleItem(element = element, classification = cls.info))
            }
        }
    }
    flushRun()
    return out
}

internal fun buildBackgroundActivityStreamSegments(
    entries: List<TimelineEntry>,
    startIndex: Int = 0,
    endIndexExclusive: Int = entries.size,
    overlayByRowIndex: Map<Int, List<TimelineAnchoredOverlay>> = emptyMap(),
    trailingOverlays: List<TimelineAnchoredOverlay> = emptyList(),
    botId: String,
    showTools: Boolean = true,
    showSubagents: Boolean = true,
    unreadDividerEntryId: String? = null,
    collabStatusByEntryId: Map<String, CollabGroupStatus> = emptyMap(),
    taskLookup: (taskId: String, targetBotId: String) -> BotTask? = { _, _ -> null },
    rippleLookup: (rippleId: String, targetBotId: String) -> Ripple? = { _, _ -> null },
    minGroupSize: Int = BACKGROUND_ACTIVITY_MIN_GROUP_SIZE,
): BuiltStreamSegments {
    val safeStart = startIndex.coerceIn(0, entries.size)
    val safeEnd = endIndexExclusive.coerceIn(safeStart, entries.size)
    val flat = ArrayList<ChatStreamElement>((safeEnd - safeStart) + trailingOverlays.size + 4)
    val boundaries = HashSet<Int>()
    var unreadTargetElementId: String? = null

    for (idx in safeStart until safeEnd) {
        val entry = entries[idx]
        val isUnreadRow = unreadDividerEntryId != null && entry.id == unreadDividerEntryId
        val anchored = overlayByRowIndex[idx].orEmpty()
        if (anchored.isNotEmpty()) {
            for (oIdx in anchored.indices) {
                val ov = anchored[oIdx]
                if (isUnreadRow && oIdx == 0) {
                    boundaries.add(flat.size)
                    unreadTargetElementId = ov.key
                }
                flat.add(ChatStreamElement.Overlay(ov))
            }
        } else if (isUnreadRow) {
            boundaries.add(flat.size)
            unreadTargetElementId = entry.id
        }
        flat.add(ChatStreamElement.Entry(entry = entry, origIndex = idx))
    }

    for (ov in trailingOverlays) {
        flat.add(ChatStreamElement.Overlay(ov))
    }

    val segments = groupBackgroundActivityElements(
        elements = flat,
        botId = botId,
        showTools = showTools,
        showSubagents = showSubagents,
        boundaryBeforeIndices = boundaries,
        collabStatusByEntryId = collabStatusByEntryId,
        taskLookup = taskLookup,
        rippleLookup = rippleLookup,
        minGroupSize = minGroupSize,
    )
    return BuiltStreamSegments(
        segments = segments,
        unreadDividerElementId = unreadTargetElementId,
    )
}

internal fun firstElementIdOf(segment: BackgroundActivitySegment): String = when (segment) {
    is BackgroundActivitySegment.Single -> segment.element.id
    is BackgroundActivitySegment.Bundle -> segment.bundle.firstElementId
}

internal fun findBackgroundActivityBundleForMessage(
    segments: List<BackgroundActivitySegment>,
    messageId: String,
): BackgroundActivityBundle? {
    if (messageId.isEmpty()) return null
    for (seg in segments) {
        if (seg is BackgroundActivitySegment.Bundle && messageId in seg.bundle.messageIds) {
            return seg.bundle
        }
    }
    return null
}

internal fun isBackgroundActivityExpanded(
    expandedMap: Map<String, Boolean>,
    groupKey: String,
): Boolean = groupKey.isNotEmpty() && expandedMap[groupKey] == true

internal fun toggleBackgroundActivityExpanded(
    expandedMap: Map<String, Boolean>,
    groupKey: String,
): Map<String, Boolean> {
    if (groupKey.isEmpty()) return HashMap(expandedMap)
    val next = HashMap(expandedMap)
    if (next[groupKey] == true) {
        next.remove(groupKey)
    } else {
        next[groupKey] = true
    }
    return next
}

internal fun buildChatStreamSegmentIndex(
    beforeSegments: List<BackgroundActivitySegment>,
    hasMidLiveIndicator: Boolean,
    afterSegments: List<BackgroundActivitySegment>,
    hasTrailingLiveOrCompacting: Boolean,
    trailingSegments: List<BackgroundActivitySegment>,
    topHeaderOffset: Int = 0,
): ChatStreamSegmentIndex {
    val totalSegments = beforeSegments.size + afterSegments.size + trailingSegments.size
    val cap = (totalSegments * 2).coerceAtLeast(8)
    val lazyIndexByKey = HashMap<String, Int>(cap)
    val displayIndexByKey = HashMap<String, Int>(cap)
    val targetByMessageId = HashMap<String, SegmentMessageTarget>(cap)
    val targetByEntryId = HashMap<String, SegmentMessageTarget>(cap)

    var lazyIdx = topHeaderOffset
    var displayIdx = 0

    fun recordEntryElement(
        entry: TimelineEntry,
        segLazyIdx: Int,
        segKey: String,
        bundleId: String?,
    ) {
        when (entry) {
            is TimelineEntry.Message -> {
                val target = SegmentMessageTarget(
                    lazyIndex = segLazyIdx,
                    segmentKey = segKey,
                    entryId = entry.id,
                    bundleId = bundleId,
                    collabId = null,
                )
                targetByEntryId[entry.id] = target
                if (entry.msg.id.isNotEmpty()) {
                    targetByMessageId[entry.msg.id] = target
                }
            }
            is TimelineEntry.Collab -> {
                val target = SegmentMessageTarget(
                    lazyIndex = segLazyIdx,
                    segmentKey = segKey,
                    entryId = entry.id,
                    bundleId = bundleId,
                    collabId = entry.id,
                )
                targetByEntryId[entry.id] = target
                for (m in entry.items) {
                    if (m.id.isNotEmpty()) {
                        targetByMessageId[m.id] = target
                    }
                }
            }
        }
    }

    fun recordSegments(segments: List<BackgroundActivitySegment>) {
        for (seg in segments) {
            val curLazy = lazyIdx
            val curDisp = displayIdx
            lazyIndexByKey[seg.id] = curLazy
            displayIndexByKey[seg.id] = curDisp
            when (seg) {
                is BackgroundActivitySegment.Single -> {
                    val el = seg.element
                    if (el is ChatStreamElement.Entry) {
                        recordEntryElement(el.entry, curLazy, seg.id, bundleId = null)
                    }
                }
                is BackgroundActivitySegment.Bundle -> {
                    val b = seg.bundle
                    for (item in b.items) {
                        val el = item.element
                        if (el is ChatStreamElement.Entry) {
                            recordEntryElement(el.entry, curLazy, seg.id, bundleId = b.id)
                        }
                    }
                }
            }
            lazyIdx += 1
            displayIdx += 1
        }
    }

    recordSegments(beforeSegments)
    if (hasMidLiveIndicator) {
        lazyIdx += 1
    }
    recordSegments(afterSegments)
    if (hasTrailingLiveOrCompacting) {
        lazyIdx += 1
    }
    recordSegments(trailingSegments)

    return ChatStreamSegmentIndex(
        lazyIndexByKey = lazyIndexByKey,
        displayIndexByKey = displayIndexByKey,
        lastDisplayIndex = (displayIdx - 1).coerceAtLeast(-1),
        targetByMessageId = targetByMessageId,
        targetByEntryId = targetByEntryId,
    )
}
