package ai.pebble.android.data

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch

internal fun PebbleStore.syncUnreadFromBots(list: List<BotStatus>) {
    if (!serverSupportsReadSync) return
    val validIds = HashSet<String>(list.size * 2)
    for (b in list) {
        validIds.add(b.id)
        val st = unreadStateFromBotStatus(b)
        if (botReadStates[b.id] != st) {
            botReadStates[b.id] = st
        }
        val badge = st.effectiveBadgeCount
        if (badge > 0) {
            if (unread[b.id] != badge) unread[b.id] = badge
        } else if (unread.containsKey(b.id)) {
            unread.remove(b.id)
        }
    }
    for (stale in botReadStates.keys.toList()) {
        if (stale !in validIds) botReadStates.remove(stale)
    }
    for (stale in unread.keys.toList()) {
        if (stale !in validIds) unread.remove(stale)
    }
}

internal fun PebbleStore.syncUnreadFromSingleBotStatus(st: BotStatus) {
    if (!serverSupportsReadSync) return
    val next = unreadStateFromBotStatus(st)
    if (botReadStates[st.id] != next) {
        botReadStates[st.id] = next
    }
    val badge = next.effectiveBadgeCount
    if (badge > 0) {
        if (unread[st.id] != badge) unread[st.id] = badge
    } else if (unread.containsKey(st.id)) {
        unread.remove(st.id)
    }
}

internal fun PebbleStore.applyBotReadEvent(payload: BotReadPayload) {
    val bid = payload.botId.trim()
    if (bid.isEmpty()) return
    val st = unreadStateFromPayload(payload)
    if (botReadStates[bid] != st) {
        botReadStates[bid] = st
    }
    val badge = st.effectiveBadgeCount
    if (badge > 0) {
        if (unread[bid] != badge) unread[bid] = badge
    } else if (unread.containsKey(bid)) {
        unread.remove(bid)
    }
    if (st.lastReadMsgId.isNotEmpty()) {
        lastReportedReadMsgIds[bid] = st.lastReadMsgId
    }
    val idx = botIndexOf(bid)
    if (idx >= 0) {
        val updated = applyBotReadPayloadToStatus(bots[idx], payload)
        if (updated != bots[idx]) {
            val next = bots.toMutableList()
            next[idx] = updated
            bots = next
        }
    }
}

internal fun PebbleStore.scheduleMarkBotReadImpl(
    botId: String,
    lastReadMsgId: String? = null,
    immediate: Boolean = false,
) {
    val bid = botId.trim()
    if (bid.isEmpty()) return
    if (!serverSupportsReadSync) {
        unread.remove(bid)
        return
    }
    if (baseURL.isEmpty() || !isConnected) return
    val cleanMsgId = lastReadMsgId?.trim()?.takeIf { it.isNotEmpty() }
    val curState = botReadStates[bid]
    val hasServerUnread = curState?.hasUnread == true || (unread[bid] ?: 0) > 0
    if (!hasServerUnread && cleanMsgId != null) {
        if (cleanMsgId == lastReportedReadMsgIds[bid] || cleanMsgId == curState?.lastReadMsgId) {
            return
        }
    }
    readReportJobs.remove(bid)?.cancel()
    val seqAtStart = connSeq
    readReportJobs[bid] = scope.launch {
        if (!immediate) delay(READ_REPORT_DEBOUNCE_MS)
        readReportJobs.remove(bid)
        if (seqAtStart != connSeq || baseURL.isEmpty() || !isConnected || !serverSupportsReadSync) return@launch
        try {
            val payload = api.markBotRead(botId = bid, lastReadMsgId = cleanMsgId, unread = false)
            if (seqAtStart != connSeq) return@launch
            if (cleanMsgId != null) lastReportedReadMsgIds[bid] = cleanMsgId
            applyBotReadEvent(payload)
        } catch (ce: CancellationException) {
            throw ce
        } catch (e: HubException) {
            if (e.status == 404 || e.isUnsupportedCapability) {
                markUnsupported(CAP_CHAT_READ_SYNC)
            }
        } catch (_: Throwable) {
            // Keep silent; next scroll/resume will re-report.
        }
    }
}

