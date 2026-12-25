// GENERATED FROM pebble-kit/sdk/android/pebble-desktop-ui/src/main/java/ai/pebble/desktop/DesktopControlJsonCore.kt
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-android-desktop.sh to update.

package ai.pebble.android.ui.desktop

/**
 * Shared input reliability state machine for Desktop V2 control clients.
 * Ensures:
 * 1. After a transport drop, the next connected session emits `release_all`.
 * 2. Transient `input_overloaded` backs off pointer moves for 250ms without
 *    resetting active drag held buttons.
 */
class DesktopControlInputGuard {
    enum class BlockingErrorAction {
        NONE,
        OVERLOAD_BACKOFF,
        SUPPRESS_AND_RESET,
    }

    var needsReleaseAllOnReconnect: Boolean = false
        private set
    var moveSuppressedByError: Boolean = false
        private set
    var moveBackoffUntilMs: Long = 0L
        private set

    fun reset() {
        needsReleaseAllOnReconnect = false
        moveSuppressedByError = false
        moveBackoffUntilMs = 0L
    }

    fun handleTransportDropped() {
        needsReleaseAllOnReconnect = true
    }

    fun consumeReconnectReleaseAll(): Boolean {
        if (!needsReleaseAllOnReconnect) return false
        needsReleaseAllOnReconnect = false
        return true
    }

    fun notePointerDown() {
        needsReleaseAllOnReconnect = false
    }

    fun clearOnLiveOrAck() {
        moveSuppressedByError = false
        moveBackoffUntilMs = 0L
    }

    fun clearSuppressionOnAction(kind: String) {
        if (moveSuppressedByError && kind in ACTION_RESET_KINDS) {
            moveSuppressedByError = false
        }
    }

    fun shouldAllowMove(nowMs: Long): Boolean =
        !moveSuppressedByError && nowMs >= moveBackoffUntilMs

    fun handleBlockingInputError(code: String, nowMs: Long): BlockingErrorAction {
        if (code == "input_overloaded") {
            moveBackoffUntilMs = nowMs + INPUT_OVERLOAD_BACKOFF_MS
            return BlockingErrorAction.OVERLOAD_BACKOFF
        }
        if (code in BLOCKING_INPUT_ERROR_CODES) {
            moveSuppressedByError = true
            return BlockingErrorAction.SUPPRESS_AND_RESET
        }
        return BlockingErrorAction.NONE
    }

    companion object {
        const val INPUT_OVERLOAD_BACKOFF_MS: Long = 250L
        val BLOCKING_INPUT_ERROR_CODES: Set<String> = setOf(
            "input_overloaded",
            "control_held",
            "target_offline",
            "input_disabled",
            "accessibility_denied",
        )
        private val ACTION_RESET_KINDS: Set<String> = setOf(
            "down",
            "mouse_down",
            "click",
            "right_click",
            "double_click",
            "keydown",
            "key_down",
            "key",
        )
    }
}

/**
 * Pure zero-allocation JSON string escaper & Desktop V2 control message builders.
 */
object DesktopControlJsonCore {
    fun appendEscaped(sb: StringBuilder, value: String) {
        for (i in value.indices) {
            when (val ch = value[i]) {
                '"' -> sb.append("\\\"")
                '\\' -> sb.append("\\\\")
                '\b' -> sb.append("\\b")
                '\u000C' -> sb.append("\\f")
                '\n' -> sb.append("\\n")
                '\r' -> sb.append("\\r")
                '\t' -> sb.append("\\t")
                else -> {
                    if (ch.code < 0x20) {
                        sb.append("\\u")
                        val hex = ch.code.toString(16)
                        for (p in hex.length until 4) sb.append('0')
                        sb.append(hex)
                    } else {
                        sb.append(ch)
                    }
                }
            }
        }
    }

    fun buildBlurJson(): String = """{"type":"blur"}"""

    @JvmOverloads
    fun buildPingJson(
        tsMs: Long,
        seq: Long? = null,
        clientTsMs: Long = tsMs,
    ): String = buildString(80) {
        append("""{"type":"ping","ts":""")
        append(tsMs)
        if (seq != null && seq > 0L) {
            append(""","seq":""")
            append(seq)
        }
        if (clientTsMs > 0L) {
            append(""","clientTs":""")
            append(clientTsMs)
        }
        append('}')
    }

    fun buildClipboardGetJson(id: Long): String = buildString(44) {
        append("""{"type":"clipboard_get","id":""")
        append(id)
        append('}')
    }

