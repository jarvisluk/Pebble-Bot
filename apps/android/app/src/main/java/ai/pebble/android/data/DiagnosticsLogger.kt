package ai.pebble.android.data

import java.lang.ref.WeakReference

fun ClientDiagnosticsLogger.attach(store: PebbleStore) {
    val storeRef = WeakReference(store)
    attachTransport(
        object : DiagLogTransport {
            override val canUpload: Boolean
                get() {
                    val s = storeRef.get() ?: return false
                    return s.isConnected && s.supports("debug.logs")
                }

            override suspend fun uploadDebugLogs(
                source: String,
                sourceId: String,
                sourceName: String,
                entries: List<DiagLogEntry>,
            ): Int {
                val s = storeRef.get() ?: return 0
                return s.uploadDebugLogs(
                    source = source,
                    sourceId = sourceId,
                    sourceName = sourceName,
                    entries = entries,
                )
            }
        },
    )
}

suspend fun PebbleStore.fetchDebugLogs(
    source: String = "",
    level: String = "",
    query: String = "",
    limit: Int = 250,
    sourceId: String? = null,
): DiagLogsResponse {
    val parts = mutableListOf(
        "limit=${limit.coerceIn(1, 1000)}",
        "scope=mesh",
    )
    if (source.isNotBlank() && source != "all") {
        parts.add("source=${encodeURIComponent(source)}")
    }
    if (!sourceId.isNullOrBlank()) {
        parts.add("sourceId=${encodeURIComponent(sourceId.trim())}")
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
    api.rawText("/api/debug/logs?scope=mesh", method = "DELETE")
}
