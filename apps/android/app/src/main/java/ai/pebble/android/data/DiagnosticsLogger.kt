package ai.pebble.android.data

import android.app.ActivityManager
import android.app.ApplicationExitInfo
import android.content.Context
import android.os.SystemClock
import android.os.Build
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.serialization.Serializable
import kotlinx.serialization.encodeToString
import java.io.File
import java.io.FileOutputStream
import java.lang.ref.WeakReference
import java.util.UUID
import java.util.concurrent.atomic.AtomicBoolean
import kotlin.coroutines.coroutineContext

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
    private const val MAX_UPLOAD_BATCH = 80
    private const val RETRY_BASE_DELAY_MS = 5_000L
    private const val RETRY_MAX_DELAY_MS = 60_000L
    private const val MAX_SESSION_FILE_BYTES = 512L * 1024L
    private const val TRIM_TARGET_BYTES = 256L * 1024L
    private const val PREFS_NAME = "pebble_diag_prefs"
    private const val KEY_DEVICE_ID = "device_id"
    private const val KEY_LAST_EXIT_REASON_TS = "last_exit_reason_ts"
    private const val DIAG_DIR_NAME = "pebble_diag"
    private const val FILE_SESSION_CURRENT = "session-current.jsonl"
    private const val FILE_SESSION_PREV = "session-prev.jsonl"
    private const val FILE_CRASH_PENDING = "crash-pending.jsonl"

    private val processStartElapsedMs = SystemClock.elapsedRealtime()
    private val coldStartRecorded = AtomicBoolean(false)
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val lock = Any()
    private val ioLock = Any()
    private val ring = ArrayDeque<DiagLogEntry>()
    private val pending = ArrayDeque<DiagLogEntry>()
    private var localSeq = 0L
    private var storeRef: WeakReference<PebbleStore>? = null
    private var flushJob: Job? = null
    private var flushing = false
    private var consecutiveFailures = 0
    private var initialized = false
    private var diagDir: File? = null
    private var crashHandlerInstalled = false

    val source: String = "android"

    @Volatile
    var sourceId: String = "android-${UUID.randomUUID().toString().take(8)}"
        private set

    val sourceName: String = listOf(Build.MANUFACTURER, Build.MODEL)
        .filter { it.isNotBlank() }
        .joinToString(" ")
        .ifBlank { "Android" }

    fun init(context: Context) {
        val appCtx = context.applicationContext ?: context
        synchronized(lock) {
            if (initialized) return
            initialized = true
        }

        val prefs = runCatching {
            appCtx.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        }.getOrNull()

        if (prefs != null) {
            val savedId = prefs.getString(KEY_DEVICE_ID, null)?.trim()?.takeIf { it.isNotEmpty() }
            if (savedId != null) {
                sourceId = savedId
            } else {
                val fresh = "android-${UUID.randomUUID().toString().take(8)}"
                sourceId = fresh
                prefs.edit().putString(KEY_DEVICE_ID, fresh).apply()
            }
        }

        val dir = runCatching {
            File(appCtx.filesDir, DIAG_DIR_NAME).apply { mkdirs() }
        }.getOrNull()

        if (dir != null) {
            synchronized(ioLock) {
                diagDir = dir
                rotateSessionFilesLocked(dir)
                loadPreviousSessionAndCrashLocked(dir)
            }
        }

        installUncaughtExceptionHandler()
        inspectHistoricalExitReasons(appCtx, prefs)
    }

    fun recordColdStartIfNeeded(stage: String) {
        if (!coldStartRecorded.compareAndSet(false, true)) return
        val ms = (SystemClock.elapsedRealtime() - processStartElapsedMs).coerceAtLeast(0L)
        val level = if (ms >= 2000L) "warn" else "info"
        log(level, "perf", "app_cold_start (${ms}ms)", mapOf("coldStartMs" to ms.toString(), "stage" to stage))
    }

    fun attach(store: PebbleStore) {
        synchronized(lock) {
            storeRef = WeakReference(store)
            consecutiveFailures = 0
        }
        scheduleFlush(800L)
    }

    fun localEntries(): List<DiagLogEntry> = synchronized(lock) { ring.toList() }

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
        appendToCurrentSessionAsync(entry)
        val urgent = entry.level == "error" || entry.level == "warn"
        scheduleFlush(if (urgent) 1000L else 4000L)
    }

    suspend fun flushNow(includeRecentIfEmpty: Boolean = false): Int =
        flushNowInternal(includeRecentIfEmpty = includeRecentIfEmpty, fromScheduledTimer = false)

    private suspend fun flushNowInternal(
        includeRecentIfEmpty: Boolean,
        fromScheduledTimer: Boolean,
    ): Int {
        val store = synchronized(lock) { storeRef?.get() } ?: return 0
        if (!store.isConnected || !store.supports("debug.logs")) return 0
        val currentJob = coroutineContext[Job]
        val (batch, fromPending) = synchronized(lock) {
            if (flushing) return 0
            if (!fromScheduledTimer) {
                val pendingJob = flushJob
                if (pendingJob != null && pendingJob !== currentJob) {
                    pendingJob.cancel()
                }
                if (pendingJob !== currentJob) {
                    flushJob = null
                }
            } else if (flushJob === currentJob) {
                flushJob = null
            }
            val out = if (pending.isNotEmpty()) {
                val count = minOf(pending.size, MAX_UPLOAD_BATCH)
                val slice = ArrayList<DiagLogEntry>(count)
                repeat(count) { slice.add(pending.removeFirst()) }
                slice to true
            } else if (includeRecentIfEmpty) {
                ring.toList().takeLast(60) to false
            } else {
                emptyList<DiagLogEntry>() to false
            }
            if (out.first.isEmpty()) return 0
            flushing = true
            out
        }
        var succeeded = false
        var failed = false
        return try {
            val accepted = store.uploadDebugLogs(
                source = source,
                sourceId = sourceId,
                sourceName = sourceName,
                entries = batch,
            )
            succeeded = true
            synchronized(lock) { consecutiveFailures = 0 }
            if (fromPending) {
                clearCrashPendingFileAsync()
            }
            accepted
        } catch (e: CancellationException) {
            if (fromPending) {
                synchronized(lock) {
                    val merged = (batch + pending.toList()).takeLast(MAX_PENDING)
                    pending.clear()
                    merged.forEach { pending.addLast(it) }
                }
            }
            throw e
        } catch (_: Throwable) {
            failed = true
            if (fromPending) {
                synchronized(lock) {
                    val merged = (batch + pending.toList()).takeLast(MAX_PENDING)
                    pending.clear()
                    merged.forEach { pending.addLast(it) }
                }
            }
            0
        } finally {
            val nextDelayMs: Long? = synchronized(lock) {
                flushing = false
                when {
                    succeeded && pending.isNotEmpty() -> 400L
                    failed -> {
                        consecutiveFailures += 1
                        if (pending.isNotEmpty()) {
                            computeRetryDelayMs(consecutiveFailures)
                        } else {
                            null
                        }
                    }
                    else -> null
                }
            }
            if (nextDelayMs != null && store.isConnected && store.supports("debug.logs")) {
                scheduleFlush(nextDelayMs)
            }
        }
    }

    internal fun computeRetryDelayMs(failures: Int): Long {
        val shift = (failures - 1).coerceIn(0, 4)
        return (RETRY_BASE_DELAY_MS shl shift).coerceAtMost(RETRY_MAX_DELAY_MS)
    }

    private fun scheduleFlush(delayMs: Long) {
        val store = synchronized(lock) { storeRef?.get() } ?: return
        if (!store.isConnected || !store.supports("debug.logs")) return
        synchronized(lock) {
            if (flushJob?.isActive == true && delayMs > 1500L) return
            flushJob?.cancel()
            flushJob = scope.launch {
                delay(delayMs)
                synchronized(lock) {
                    if (flushJob === coroutineContext[Job]) {
                        flushJob = null
                    }
                }
                flushNowInternal(includeRecentIfEmpty = false, fromScheduledTimer = true)
            }
        }
    }

    private fun rotateSessionFilesLocked(dir: File) {
        runCatching {
            val current = File(dir, FILE_SESSION_CURRENT)
            val prev = File(dir, FILE_SESSION_PREV)
            if (current.exists() && current.length() > 0L) {
                if (prev.exists()) prev.delete()
                if (!current.renameTo(prev)) {
                    current.copyTo(prev, overwrite = true)
                    current.delete()
                }
            }
            if (!current.exists()) {
                current.createNewFile()
            }
        }
    }

    private fun loadPreviousSessionAndCrashLocked(dir: File) {
        val prevFile = File(dir, FILE_SESSION_PREV)
        val crashFile = File(dir, FILE_CRASH_PENDING)
        val prevEntries = readJsonlTail(prevFile, maxLines = 40)
        val crashEntries = readJsonlTail(crashFile, maxLines = 60)
        if (prevEntries.isEmpty() && crashEntries.isEmpty()) return

        val combined = ArrayList<DiagLogEntry>(prevEntries.size + crashEntries.size)
        prevEntries.forEach { combined.add(tagPrevSession(it)) }
        crashEntries.forEach { combined.add(tagPrevSession(it)) }

        synchronized(lock) {
            for (raw in combined) {
                localSeq += 1L
                val e = raw.copy(seq = localSeq)
                ring.addLast(e)
                while (ring.size > MAX_RING) ring.removeFirst()
                pending.addLast(e)
                while (pending.size > MAX_PENDING) pending.removeFirst()
            }
        }
    }

    private fun tagPrevSession(entry: DiagLogEntry): DiagLogEntry {
        val mergedFields = LinkedHashMap<String, String>()
        entry.fields?.let { mergedFields.putAll(it) }
        mergedFields["prevSession"] = "true"
        return entry.copy(fields = mergedFields)
    }

    private fun readJsonlTail(file: File, maxLines: Int): List<DiagLogEntry> {
        if (!file.exists() || file.length() <= 0L) return emptyList()
        return runCatching {
            val lines = file.readLines(Charsets.UTF_8)
                .asSequence()
                .map { it.trim() }
                .filter { it.isNotEmpty() }
                .toList()
                .takeLast(maxLines)
            lines.mapNotNull { line ->
                runCatching { HubJson.decodeFromString<DiagLogEntry>(line) }.getOrNull()
            }
        }.getOrDefault(emptyList())
    }

    private fun appendToCurrentSessionAsync(entry: DiagLogEntry) {
        val dir = diagDir ?: return
        scope.launch {
            synchronized(ioLock) {
                runCatching {
                    val file = File(dir, FILE_SESSION_CURRENT)
                    val line = HubJson.encodeToString(entry) + "\n"
                    FileOutputStream(file, true).use { fos ->
                        fos.write(line.toByteArray(Charsets.UTF_8))
                    }
                    if (file.length() > MAX_SESSION_FILE_BYTES) {
                        trimFileToTailLocked(file, TRIM_TARGET_BYTES)
                    }
                }
            }
        }
    }

    private fun trimFileToTailLocked(file: File, targetBytes: Long) {
        runCatching {
            val bytes = file.readBytes()
            if (bytes.size <= targetBytes) return
            var start = (bytes.size - targetBytes.toInt()).coerceAtLeast(0)
            while (start < bytes.size && bytes[start] != '\n'.code.toByte()) {
                start += 1
            }
            if (start < bytes.size) start += 1
            val tail = if (start < bytes.size) bytes.copyOfRange(start, bytes.size) else ByteArray(0)
            file.writeBytes(tail)
        }
    }

    private fun clearCrashPendingFileAsync() {
        val dir = diagDir ?: return
        scope.launch {
            synchronized(ioLock) {
                runCatching {
                    val crashFile = File(dir, FILE_CRASH_PENDING)
                    if (crashFile.exists()) {
                        crashFile.delete()
                    }
                }
            }
        }
    }

    private fun installUncaughtExceptionHandler() {
        synchronized(lock) {
            if (crashHandlerInstalled) return
            crashHandlerInstalled = true
        }
        val prevHandler = Thread.getDefaultUncaughtExceptionHandler()
        Thread.setDefaultUncaughtExceptionHandler { thread, throwable ->
            runCatching { recordUncaughtCrashSync(thread, throwable) }
            prevHandler?.uncaughtException(thread, throwable)
        }
    }

    private fun recordUncaughtCrashSync(thread: Thread, throwable: Throwable) {
        val dir = diagDir ?: return
        val breadcrumbs = synchronized(lock) { ring.toList().takeLast(30) }
        val stackSummary = buildString {
            throwable.stackTrace.take(12).forEachIndexed { idx, frame ->
                if (idx > 0) append(" | ")
                append(frame.className.substringAfterLast('.'))
                append('.')
                append(frame.methodName)
                if (frame.lineNumber >= 0) {
                    append(':')
                    append(frame.lineNumber)
                }
            }
        }.take(600)
        val msg = buildString {
            append(throwable.javaClass.name)
            val m = throwable.message?.trim().orEmpty()
            if (m.isNotEmpty()) {
                append(": ")
                append(m.take(300))
            }
        }.take(600)
        val fields = buildMap {
            put("thread", thread.name.ifBlank { "unknown" })
            put("exception", throwable.javaClass.name)
            if (stackSummary.isNotEmpty()) put("stack", stackSummary)
            throwable.cause?.let { cause ->
                put("cause", "${cause.javaClass.simpleName}: ${cause.message.orEmpty().take(160)}".trimEnd(':', ' '))
            }
        }
        val crashEntry = DiagLogEntry(
            seq = synchronized(lock) { ++localSeq },
            ts = System.currentTimeMillis(),
            level = "error",
            source = source,
            sourceId = sourceId,
            sourceName = sourceName,
            category = "crash",
            message = msg,
            fields = fields,
        )
        val sb = StringBuilder()
        for (crumb in breadcrumbs) {
            runCatching { sb.append(HubJson.encodeToString(crumb)).append('\n') }
        }
        runCatching { sb.append(HubJson.encodeToString(crashEntry)).append('\n') }
        val crashFile = File(dir, FILE_CRASH_PENDING)
        FileOutputStream(crashFile, false).use { fos ->
            fos.write(sb.toString().toByteArray(Charsets.UTF_8))
            fos.flush()
            runCatching { fos.fd.sync() }
        }
    }

    private fun inspectHistoricalExitReasons(
        appCtx: Context,
        prefs: android.content.SharedPreferences?,
    ) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.R) return
        runCatching {
            val am = appCtx.getSystemService(Context.ACTIVITY_SERVICE) as? ActivityManager ?: return
            val reasons = am.getHistoricalProcessExitReasons(appCtx.packageName, 0, 10)
            if (reasons.isEmpty()) return
            val lastTs = prefs?.getLong(KEY_LAST_EXIT_REASON_TS, 0L) ?: 0L
            var maxTs = lastTs
            val relevant = reasons
                .filter { r ->
                    r.timestamp > lastTs && (
                        r.reason == ApplicationExitInfo.REASON_CRASH ||
                            r.reason == ApplicationExitInfo.REASON_CRASH_NATIVE ||
                            r.reason == ApplicationExitInfo.REASON_ANR ||
                            r.reason == ApplicationExitInfo.REASON_LOW_MEMORY
                        )
                }
                .sortedBy { it.timestamp }
            for (r in relevant) {
                val reasonLabel = when (r.reason) {
                    ApplicationExitInfo.REASON_CRASH -> "crash"
                    ApplicationExitInfo.REASON_CRASH_NATIVE -> "crash_native"
                    ApplicationExitInfo.REASON_ANR -> "anr"
                    ApplicationExitInfo.REASON_LOW_MEMORY -> "low_memory"
                    else -> "other"
                }
                val desc = r.description?.trim()?.take(240).orEmpty()
                val msg = if (desc.isNotEmpty()) {
                    "Process exit ($reasonLabel): $desc"
                } else {
                    "Process exit ($reasonLabel)"
                }
                val fields = buildMap {
                    put("reason", reasonLabel)
                    put("exitTs", r.timestamp.toString())
                    put("status", r.status.toString())
                    put("prevSession", "true")
                    if (r.processName.isNotBlank()) put("process", r.processName)
                }
                log("error", "crash", msg, fields)
                if (r.timestamp > maxTs) maxTs = r.timestamp
            }
            for (r in reasons) {
                if (r.timestamp > maxTs) maxTs = r.timestamp
            }
            if (maxTs > lastTs && prefs != null) {
                prefs.edit().putLong(KEY_LAST_EXIT_REASON_TS, maxTs).apply()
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
    val parts = mutableListOf(
        "limit=${limit.coerceIn(1, 1000)}",
        "scope=mesh",
    )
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
    api.rawText("/api/debug/logs?scope=mesh", method = "DELETE")
}