internal fun PebbleStore.toggleUnreadImpl(botId: String) {
    val bid = botId.trim()
    if (bid.isEmpty()) return
    if (!serverSupportsReadSync) {
        if ((unread[bid] ?: 0) > 0) unread.remove(bid) else unread[bid] = 1
        return
    }
    val curState = botReadStates[bid]
    val currentlyUnread = (curState?.hasUnread == true) || ((unread[bid] ?: 0) > 0)
    val markManualUnread = !currentlyUnread
    val optimistic = if (markManualUnread) {
        (curState ?: BotUnreadState()).copy(manualUnread = true)
    } else {
        (curState ?: BotUnreadState()).copy(unreadCount = 0, firstUnreadMsgId = "", manualUnread = false)
    }
    botReadStates[bid] = optimistic
    val badge = optimistic.effectiveBadgeCount
    if (badge > 0) unread[bid] = badge else unread.remove(bid)
    readReportJobs.remove(bid)?.cancel()
    val seqAtStart = connSeq
    scope.launch {
        if (seqAtStart != connSeq || baseURL.isEmpty() || !isConnected) return@launch
        try {
            val payload = api.markBotRead(botId = bid, unread = markManualUnread)
            if (seqAtStart != connSeq) return@launch
            applyBotReadEvent(payload)
        } catch (ce: CancellationException) {
            throw ce
        } catch (e: HubException) {
            if (e.status == 404 || e.isUnsupportedCapability) {
                markUnsupported(CAP_CHAT_READ_SYNC)
            }
        } catch (_: Throwable) {
            // Ignore transient errors; next sync will reconcile.
        }
    }
}

internal fun PebbleStore.cancelPresenceAndReadJobs() {
    readReportJobs.values.forEach { it.cancel() }
    readReportJobs.clear()
    lastReportedReadMsgIds.clear()
    presenceHeartbeatJob?.cancel()
    presenceHeartbeatJob = null
    presenceSendJob?.cancel()
    presenceSendJob = null
    lastSentPresence = null
}

internal fun PebbleStore.syncPresenceImpl(force: Boolean = false) {
    val desired = computeDesiredPresence(
        isConnected = isConnected && baseURL.isNotEmpty(),
        inForeground = inForeground,
        activeChatBotId = activeChat,
    )
    if (!desired.focused) {
        presenceHeartbeatJob?.cancel()
        presenceHeartbeatJob = null
    }
    if (!serverSupportsReadSync || baseURL.isEmpty()) {
        lastSentPresence = null
        return
    }
    val seqAtStart = connSeq
    if (force || shouldSendPresenceUpdate(desired, lastSentPresence, isHeartbeat = false)) {
        lastSentPresence = desired
        presenceSendJob?.cancel()
        presenceSendJob = scope.launch {
            sendPresenceOnce(desired, seqAtStart)
        }
    }
    if (desired.focused) {
        if (presenceHeartbeatJob?.isActive != true) {
            presenceHeartbeatJob = scope.launch {
                while (isActive && seqAtStart == connSeq) {
                    delay(PRESENCE_HEARTBEAT_INTERVAL_MS)
                    if (seqAtStart != connSeq) break
                    val curDesired = computeDesiredPresence(
                        isConnected = isConnected && baseURL.isNotEmpty(),
                        inForeground = inForeground,
                        activeChatBotId = activeChat,
                    )
                    if (!shouldSendPresenceUpdate(curDesired, lastSentPresence, isHeartbeat = true)) {
                        break
                    }
                    sendPresenceOnce(curDesired, seqAtStart)
                }
            }
        }
    }
}

private suspend fun PebbleStore.sendPresenceOnce(snapshot: PresenceSnapshot, seqAtStart: Int) {
    if (seqAtStart != connSeq || baseURL.isEmpty() || !serverSupportsReadSync) return
    try {
        api.putPresence(
            clientId = presenceClientId,
            deviceId = presenceDeviceId,
            platform = "android",
            activeBotId = snapshot.activeBotId.ifEmpty { null },
            focused = snapshot.focused,
        )
    } catch (ce: CancellationException) {
        throw ce
    } catch (e: HubException) {
        if (e.status == 404 || e.isUnsupportedCapability) {
            markUnsupported(CAP_CHAT_READ_SYNC)
            presenceHeartbeatJob?.cancel()
            presenceHeartbeatJob = null
        }
    } catch (_: Throwable) {
        // Transient errors recover on next heartbeat or transition.
    }
}

