package ai.pebble.android.data

internal enum class SseObserveAction {
    DELIVER,
    DELIVER_AND_RESYNC,
    DROP_STALE,
}

internal class SseCursorTracker {
    @Volatile
    var lastEventId: String = ""
        private set
    @Volatile
    var lastEpoch: String = ""
        private set
    @Volatile
    var lastSeq: Long = 0L
        private set
    @Volatile
    var bootstrapEpoch: String = ""
        private set
    @Volatile
    var bootstrapSeq: Long = 0L
        private set

    companion object {
        fun parseCursor(raw: String): Pair<String, Long>? {
            val s = raw.trim()
            if (s.isEmpty()) return null
            val sep = s.indexOf(':')
            if (sep >= 0) {
                val epoch = s.substring(0, sep)
                val seqPart = s.substring(sep + 1)
                if (epoch.isEmpty() || seqPart.isEmpty() || ':' in epoch) return null
                val seq = seqPart.toLongOrNull() ?: return null
                if (seq < 0L) return null
                return epoch to seq
            }
            val seq = s.toLongOrNull() ?: return null
            if (seq < 0L) return null
            return "" to seq
        }

        fun resolveEventCursor(eventId: String, payloadSeq: Long?): Pair<String, Long>? {
            val trimmedId = eventId.trim()
            val rawId = when {
                trimmedId.isNotEmpty() -> trimmedId
                payloadSeq != null && payloadSeq > 0L -> payloadSeq.toString()
                else -> ""
            }
            if (rawId.isEmpty()) return null
            return parseCursor(rawId)
        }
    }

    @Synchronized
    fun isStaleBelowBootstrap(epoch: String, seq: Long): Boolean {
        if (seq <= 0L || bootstrapSeq <= 0L) return false
        if (epoch.isNotEmpty() && bootstrapEpoch.isNotEmpty() && epoch != bootstrapEpoch) return false
        return seq <= bootstrapSeq
    }

    @Synchronized
    fun observeEvent(
        event: String,
        eventId: String,
        payloadSeq: Long?,
        payloadEpoch: String? = null,
        payloadLatestSeq: Long? = null,
    ): SseObserveAction {
        val trimmedId = eventId.trim()
        if (event == "resync_required") {
            val parsed = parseCursor(trimmedId)
            if (parsed != null) {
                val (epoch, seq) = parsed
                lastEventId = trimmedId
                if (epoch.isNotEmpty()) {
                    if (bootstrapEpoch.isNotEmpty() && bootstrapEpoch != epoch) {
                        bootstrapEpoch = epoch
                        bootstrapSeq = 0L
                    }
                    lastEpoch = epoch
                }
                lastSeq = seq
            } else if (payloadLatestSeq != null && payloadLatestSeq >= 0L) {
                val cleanEpoch = payloadEpoch?.trim().orEmpty()
                if (cleanEpoch.isNotEmpty()) {
                    if (bootstrapEpoch.isNotEmpty() && bootstrapEpoch != cleanEpoch) {
                        bootstrapEpoch = cleanEpoch
                        bootstrapSeq = 0L
                    }
                    lastEpoch = cleanEpoch
                    lastEventId = "$cleanEpoch:$payloadLatestSeq"
                    lastSeq = payloadLatestSeq
                } else if (payloadLatestSeq > 0L) {
                    lastEventId = payloadLatestSeq.toString()
                    lastSeq = payloadLatestSeq
                }
            }
            return SseObserveAction.DELIVER
        }
        val rawId = when {
            trimmedId.isNotEmpty() -> trimmedId
            payloadSeq != null && payloadSeq > 0L -> payloadSeq.toString()
            else -> ""
        }
        if (rawId.isEmpty()) return SseObserveAction.DELIVER
        val parsed = parseCursor(rawId) ?: return SseObserveAction.DELIVER
        val (epoch, seq) = parsed
        if (seq <= 0L) return SseObserveAction.DELIVER
        if (isStaleBelowBootstrap(epoch, seq)) {
            return SseObserveAction.DROP_STALE
        }
        val epochChanged = epoch.isNotEmpty() && lastEpoch.isNotEmpty() && epoch != lastEpoch
        val regressed = lastSeq > 0L && seq < lastSeq
        val skipped = lastSeq > 0L && seq > lastSeq + 1
        val needsResync = epochChanged || regressed || skipped
        lastEventId = rawId
        if (epoch.isNotEmpty()) {
            if (bootstrapEpoch.isNotEmpty() && bootstrapEpoch != epoch) {
                bootstrapEpoch = epoch
                bootstrapSeq = 0L
            }
            lastEpoch = epoch
        }
        lastSeq = seq
        return if (needsResync) SseObserveAction.DELIVER_AND_RESYNC else SseObserveAction.DELIVER
    }

    @Synchronized
    fun observe(
        event: String,
        eventId: String,
        payloadSeq: Long?,
        payloadEpoch: String? = null,
        payloadLatestSeq: Long? = null,
    ): Boolean = observeEvent(
        event = event,
        eventId = eventId,
        payloadSeq = payloadSeq,
        payloadEpoch = payloadEpoch,
        payloadLatestSeq = payloadLatestSeq,
    ) == SseObserveAction.DELIVER_AND_RESYNC

    @Synchronized
    fun seedFromBootstrap(eventCursor: String?, eventSeq: Long?) {
        val trimmed = eventCursor?.trim().orEmpty()
        if (trimmed.isNotEmpty()) {
            val parsed = parseCursor(trimmed)
            if (parsed != null) {
                val (epoch, seq) = parsed
                val hasEpochZero = epoch.isNotEmpty() && seq == 0L && lastEventId.isEmpty() && lastSeq == 0L
                val hasPositive = seq > 0L && (lastSeq == 0L || (epoch.isNotEmpty() && lastEpoch != epoch) || seq > lastSeq)
                val epochSwitchedAtZero = epoch.isNotEmpty() && seq == 0L && lastEpoch.isNotEmpty() && lastEpoch != epoch
                if (hasPositive || hasEpochZero || epochSwitchedAtZero) {
                    lastEventId = trimmed
                    if (epoch.isNotEmpty()) lastEpoch = epoch
                    lastSeq = seq
                }
                if (epoch.isNotEmpty()) {
                    if (bootstrapEpoch.isNotEmpty() && bootstrapEpoch != epoch) {
                        bootstrapEpoch = epoch
                        bootstrapSeq = seq
                    } else {
                        bootstrapEpoch = epoch
                        if (seq > bootstrapSeq) bootstrapSeq = seq
                    }
                } else if (seq > bootstrapSeq) {
                    bootstrapSeq = seq
                }
                return
            }
        }
        if (eventSeq != null && eventSeq > 0L) {
            if (lastSeq == 0L || eventSeq > lastSeq) {
                lastEventId = if (lastEpoch.isEmpty()) eventSeq.toString() else "$lastEpoch:$eventSeq"
                lastSeq = eventSeq
            }
            if (eventSeq > bootstrapSeq) {
                bootstrapSeq = eventSeq
            }
        }
    }
}
