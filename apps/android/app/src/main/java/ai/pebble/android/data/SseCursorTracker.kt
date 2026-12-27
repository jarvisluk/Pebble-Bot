package ai.pebble.android.data
internal class SseCursorTracker {
    var lastEventId: String = ""
        private set
    var lastEpoch: String = ""
        private set
    var lastSeq: Long = 0L
        private set
    companion object {
        fun parseCursor(raw: String): Pair<String, Long>? { val s = raw.trim(); if (s.isEmpty()) return null; val sep = s.indexOf(':'); if (sep >= 0) { val epoch = s.substring(0, sep); val seqPart = s.substring(sep + 1); if (epoch.isEmpty() || seqPart.isEmpty() || ':' in epoch) return null; val seq = seqPart.toLongOrNull() ?: return null; if (seq < 0L) return null; return epoch to seq }; val seq = s.toLongOrNull() ?: return null; if (seq < 0L) return null; return "" to seq }
    }
    fun observe(event: String, eventId: String, payloadSeq: Long?, payloadEpoch: String? = null, payloadLatestSeq: Long? = null): Boolean {
        val trimmedId = eventId.trim(); if (event == "resync_required") { val parsed = parseCursor(trimmedId); if (parsed != null) { lastEventId = trimmedId; if (parsed.first.isNotEmpty()) { lastEpoch = parsed.first }; lastSeq = parsed.second } else if (payloadLatestSeq != null && payloadLatestSeq >= 0L) { val cleanEpoch = payloadEpoch?.trim().orEmpty(); if (cleanEpoch.isNotEmpty()) { lastEpoch = cleanEpoch; lastEventId = "$cleanEpoch:$payloadLatestSeq"; lastSeq = payloadLatestSeq } else if (payloadLatestSeq > 0L) { lastEventId = payloadLatestSeq.toString(); lastSeq = payloadLatestSeq } }; return false }
        val rawId = when {
            trimmedId.isNotEmpty() -> trimmedId
            payloadSeq != null && payloadSeq > 0L -> payloadSeq.toString()
            else -> ""
        }
        if (rawId.isEmpty()) return false; val parsed = parseCursor(rawId) ?: return false; val (epoch, seq) = parsed; if (seq <= 0L) return false; val epochChanged = epoch.isNotEmpty() && lastEpoch.isNotEmpty() && epoch != lastEpoch; val regressed = lastSeq > 0L && seq < lastSeq; val skipped = lastSeq > 0L && seq > lastSeq + 1; val needsResync = epochChanged || regressed || skipped; lastEventId = rawId; if (epoch.isNotEmpty()) { lastEpoch = epoch }; lastSeq = seq; return needsResync
    }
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
                return
            }
        }
        if (eventSeq != null && eventSeq > 0L && (lastSeq == 0L || eventSeq > lastSeq)) {
            lastEventId = if (lastEpoch.isEmpty()) eventSeq.toString() else "$lastEpoch:$eventSeq"
            lastSeq = eventSeq
        }
    }
}
