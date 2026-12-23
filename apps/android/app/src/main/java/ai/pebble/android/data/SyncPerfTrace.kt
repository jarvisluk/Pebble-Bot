package ai.pebble.android.data

import android.os.Trace

/**
 * Lightweight Android Trace wrappers for mobile message sync benchmarks:
 * S1 cold-start TTFT, S2 5s background resume delta sync, ChatHistoryCache
 * deserialization, OkHttp SSE reconnect, and Compose list recomposition.
 */
internal object SyncPerfTrace {
    const val S1_COLD_START_TTFT = "Pebble.S1.ColdStartTTFT"
    const val S2_RESUME_DELTA_SYNC = "Pebble.S2.ResumeDeltaSync"
    const val CACHE_DESERIALIZE = "Pebble.Cache.Deserialize"
    const val SSE_RECONNECT = "Pebble.SSE.Reconnect"
    const val COMPOSE_CHAT_LIST = "Pebble.Compose.ChatList"

    inline fun <T> section(label: String, block: () -> T): T {
        runCatching { Trace.beginSection(label) }
        return try {
            block()
        } finally {
            runCatching { Trace.endSection() }
        }
    }
}
