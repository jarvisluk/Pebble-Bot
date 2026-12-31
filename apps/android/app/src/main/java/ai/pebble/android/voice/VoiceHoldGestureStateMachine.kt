package ai.pebble.android.voice

import java.io.ByteArrayOutputStream
import kotlin.math.hypot
import kotlin.math.sqrt

enum class VoiceRecordingMode {
    /** Finger held down: release commits, slide up cancels; HUD hides ambiguous ×/✓ buttons. */
    HOLD_TO_TALK,

    /** Hands-free locked recording (entered via quick tap): HUD shows explicit × and ✓ buttons. */
    LOCKED_TAP,
}

/**
 * Pure, non-destructive helper for async background AI polish backfill.
 * Replaces the exact inserted raw transcript span ONLY if the user has not
 * manually edited, cleared, or sent the draft while polish was in flight.
 */
data class VoiceDraftPolishAnchor(
    val insertionStartOffset: Int,
    val rawText: String,
) {
    companion object {
        fun applyReplacement(
            draft: String,
            anchor: VoiceDraftPolishAnchor,
            polishedText: String,
        ): String? {
            val cleaned = polishedText.trim()
            if (cleaned.isEmpty() || cleaned == anchor.rawText) return null
            val start = anchor.insertionStartOffset
            val end = start + anchor.rawText.length
            if (start < 0 || end > draft.length) return null
            if (draft.substring(start, end) != anchor.rawText) return null
            return draft.substring(0, start) + cleaned + draft.substring(end)
        }
    }
}

/**
 * Deterministic zero-delay press-hold-drag-release state machine for the Android mic button.
 * Mirrors Apple's `VoiceHoldGestureStateMachine`: starts capture IMMEDIATELY on touch-down
 * (0ms delay), promotes quick taps to `LOCKED_TAP` hands-free mode, and promotes holds
 * (>=200ms) or slide-up drags to `HOLD_TO_TALK` mode.
 */
class VoiceHoldGestureStateMachine(
    val cancelThresholdPx: Float,
    val tapSlopPx: Float,
) {
    sealed interface Phase {
        data object Idle : Phase
        data class Pressing(val pressId: Long, val startedCapture: Boolean) : Phase
        data class Holding(val pressId: Long, val isCancelPending: Boolean) : Phase
    }

    sealed interface Action {
        data object None : Action
        data class PressStarted(val pressId: Long) : Action
        data class PromotedToHold(val isCancelPending: Boolean) : Action
        data class CancelPendingChanged(val isCancelPending: Boolean) : Action
        data object TapLocked : Action
        data object TapStop : Action
        data class HoldEnded(val shouldCancel: Boolean) : Action
        data object Cancelled : Action
    }

    var phase: Phase = Phase.Idle
        private set

    private var nextPressId: Long = 0L
    private var totalDx: Float = 0f
    private var totalDy: Float = 0f
    private var maxDistance: Float = 0f

    val isPressingOrHolding: Boolean
        get() = phase !is Phase.Idle

    val isHolding: Boolean
        get() = phase is Phase.Holding

    fun onPressDown(canStartHold: Boolean): Action {
        if (phase !is Phase.Idle) return Action.None
        nextPressId += 1L
        val pid = nextPressId
        totalDx = 0f
        totalDy = 0f
        maxDistance = 0f
        phase = Phase.Pressing(pressId = pid, startedCapture = canStartHold)
        return if (canStartHold) Action.PressStarted(pid) else Action.None
    }

    fun onDragDelta(dx: Float, dy: Float): Action {
        totalDx += dx
        totalDy += dy
        val dist = hypot(totalDx.toDouble(), totalDy.toDouble()).toFloat()
        if (dist > maxDistance) maxDistance = dist

        return when (val cur = phase) {
            Phase.Idle -> Action.None
            is Phase.Pressing -> {
                if (cur.startedCapture && totalDy < -cancelThresholdPx) {
                    phase = Phase.Holding(pressId = cur.pressId, isCancelPending = true)
                    Action.CancelPendingChanged(true)
                } else {
                    Action.None
                }
            }
            is Phase.Holding -> {
                val nextCancel = totalDy < -cancelThresholdPx
                if (nextCancel != cur.isCancelPending) {
                    phase = cur.copy(isCancelPending = nextCancel)
                    Action.CancelPendingChanged(nextCancel)
                } else {
                    Action.None
                }
            }
        }
    }

    fun onHoldTimerFired(pressId: Long, canPromoteToHold: Boolean): Action {
        val cur = phase as? Phase.Pressing ?: return Action.None
        if (cur.pressId != pressId || !cur.startedCapture) return Action.None
        if (!canPromoteToHold) {
            phase = cur.copy(startedCapture = false)
            return Action.None
        }
        val isCancel = totalDy < -cancelThresholdPx
        phase = Phase.Holding(pressId = cur.pressId, isCancelPending = isCancel)
        return Action.PromotedToHold(isCancelPending = isCancel)
    }

    fun onRelease(): Action {
        val cur = phase
        val moved = maxDistance
        val finalDy = totalDy
        resetInternal()

        return when (cur) {
            Phase.Idle -> Action.None
            is Phase.Pressing -> {
                if (cur.startedCapture) {
                    when {
                        finalDy < -cancelThresholdPx -> Action.HoldEnded(shouldCancel = true)
                        moved <= tapSlopPx -> Action.TapLocked
                        else -> Action.HoldEnded(shouldCancel = false)
                    }
                } else {
                    if (moved <= tapSlopPx) Action.TapStop else Action.Cancelled
                }
            }
            is Phase.Holding -> Action.HoldEnded(shouldCancel = finalDy < -cancelThresholdPx)
        }
    }

    fun onInterrupted(): Action {
        val cur = phase
        resetInternal()
        return when (cur) {
            Phase.Idle -> Action.None
            is Phase.Pressing -> if (cur.startedCapture) Action.HoldEnded(shouldCancel = true) else Action.Cancelled
            is Phase.Holding -> Action.HoldEnded(shouldCancel = true)
        }
    }

    private fun resetInternal() {
        phase = Phase.Idle
        totalDx = 0f
        totalDy = 0f
        maxDistance = 0f
    }

    companion object {
        const val DEFAULT_HOLD_DURATION_MS = 200L
    }
}

