// GENERATED FROM pebble-kit/sdk/android/pebble-desktop-ui/src/main/java/ai/pebble/desktop/DesktopAdaptiveMoveCoalescer.kt
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-android-desktop.sh to update.

package ai.pebble.android.ui.desktop

/**
 * Shared Android adaptive desktop pointer move coalescer used by both `bot-hub` and
 * `pebble-remote-desktop`.
 *
 * Behavior:
 * - Adaptive cadence: 8ms (125Hz) during drag (`buttons != 0`), 16ms (60Hz) during hover (`buttons == 0`).
 * - Immediate leading-edge emit when `nowMs - lastSentAtMs >= intervalMs` (zero initial lag).
 * - Immediate bypass on button-mask transitions and stylus/pen events.
 * - Trailing scheduled flush via [scheduleDelayed] so the final cursor coordinate is never lost.
 * - Immediate [flush] / [onButtonTransition] before touch/button down/up so clicks always land
 *   on the exact latest coordinate.
 * - Sums `dx`/`dy` for coalesced relative trackpad deltas.
 */
data class DesktopPointerMoveSample(
    val nx: Double = 0.0,
    val ny: Double = 0.0,
    val buttons: Int = 0,
    val relative: Boolean = false,
    val dx: Double = 0.0,
    val dy: Double = 0.0,
    val isStylus: Boolean = false,
)

class DesktopAdaptiveMoveCoalescer(
    private val dragIntervalMs: Long = DEFAULT_DRAG_INTERVAL_MS,
    private val hoverIntervalMs: Long = DEFAULT_HOVER_INTERVAL_MS,
    private val nowMs: () -> Long = { System.nanoTime() / 1_000_000L },
    private val scheduleDelayed: ((delayMs: Long, action: () -> Unit) -> () -> Unit)? = null,
    private val onEmit: (DesktopPointerMoveSample) -> Unit,
) {
    private val lock = Any()
    private var lastSentAtMs: Long = Long.MIN_VALUE / 4
    private var hasLastSentButtons: Boolean = false
    private var lastSentButtons: Int = 0
    private var pending: DesktopPointerMoveSample? = null
    private var cancelScheduledFlush: (() -> Unit)? = null

    fun intervalMsFor(buttons: Int): Long =
        if (buttons != 0) dragIntervalMs.coerceAtLeast(1L) else hoverIntervalMs.coerceAtLeast(1L)

    /**
     * Submits a pointer move sample.
     *
     * @return `true` if emitted immediately on the leading edge (or button transition / stylus bypass),
     *         `false` if coalesced into pending state for trailing flush.
     */
    fun enqueue(sample: DesktopPointerMoveSample): Boolean {
        var toEmit: DesktopPointerMoveSample? = null
        var cancelPrev: (() -> Unit)? = null
        var scheduleDelay: Long? = null

        synchronized(lock) {
            val now = nowMs()
            val curButtons = sample.buttons
            val buttonTransitioned =
                (hasLastSentButtons && curButtons != lastSentButtons) ||
                    (pending != null && curButtons != pending!!.buttons)
            val minInterval = intervalMsFor(curButtons)

            if (sample.isStylus || buttonTransitioned || (now - lastSentAtMs >= minInterval && pending == null)) {
                cancelPrev = cancelScheduledFlush
                cancelScheduledFlush = null
                pending = null
                lastSentAtMs = now
                lastSentButtons = curButtons
                hasLastSentButtons = true
                toEmit = sample
            } else {
                val prev = pending
                pending = if (sample.relative && prev != null && prev.relative) {
                    sample.copy(dx = prev.dx + sample.dx, dy = prev.dy + sample.dy)
                } else {
                    sample
                }
                if (cancelScheduledFlush == null && scheduleDelayed != null) {
                    val elapsed = (now - lastSentAtMs).coerceAtLeast(0L)
                    scheduleDelay = (minInterval - elapsed).coerceAtLeast(0L)
                }
            }
        }

        cancelPrev?.invoke()

        if (toEmit != null) {
            onEmit(toEmit!!)
            return true
        }

        val delay = scheduleDelay
        if (delay != null && scheduleDelayed != null) {
            var cancelHandle: (() -> Unit)? = null
            cancelHandle = scheduleDelayed.invoke(delay) {
                flushFromTimer(cancelHandle)
            }
            synchronized(lock) {
                if (pending != null && cancelScheduledFlush == null) {
                    cancelScheduledFlush = cancelHandle
                } else {
                    cancelHandle.invoke()
                }
            }
        }
        return false
    }

    private fun flushFromTimer(expectedHandle: (() -> Unit)?) {
        val toEmit: DesktopPointerMoveSample?
        synchronized(lock) {
            if (cancelScheduledFlush === expectedHandle) {
                cancelScheduledFlush = null
            }
            toEmit = pending
            if (toEmit != null) {
                pending = null
                lastSentAtMs = nowMs()
                lastSentButtons = toEmit.buttons
                hasLastSentButtons = true
            }
        }
        if (toEmit != null) {
            onEmit(toEmit)
        }
    }

    /**
     * Immediately flushes any pending coalesced pointer coordinate (e.g. right before sending
     * touch/button down or up).
     *
     * @return `true` if a pending coordinate was emitted.
     */
    fun flush(): Boolean {
        val toEmit: DesktopPointerMoveSample?
        val cancelPrev: (() -> Unit)?
        synchronized(lock) {
            cancelPrev = cancelScheduledFlush
            cancelScheduledFlush = null
            toEmit = pending
            if (toEmit != null) {
                pending = null
                lastSentAtMs = nowMs()
                lastSentButtons = toEmit.buttons
                hasLastSentButtons = true
            }
        }
        cancelPrev?.invoke()
        if (toEmit != null) {
            onEmit(toEmit)
            return true
        }
        return false
    }

    /**
     * Flushes any pending coordinate and updates the tracked button bitmask for a touch/button
     * down or up transition.
     */
    fun onButtonTransition(nextButtons: Int): Boolean {
        val flushed = flush()
        synchronized(lock) {
            lastSentButtons = nextButtons
            hasLastSentButtons = true
        }
        return flushed
    }

    fun hasPending(): Boolean = synchronized(lock) { pending != null }

    fun reset() {
        val cancelPrev: (() -> Unit)?
        synchronized(lock) {
            cancelPrev = cancelScheduledFlush
            cancelScheduledFlush = null
            pending = null
            lastSentAtMs = Long.MIN_VALUE / 4
            hasLastSentButtons = false
            lastSentButtons = 0
        }
        cancelPrev?.invoke()
    }

    companion object {
        const val DEFAULT_DRAG_INTERVAL_MS: Long = 8L
        const val DEFAULT_HOVER_INTERVAL_MS: Long = 16L
    }
}
