package ai.pebble.android.data

import java.util.Locale

data class StreamTelemetryEvent(
    val schema: String = StreamTelemetryProbe.SCHEMA_VERSION,
    val platform: String = StreamTelemetryProbe.PLATFORM,
    val scenario: String,
    val runId: String,
    val tsMonoMs: Double,
    val kind: String,
    val frameDeltaMs: Double = 0.0,
    val liveChars: Int = 0,
    val liveCharGain: Int = 0,
    val liveBubbleHeightPx: Int = 0,
    val anchorId: String = "",
    val anchorTopPx: Int = 0,
    val anchorDriftPx: Int = 0,
    val duplicate: Boolean = false,
    val blankAfterLive: Boolean = false,
    val longTaskMs: Double = 0.0,
    val meta: Map<String, String> = emptyMap(),
) {
    fun toJsonLine(): String = buildString(192) {
        append("{\"schema\":\"").append(escapeJson(schema))
        append("\",\"platform\":\"").append(escapeJson(platform))
        append("\",\"scenario\":\"").append(escapeJson(scenario))
        append("\",\"runId\":\"").append(escapeJson(runId))
        append("\",\"tsMonoMs\":").append(formatNumber(tsMonoMs))
        append(",\"kind\":\"").append(escapeJson(kind))
        append("\",\"frameDeltaMs\":").append(formatNumber(frameDeltaMs))
        append(",\"liveChars\":").append(liveChars)
        append(",\"liveCharGain\":").append(liveCharGain)
        append(",\"liveBubbleHeightPx\":").append(liveBubbleHeightPx)
        append(",\"anchorId\":\"").append(escapeJson(anchorId))
        append("\",\"anchorTopPx\":").append(anchorTopPx)
        append(",\"anchorDriftPx\":").append(anchorDriftPx)
        append(",\"duplicate\":").append(duplicate)
        append(",\"blankAfterLive\":").append(blankAfterLive)
        append(",\"longTaskMs\":").append(formatNumber(longTaskMs))
        append(",\"meta\":{")
        var first = true
        for ((k, v) in meta) {
            if (!first) append(',')
            first = false
            append('"').append(escapeJson(k)).append("\":\"").append(escapeJson(v)).append('"')
        }
        append("}}")
    }

    private companion object {
        fun formatNumber(value: Double): String {
            if (!value.isFinite()) return "0"
            return if (value == value.toLong().toDouble()) {
                value.toLong().toString()
            } else {
                String.format(Locale.ROOT, "%.3f", value).trimEnd('0').trimEnd('.')
            }
        }

        fun escapeJson(raw: String): String {
            val sb = StringBuilder(raw.length)
            for (ch in raw) {
                when (ch) {
                    '\\' -> sb.append("\\\\")
                    '"' -> sb.append("\\\"")
                    '\n' -> sb.append("\\n")
                    '\r' -> sb.append("\\r")
                    '\t' -> sb.append("\\t")
                    '\b' -> sb.append("\\b")
                    '\u000C' -> sb.append("\\f")
                    else -> if (ch.code < 0x20) {
                        sb.append(String.format(Locale.ROOT, "\\u%04x", ch.code))
                    } else {
                        sb.append(ch)
                    }
                }
            }
            return sb.toString()
        }
    }
}

/**
 * Zero-overhead-when-disabled in-memory ring buffer telemetry probe for Android StreamLab.
 * Disabled by default (`enabled = false`); callers must explicitly enable it in debug/test runs.
 */
object StreamTelemetryProbe {
    const val SCHEMA_VERSION = "pebble.streamlab.v1"
    const val PLATFORM = "android"
    const val DEFAULT_MAX_BUFFER_SIZE = 4096

    @Volatile
    var enabled: Boolean = false

    val isEnabled: Boolean
        get() = enabled

    @Volatile
    var scenario: String = "default"

    @Volatile
    var runId: String = "run-0"

    @Volatile
    var maxBufferSize: Int = DEFAULT_MAX_BUFFER_SIZE

    private val lock = Any()
    private val buffer = ArrayDeque<StreamTelemetryEvent>()
    private var originNanos: Long = 0L