internal suspend fun PebbleStore.loadOlderMessagesImpl(botId: String): Int {
    if (!serverSupportsMessagePagination || baseURL.isEmpty() || !isConnected || botId.isBlank()) return 0
    val curWindow = messageWindows[botId] ?: return 0
    if (!curWindow.hasMoreBefore || curWindow.loadingOlder || curWindow.loadingAround) return 0
    val curMsgs = msgs[botId].orEmpty()
    val beforeId = oldestDurableMessageId(curMsgs) ?: return 0
    val connSeqAtStart = connSeq
    val scopeAtStart = activeCacheScope
    val genAtStart = messageWindowGen[botId] ?: 0
    messageWindows[botId] = curWindow.copy(loadingOlder = true)
    return try {
        val page = api.fetchMessagesPage(botId = botId, limit = DEFAULT_MESSAGE_PAGE_SIZE, beforeId = beforeId)
        if (connSeq != connSeqAtStart || activeCacheScope != scopeAtStart || (messageWindowGen[botId] ?: 0) != genAtStart) {
            return 0
        }
        val older = page.messages.orEmpty()
        val latestCur = msgs[botId].orEmpty()
        val merged = prependOlderMessages(latestCur, older)
        val added = (merged.size - latestCur.size).coerceAtLeast(0)
        if (added > 0) {
            setBotMessagesDirect(botId, merged)
        }
        val latestWindow = messageWindows[botId] ?: curWindow
        messageWindows[botId] = latestWindow.copy(
            hasMoreBefore = page.hasMoreBefore && added > 0,
            loadingOlder = false,
        )
        added
    } catch (ce: CancellationException) {
        throw ce
    } catch (e: HubException) {
        if (e.status == 404 || e.isUnsupportedCapability) {
            markUnsupported(CAP_CHAT_MESSAGE_PAGINATION)
        }
        if (connSeq == connSeqAtStart && activeCacheScope == scopeAtStart && (messageWindowGen[botId] ?: 0) == genAtStart) {
            messageWindows[botId]?.let { messageWindows[botId] = it.copy(loadingOlder = false) }
        }
        0
    } catch (_: Throwable) {
        if (connSeq == connSeqAtStart && activeCacheScope == scopeAtStart && (messageWindowGen[botId] ?: 0) == genAtStart) {
            messageWindows[botId]?.let { messageWindows[botId] = it.copy(loadingOlder = false) }
        }
        0
    }
}

internal suspend fun PebbleStore.loadNewerMessagesImpl(botId: String): Int {
    if (!serverSupportsMessagePagination || baseURL.isEmpty() || !isConnected || botId.isBlank()) return 0
    val curWindow = messageWindows[botId] ?: return 0
    if (!curWindow.hasMoreAfter || curWindow.loadingNewer || curWindow.loadingAround) return 0
    val curMsgs = msgs[botId].orEmpty()
    val afterId = newestDurableMessageId(curMsgs) ?: return 0
    val connSeqAtStart = connSeq
    val scopeAtStart = activeCacheScope
    val genAtStart = messageWindowGen[botId] ?: 0
    messageWindows[botId] = curWindow.copy(loadingNewer = true)
    return try {
        val page = api.fetchMessagesPage(
            botId = botId,
            limit = DEFAULT_MESSAGE_PAGE_SIZE,
            afterId = afterId,
            direction = "after",
        )
        if (connSeq != connSeqAtStart || activeCacheScope != scopeAtStart || (messageWindowGen[botId] ?: 0) != genAtStart) {
            return 0
        }
        val newer = page.messages.orEmpty()
        val latestCur = msgs[botId].orEmpty()
        val merged = appendNewerMessages(latestCur, newer)
        val added = (merged.size - latestCur.size).coerceAtLeast(0)
        val stillHasMoreAfter = page.hasMoreAfter && added > 0
        if (added > 0) {
            val finalMsgs = if (!stillHasMoreAfter) reconcileAndApplyBotOutbox(botId, merged) else merged
            setBotMessagesDirect(botId, finalMsgs)
        }
        val latestWindow = messageWindows[botId] ?: curWindow
        messageWindows[botId] = latestWindow.copy(
            hasMoreAfter = stillHasMoreAfter,
            loadingNewer = false,
        )
        if (!stillHasMoreAfter) {
            detachedNewCount.remove(botId)
            syncedMessageBots.remove(botId)
            scope.launch {
                if (connSeq == connSeqAtStart) {
                    runCatching { loadMessages(botId, force = true) }
                }
            }
        }
        added
    } catch (ce: CancellationException) {
        throw ce
    } catch (e: HubException) {
        if (e.status == 404 || e.isUnsupportedCapability) {
            markUnsupported(CAP_CHAT_MESSAGE_PAGINATION)
        }
        if (connSeq == connSeqAtStart && activeCacheScope == scopeAtStart && (messageWindowGen[botId] ?: 0) == genAtStart) {
            messageWindows[botId]?.let { messageWindows[botId] = it.copy(loadingNewer = false) }
        }
        0
    } catch (_: Throwable) {
        if (connSeq == connSeqAtStart && activeCacheScope == scopeAtStart && (messageWindowGen[botId] ?: 0) == genAtStart) {
            messageWindows[botId]?.let { messageWindows[botId] = it.copy(loadingNewer = false) }
        }
        0
    }
}