/**
 * Silence-boundary VAD chunker for 16 kHz mono 16-bit little-endian PCM audio.
 * Emits completed speech segments on natural pauses during longer dictations so
 * Custom ASR API can stream partial transcripts before the user finishes speaking.
 */
class VoicePcmVadChunker(
    private val minSpeechSamples: Int = DEFAULT_MIN_SPEECH_SAMPLES,
    private val silenceFlushSamples: Int = DEFAULT_SILENCE_FLUSH_SAMPLES,
    private val minFinalBytes: Int = DEFAULT_MIN_FINAL_BYTES,
    private val speechRmsThreshold: Double = DEFAULT_SPEECH_RMS_THRESHOLD,
) {
    private val buffer = ByteArrayOutputStream()
    private var speechSamplesInBuffer = 0
    private var trailingSilenceSamples = 0

    @Synchronized
    fun append(samples: ShortArray, count: Int, pcmBytes: ByteArray): ByteArray? {
        if (count <= 0) return null
        var sumSq = 0.0
        for (i in 0 until count) {
            val s = samples[i].toDouble() / 32_768.0
            sumSq += s * s
        }
        val rms = sqrt(sumSq / count)
        val isSpeech = rms >= speechRmsThreshold

        buffer.write(pcmBytes, 0, count * 2)
        if (isSpeech) {
            speechSamplesInBuffer += count
            trailingSilenceSamples = 0
        } else if (speechSamplesInBuffer > 0) {
            trailingSilenceSamples += count
        }

        if (speechSamplesInBuffer >= minSpeechSamples && trailingSilenceSamples >= silenceFlushSamples) {
            val emitted = buffer.toByteArray()
            buffer.reset()
            speechSamplesInBuffer = 0
            trailingSilenceSamples = 0
            return emitted
        }
        return null
    }

    @Synchronized
    fun flushRemaining(requireSpeech: Boolean): ByteArray? {
        val bytes = buffer.toByteArray()
        val hadSpeech = speechSamplesInBuffer > 0
        buffer.reset()
        speechSamplesInBuffer = 0
        trailingSilenceSamples = 0
        if (bytes.size < minFinalBytes) return null
        if (requireSpeech && !hadSpeech) return null
        return bytes
    }

    @Synchronized
    fun reset() {
        buffer.reset()
        speechSamplesInBuffer = 0
        trailingSilenceSamples = 0
    }

    companion object {
        const val DEFAULT_MIN_SPEECH_SAMPLES = 32_000   // 2.0 s at 16 kHz
        const val DEFAULT_SILENCE_FLUSH_SAMPLES = 8_800 // 0.55 s at 16 kHz
        const val DEFAULT_MIN_FINAL_BYTES = 3_200       // 0.10 s of PCM16
        const val DEFAULT_SPEECH_RMS_THRESHOLD = 0.015

        fun joinTranscriptSegments(segments: List<String>): String {
            var out = ""
            for (raw in segments) {
                val trimmed = raw.trim()
                if (trimmed.isEmpty()) continue
                out = if (out.isEmpty()) {
                    trimmed
                } else if (needsSpaceBetween(out, trimmed)) {
                    "$out $trimmed"
                } else {
                    "$out$trimmed"
                }
            }
            return out
        }

        private fun needsSpaceBetween(lhs: String, rhs: String): Boolean {
            val last = lhs.lastOrNull() ?: return false
            val first = rhs.firstOrNull() ?: return false
            return last.code < 128 && first.code < 128 && !last.isWhitespace()
        }
    }
}
