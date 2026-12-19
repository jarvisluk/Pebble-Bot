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

    fun buildPingJson(tsMs: Long): String = buildString(40) {
        append("""{"type":"ping","ts":""")
        append(tsMs)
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
}