internal suspend fun PebbleStore.loadMessagesAroundImpl(
    botId: String,
    messageId: String,
    before: Int = DEFAULT_AROUND_WINDOW_HALF,
    after: Int = DEFAULT_AROUND_WINDOW_HALF,
): Boolean {
    val cleanMsgId = messageId.trim()
    if (!serverSupportsMessagePagination || baseURL.isEmpty() || !isConnected || botId.isBlank() || cleanMsgId.isEmpty()) {
        return false
    }
    val nextGen = (messageWindowGen[botId] ?: 0) + 1
    messageWindowGen[botId] = nextGen
    val connSeqAtStart = connSeq
    val scopeAtStart = activeCacheScope
    val prevWindow = messageWindows[botId] ?: MessageWindowState()
    messageWindows[botId] = prevWindow.copy(loadingAround = true, loadingOlder = false, loadingNewer = false)
    return try {
        val page = api.fetchMessagesPage(
            botId = botId,
            aroundId = cleanMsgId,
            before = before,
            after = after,
        )
        if (connSeq != connSeqAtStart || activeCacheScope != scopeAtStart || (messageWindowGen[botId] ?: 0) != nextGen) {
            return false
        }
        val items = page.messages.orEmpty()
        if (page.anchorFound == false || items.isEmpty()) {
            messageWindows[botId] = prevWindow.copy(loadingAround = false)
            return false
        }
        val finalMsgs = if (!page.hasMoreAfter) reconcileAndApplyBotOutbox(botId, items) else items
        messageEtags.remove(botId)
        if (page.hasMoreAfter) {
            syncedMessageBots.remove(botId)
        } else {
            detachedNewCount.remove(botId)
        }
        hydratedMessageBots.add(botId)
        setBotMessagesDirect(botId, finalMsgs)
        messageWindows[botId] = MessageWindowState(
            hasMoreBefore = page.hasMoreBefore,
            hasMoreAfter = page.hasMoreAfter,
            loadingOlder = false,
            loadingNewer = false,
            loadingAround = false,
        )
        true
    } catch (ce: CancellationException) {
        throw ce
    } catch (e: HubException) {
        if (e.status == 404 || e.isUnsupportedCapability) {
            markUnsupported(CAP_CHAT_MESSAGE_PAGINATION)
        }
        if (connSeq == connSeqAtStart && activeCacheScope == scopeAtStart && (messageWindowGen[botId] ?: 0) == nextGen) {
            messageWindows[botId] = prevWindow.copy(loadingAround = false)
        }
        false
    } catch (_: Throwable) {
        if (connSeq == connSeqAtStart && activeCacheScope == scopeAtStart && (messageWindowGen[botId] ?: 0) == nextGen) {
            messageWindows[botId] = prevWindow.copy(loadingAround = false)
        }
        false
    }
}

internal suspend fun PebbleStore.jumpBackToLatestWindowImpl(botId: String) {
    if (botId.isBlank()) return
    messageWindowGen[botId] = (messageWindowGen[botId] ?: 0) + 1
    detachedNewCount.remove(botId)
    messageEtags.remove(botId)
    syncedMessageBots.remove(botId)
    messageWindows[botId] = MessageWindowState(hasMoreBefore = false, hasMoreAfter = false)
    loadMessagesImpl(botId, force = true, resetDetachedWindow = true)
}

internal suspend fun PebbleStore.searchGlobalMessagesImpl(
    query: String,
    botId: String? = null,
    before: String? = null,
    limit: Int = 20,
    maxChars: Int = 140,
): HistorySearchResp {
    val q = query.trim()
    if (baseURL.isEmpty() || !isConnected || q.isEmpty() || !serverSupportsGlobalSearch) {
        return HistorySearchResp(query = q, hits = emptyList())
    }
    return try {
        api.searchGlobalMessages(
            query = q,
            botId = botId,
            before = before,
            limit = limit,
            maxChars = maxChars,
        )
    } catch (ce: CancellationException) {
        throw ce
    } catch (e: HubException) {
        if (e.status == 404 || e.isUnsupportedCapability) {
            markUnsupported(CAP_CHAT_GLOBAL_SEARCH)
            return HistorySearchResp(query = q, hits = emptyList())
        }
        throw e
    }
}