    fun configure(
        enabled: Boolean,
        scenario: String = this.scenario,
        runId: String = this.runId,
        maxBufferSize: Int = this.maxBufferSize,
        clearBuffer: Boolean = false,
    ) {
        synchronized(lock) {
            this.scenario = scenario
            this.runId = runId
            this.maxBufferSize = maxBufferSize.coerceAtLeast(1)
            if (clearBuffer) {
                buffer.clear()
                originNanos = 0L
            }
            while (buffer.size > this.maxBufferSize) {
                buffer.removeFirst()
            }
            if (enabled && originNanos == 0L) {
                originNanos = System.nanoTime()
            }
            this.enabled = enabled
        }
    }

    fun record(event: StreamTelemetryEvent) {
        if (!enabled) return
        synchronized(lock) {
            if (!enabled) return
            val cap = maxBufferSize.coerceAtLeast(1)
            while (buffer.size >= cap) {
                buffer.removeFirst()
            }
            buffer.addLast(event)
        }
    }

    fun recordFrame(
        frameDeltaMs: Double,
        liveChars: Int = 0,
        liveCharGain: Int = 0,
        liveBubbleHeightPx: Int = 0,
        longTaskMs: Double = 0.0,
        meta: Map<String, String> = emptyMap(),
    ) {
        if (!enabled) return
        record(
            StreamTelemetryEvent(
                scenario = scenario,
                runId = runId,
                tsMonoMs = currentMonoMs(),
                kind = "frame",
                frameDeltaMs = frameDeltaMs,
                liveChars = liveChars,
                liveCharGain = liveCharGain,
                liveBubbleHeightPx = liveBubbleHeightPx,
                longTaskMs = longTaskMs,
                meta = meta,
            ),
        )
    }

    fun recordHandoff(
        liveChars: Int = 0,
        liveBubbleHeightPx: Int = 0,
        duplicate: Boolean = false,
        blankAfterLive: Boolean = false,
        meta: Map<String, String> = emptyMap(),
    ) {
        if (!enabled) return
        record(
            StreamTelemetryEvent(
                scenario = scenario,
                runId = runId,
                tsMonoMs = currentMonoMs(),
                kind = "handoff",
                liveChars = liveChars,
                liveBubbleHeightPx = liveBubbleHeightPx,
                duplicate = duplicate,
                blankAfterLive = blankAfterLive,
                meta = meta,
            ),
        )
    }

    fun recordAnchor(
        anchorId: String,
        anchorTopPx: Int,
        anchorDriftPx: Int,
        meta: Map<String, String> = emptyMap(),
    ) {
        if (!enabled) return
        record(
            StreamTelemetryEvent(
                scenario = scenario,
                runId = runId,
                tsMonoMs = currentMonoMs(),
                kind = "anchor",
                anchorId = anchorId,
                anchorTopPx = anchorTopPx,
                anchorDriftPx = anchorDriftPx,
                meta = meta,
            ),
        )
    }

    fun recordError(
        message: String,
        meta: Map<String, String> = emptyMap(),
    ) {
        if (!enabled) return
        val merged = if (meta.containsKey("message")) meta else meta + ("message" to message)
        record(
            StreamTelemetryEvent(
                scenario = scenario,
                runId = runId,
                tsMonoMs = currentMonoMs(),
                kind = "error",
                meta = merged,
            ),
        )
    }

    fun snapshot(): List<StreamTelemetryEvent> = synchronized(lock) {
        buffer.toList()
    }

    fun exportJsonl(): String = synchronized(lock) {
        if (buffer.isEmpty()) return ""
        buildString(buffer.size * 192) {
            buffer.forEachIndexed { idx, event ->
                if (idx > 0) append('\n')
                append(event.toJsonLine())
            }
            append('\n')
        }
    }

    fun clear() {
        synchronized(lock) {
            buffer.clear()
            originNanos = if (enabled) System.nanoTime() else 0L
        }
    }

    fun reset() {
        synchronized(lock) {
            enabled = false
            scenario = "default"
            runId = "run-0"
            maxBufferSize = DEFAULT_MAX_BUFFER_SIZE
            buffer.clear()
            originNanos = 0L
        }
    }

    private fun currentMonoMs(): Double {
        val now = System.nanoTime()
        val origin = synchronized(lock) {
            if (originNanos == 0L) {
                originNanos = now
            }
            originNanos
        }
        return ((now - origin).coerceAtLeast(0L)) / 1_000_000.0
    }
}