    fun buildSwitchDisplayJson(id: Long, displayId: String): String = buildString(64 + displayId.length) {
        append("""{"type":"switch_display","id":""")
        append(id)
        append(""","displayId":"""")
        appendEscaped(this, displayId)
        append(""""}""")
    }

    fun buildResizeDisplayJson(id: Long, width: Int, height: Int, scale: Double): String = buildString(96) {
        val safeScale = if (scale.isFinite() && scale > 0.0) scale else 1.0
        append("""{"type":"resize_display","id":""")
        append(id)
        append(""","width":""")
        append(width)
        append(""","height":""")
        append(height)
        append(""","scale":""")
        append(safeScale)
        append('}')
    }

    fun buildCurtainJson(id: Long, enabled: Boolean): String = buildString(56) {
        append("""{"type":"curtain","id":""")
        append(id)
        append(""","enabled":""")
        append(enabled)
        append('}')
    }

    fun buildSessionOptionsJson(id: Long, lockOnDisconnect: Boolean): String = buildString(72) {
        append("""{"type":"session_options","id":""")
        append(id)
        append(""","lockOnDisconnect":""")
        append(lockOnDisconnect)
        append('}')
    }

    fun buildWakeUnlockJson(id: Long): String = buildString(44) {
        append("""{"type":"wake_unlock","id":""")
        append(id)
        append('}')
    }

    fun buildTypeTextJson(id: Long, text: String): String = buildString(48 + text.length) {
        append("""{"type":"type_text","id":""")
        append(id)
        append(""","text":"""")
        appendEscaped(this, text)
        append(""""}""")
    }

    fun buildReleaseAllJson(id: Long): String = buildString(44) {
        append("""{"type":"release_all","id":""")
        append(id)
        append('}')
    }

    fun buildRefreshStreamJson(id: Long): String = buildString(48) {
        append("""{"type":"refresh_stream","id":""")
        append(id)
        append('}')
    }

    fun computeRttMs(pongTs: Long, nowMs: Long = System.currentTimeMillis()): Int? {
        if (pongTs <= 0L) return null
        val diff = nowMs - pongTs
        return if (diff in 0L..60_000L) diff.toInt() else null
    }

    /**
     * Computes true RTT (ms) from a `pong` reply using same-source local clocks:
     * 1. Echoed `clientTs` (`nowMs - clientTs`) when present (immune to host↔client clock skew).
     * 2. Local `fallbackSentMs` (`nowMs - fallbackSentMs`) only when a legacy server omits `clientTs`.
     * Never subtracts host wall-clock `ts` from client time, and returns `null` until a valid
     * sample is measured so UI displays `--`/`—` instead of `0 ms`.
     */
    @JvmOverloads
    fun computePongRttMs(
        clientTsMs: Long?,
        nowMs: Long = System.currentTimeMillis(),
        fallbackSentMs: Long? = null,
        maxPlausibleMs: Long = 60_000L,
    ): Int? {
        if (clientTsMs != null && clientTsMs > 0L) {
            val diff = nowMs - clientTsMs
            return if (diff in 0L..maxPlausibleMs) diff.toInt() else null
        }
        if (fallbackSentMs != null && fallbackSentMs > 0L) {
            val diff = nowMs - fallbackSentMs
            return if (diff in 0L..maxPlausibleMs) diff.toInt() else null
        }
        return null
    }
}

/**
 * Bounded per-connection ping/pong RTT tracker for Android video & control WebSockets.
 * Supports immediate first ping on open (zero initial sleep), monotonic `seq` matching,
 * `clientTs` same-source clock delta, and FIFO fallback for legacy servers without `clientTs`.
 */
class DesktopPingRttTracker {
    data class OutgoingPing(
        val seq: Long,
        val clientTsMs: Long,
        val payload: String,
    )

    private var seqCounter: Long = 0L
    private val pending = LinkedHashMap<Long, Long>()

    var rttMs: Int? = null
        private set

    fun reset() {
        seqCounter = 0L
        pending.clear()
        rttMs = null
    }

    @JvmOverloads
    fun nextPing(
        nowMonoMs: Long = System.nanoTime() / 1_000_000L,
        wallMs: Long = System.currentTimeMillis(),
    ): OutgoingPing {
        prune(nowMonoMs)
        seqCounter += 1L
        val seq = seqCounter
        pending[seq] = nowMonoMs
        while (pending.size > MAX_ENTRIES) {
            val oldestKey = pending.entries.firstOrNull()?.key ?: break
            pending.remove(oldestKey)
        }
        val payload = DesktopControlJsonCore.buildPingJson(
            tsMs = wallMs,
            seq = seq,
            clientTsMs = wallMs,
        )
        return OutgoingPing(seq = seq, clientTsMs = wallMs, payload = payload)
    }

    @JvmOverloads
    fun handlePong(
        raw: String,
        nowMonoMs: Long = System.nanoTime() / 1_000_000L,
        wallMs: Long = System.currentTimeMillis(),
    ): Int? {
        val pong = DesktopV2WireCore.parsePongFast(raw) ?: return null
        prune(nowMonoMs)

        val measured: Int? = when {
            pong.seq != null && pending.containsKey(pong.seq) -> {
                val sentMono = pending.remove(pong.seq)!!
                val diff = nowMonoMs - sentMono
                if (diff in 0L..MAX_PLAUSIBLE_RTT_MS) diff.toInt() else null
            }
            pong.clientTs != null -> {
                DesktopControlJsonCore.computePongRttMs(
                    clientTsMs = pong.clientTs,
                    nowMs = wallMs,
                    maxPlausibleMs = MAX_PLAUSIBLE_RTT_MS,
                )
            }
            pending.isNotEmpty() -> {
                val oldest = pending.entries.first()
                pending.remove(oldest.key)
                val diff = nowMonoMs - oldest.value
                if (diff in 0L..MAX_PLAUSIBLE_RTT_MS) diff.toInt() else null
            }
            else -> null
        }

        if (measured != null) {
            rttMs = measured
        }
        return measured
    }

    private fun prune(nowMonoMs: Long) {
        if (pending.isEmpty()) return
        val cutoff = nowMonoMs - MAX_AGE_MS
        val it = pending.entries.iterator()
        while (it.hasNext()) {
            val entry = it.next()
            if (entry.value < cutoff) {
                it.remove()
            } else {
                break
            }
        }
    }

    companion object {
        private const val MAX_ENTRIES = 64
        private const val MAX_AGE_MS = 30_000L
        private const val MAX_PLAUSIBLE_RTT_MS = 60_000L
    }
}
