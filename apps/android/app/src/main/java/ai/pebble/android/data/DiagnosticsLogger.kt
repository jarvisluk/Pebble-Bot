package ai.pebble.android.data

import android.os.Build
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.serialization.Serializable
import java.lang.ref.WeakReference
import java.util.UUID

@Serializable
data class DiagLogEntry(
    val seq: Long = 0L,
    val ts: Long = 0L,
    val level: String = "info",
    val source: String = "android",
    val sourceId: String? = null,
    val sourceName: String? = null,
    val category: String = "general",
    val message: String = "",
    val fields: Map<String, String>? = null,
)

@Serializable
data class DiagLogSourceSummary(
    val source: String = "",
    val sourceId: String? = null,
    val sourceName: String? = null,
    val count: Int = 0,
    val lastTs: Long = 0L,
    val errorCount: Int? = null,
)

@Serializable
data class DiagLogsResponse(
    val entries: List<DiagLogEntry> = emptyList(),
    val latestSeq: Long = 0L,
    val sources: List<DiagLogSourceSummary> = emptyList(),
    val total: Int? = null,
    val enabled: Boolean? = null,
)

@Serializable
data class DiagLogsUploadResponse(
    val accepted: Int? = null,
    val latestSeq: Long? = null,
)

object ClientDiagnosticsLogger {
    private const val MAX_RING = 500
    private const val MAX_PENDING = 200

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val lock = Any()
    private val ring = ArrayDeque<DiagLogEntry>()
    private val pending = ArrayDeque<DiagLogEntry>()
    private var localSeq = 0L
    private var storeRef: WeakReference<PebbleStore>? = null
    private var flushJob: Job? = null
    private var flushing = false

    val source: String = "android"
    val sourceId: String = "android-${UUID.randomUUID().toString().take(8)}"
    val sourceName: String = listOf(Build.MANUFACTURER, Build.MODEL)
        .filter { it.isNotBlank() }
        .joinToString(" ")
        .ifBlank { "Android" }

    fun attach(store: PebbleStore) {
        synchronized(lock) {
            storeRef = WeakReference(store)
        }
        scheduleFlush(800L)
    }

    fun log(level: String, category: String, message: String, fields: Map<String, String> = emptyMap()) {
        val cleanMsg = message.trim()
        if (cleanMsg.isEmpty()) return
        val lvl = level.lowercase()
        val entry = synchronized(lock) {
            localSeq += 1L
            val e = DiagLogEntry(
                seq = localSeq,
                ts = System.currentTimeMillis(),
                level = lvl,
                source = source,
                sourceId = sourceId,
                sourceName = sourceName,
                category = category.lowercase(),
                message = cleanMsg.take(600),
                fields = fields.ifEmpty { null },
            )
            ring.addLast(e)
            while (ring.size > MAX_RING) ring.removeFirst()
            pending.addLast(e)
            while (pending.size > MAX_PENDING) pending.removeFirst()
            e
        }
        val urgent = entry.level == "error" || entry.level == "warn"
        scheduleFlush(if (urgent) 1000L else 4000L)
    }

    suspend fun flushNow(includeRecentIfEmpty: Boolean = false): Int {
        val store = synchronized(lock) { storeRef?.get() } ?: return 0
        if (!store.isConnected || !store.supports("debug.logs")) return 0

        val (batch, fromPending) = synchronized(lock) {
            if (flushing) return 0
            flushJob?.cancel()
            flushJob = null
            val list = if (pending.isNotEmpty()) {
                val out = pending.toList()
                pending.clear()
                out to true
            } else if (includeRecentIfEmpty) {
                ring.toList().takeLast(60) to false
            } else {
                emptyList<DiagLogEntry>() to false
            }
            if (list.first.isEmpty()) return 0
            flushing = true
            list.first.takeLast(80) to list.second
        }

        return try {
            store.uploadDebugLogs(
                source = source,
                sourceId = sourceId,
                sourceName = sourceName,
                entries = batch,
            )
        } catch (_: Throwable) {
            if (fromPending) {
                synchronized(lock) {
                    val merged = (batch + pending.toList()).takeLast(MAX_PENDING)
                    pending.clear()
                    merged.forEach { pending.addLast(it) }
                }
            }
            0
        } finally {
            synchronized(lock) {
                flushing = false
            }
        }
    }

    private fun scheduleFlush(delayMs: Long) {
        val store = synchronized(lock) { storeRef?.get() } ?: return
        if (!store.isConnected || !store.supports("debug.logs")) return
        synchronized(lock) {
            if (flushJob?.isActive == true && delayMs > 1500L) return
            flushJob?.cancel()
            flushJob = scope.launch {
                delay(delayMs)
                flushNow(includeRecentIfEmpty = false)
            }
        }
    }
}

suspend fun PebbleStore.fetchDebugLogs(
    source: String = "",
    level: String = "",
    query: String = "",
    limit: Int = 250,
): DiagLogsResponse {
    val parts = mutableListOf("limit=${limit.coerceIn(1, 1000)}")
    if (source.isNotBlank() && source != "all") {
        parts.add("source=${encodeURIComponent(source)}")
    }
    if (level.isNotBlank() && level != "all") {
        parts.add("level=${encodeURIComponent(level)}")
    }
    if (query.isNotBlank()) {
        parts.add("q=${encodeURIComponent(query.trim())}")
    }
    return api.call("/api/debug/logs?${parts.joinToString("&")}")
}

suspend fun PebbleStore.uploadDebugLogs(
    source: String,
    sourceId: String,
    sourceName: String,
    entries: List<DiagLogEntry>,
): Int {
    val encoded = entries.map { e ->
        buildMap<String, Any?> {
            put("ts", e.ts)
            put("level", e.level)
            put("source", e.source)
            if (!e.sourceId.isNullOrBlank()) put("sourceId", e.sourceId)
            if (!e.sourceName.isNullOrBlank()) put("sourceName", e.sourceName)
            put("category", e.category)
            put("message", e.message)
            if (!e.fields.isNullOrEmpty()) put("fields", e.fields)
        }
    }
    val body = mapOf(
        "source" to source,
        "sourceId" to sourceId,
        "sourceName" to sourceName,
        "entries" to encoded,
    )
    val resp: DiagLogsUploadResponse = api.call("/api/debug/logs", method = "POST", body = body)
    return resp.accepted ?: entries.size
}

suspend fun PebbleStore.clearDebugLogs() {
    api.rawText("/api/debug/logs", method = "DELETE")
}
