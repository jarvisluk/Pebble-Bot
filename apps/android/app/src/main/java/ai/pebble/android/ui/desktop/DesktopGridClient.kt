package ai.pebble.android.ui.desktop
import android.graphics.BitmapFactory; import android.os.Handler; import android.os.Looper; import android.os.SystemClock; import androidx.compose.runtime.getValue; import androidx.compose.runtime.mutableStateOf; import androidx.compose.runtime.setValue; import androidx.compose.ui.graphics.ImageBitmap; import androidx.compose.ui.graphics.asImageBitmap; import ai.pebble.android.data.ApiClient; import ai.pebble.android.data.HubJson; import ai.pebble.android.data.KeyedStateMap; import ai.pebble.android.data.SharedHttp; import ai.pebble.android.data.asDisplayString; import ai.pebble.android.data.asStringList; import ai.pebble.android.data.mapToJsonObject; import kotlinx.serialization.json.jsonObject; import kotlinx.serialization.json.jsonPrimitive; import kotlinx.serialization.json.longOrNull; import okhttp3.Request; import okhttp3.Response; import okhttp3.WebSocket; import okhttp3.WebSocketListener; import okio.ByteString; import java.util.concurrent.ExecutorService; import java.util.concurrent.Executors; import java.util.concurrent.atomic.AtomicBoolean; internal const val WS_GRID_FRAME_JPEG: Byte = 0x10
internal data class GridBinaryFrame(val targetIdx: Int, val target: String, val seq: Long, val flags: Int, val jpegOffset: Int, val jpegLength: Int)
internal data class PendingGridFrame(val gen: Long, val frame: GridBinaryFrame, val raw: ByteArray? = null, val rawBytes: ByteString? = null) {
    fun materializeRaw(): ByteArray = raw ?: rawBytes!!.toByteArray()
}
internal class GridFrameCoalescer {
    private val lock = Any()
    private val pending = LinkedHashMap<String, PendingGridFrame>()
    private var draining = false
    var droppedFrames: Long = 0L
        private set

    fun enqueue(gen: Long, frame: GridBinaryFrame, raw: ByteArray): Boolean = synchronized(lock) {
        val prev = pending.put(frame.target, PendingGridFrame(gen = gen, frame = frame, raw = raw))
        if (prev != null) droppedFrames += 1L
        if (!draining) {
            draining = true
            true
        } else {
            false
        }
    }

    fun enqueue(gen: Long, frame: GridBinaryFrame, rawBytes: ByteString): Boolean = synchronized(lock) {
        val prev = pending.put(frame.target, PendingGridFrame(gen = gen, frame = frame, rawBytes = rawBytes))
        if (prev != null) droppedFrames += 1L
        if (!draining) {
            draining = true
            true
        } else {
            false
        }
    }

    fun pollNext(): PendingGridFrame? = synchronized(lock) {
        val it = pending.entries.iterator()
        if (!it.hasNext()) {
            draining = false
            return null
        }
        val entry = it.next()
        it.remove()
        entry.value
    }

    fun clear() = synchronized(lock) {
        pending.clear()
        draining = false
    }

    fun pendingTargetCount(): Int = synchronized(lock) { pending.size }
}
internal sealed interface GridServerEvent {
    data class Subscribed(val targets: List<String>, val version: Long = 0L, val maxDim: Int = 0, val maxFps: Double = 0.0) : GridServerEvent
    data class TargetState(val target: String, val state: String, val idx: Int? = null) : GridServerEvent
    data class Pong(val ts: Long = 0L) : GridServerEvent
}
internal fun buildGridSubscribePayload(targets: List<String>, maxFps: Int, maxDim: Int): String = buildString(64 + targets.size * 16) {
    append("{\"type\":\"subscribe\",\"targets\":[")
    for (i in targets.indices) {
        if (i > 0) append(',')
        appendJsonQuoted(this, targets[i])
    }
    append("],\"maxFps\":").append(maxFps).append(",\"maxDim\":").append(maxDim).append('}')
}; internal fun tryParseHotGridTextMessage(text: String): GridServerEvent? {
    val len = text.length
    if (len < 15 || text.indexOf('\\') >= 0) return null
    var i = 0
    while (i < len && text[i] <= ' ') i++
    if (i >= len || text[i] != '{') return null
    i++
    var typeStr: String? = null
    var tsVal = 0L
    var targetStr: String? = null
    var stateStr: String? = null
    var idxVal: Int? = null
    while (i < len) {
        while (i < len && (text[i] <= ' ' || text[i] == ',')) i++
        if (i >= len) return null
        if (text[i] == '}') {
            return when {
                typeStr.equals("pong", ignoreCase = true) -> GridServerEvent.Pong(ts = tsVal)
                typeStr.equals("target_state", ignoreCase = true) -> {
                    val t = targetStr?.takeIf { it.isNotEmpty() } ?: return null
                    val s = stateStr?.takeIf { it.isNotEmpty() } ?: return null
                    GridServerEvent.TargetState(target = t, state = s, idx = idxVal)
                }
                else -> null
            }
        }
        if (text[i] != '"') return null
        val keyStart = i + 1
        val keyEnd = text.indexOf('"', keyStart)
        if (keyEnd < 0) return null
        i = keyEnd + 1
        while (i < len && text[i] <= ' ') i++
        if (i >= len || text[i] != ':') return null
        i++
        while (i < len && text[i] <= ' ') i++
        if (i >= len) return null
        val keyLen = keyEnd - keyStart
        val vCh = text[i]
        if (vCh == '"') {
            val valStart = i + 1
            val valEnd = text.indexOf('"', valStart)
            if (valEnd < 0) return null
            i = valEnd + 1
            when {
                keyLen == 4 && text.regionMatches(keyStart, "type", 0, 4) -> {
                    typeStr = text.substring(valStart, valEnd)
                    if (!typeStr.equals("pong", ignoreCase = true) && !typeStr.equals("target_state", ignoreCase = true)) {
                        return null
                    }
                }
                keyLen == 6 && text.regionMatches(keyStart, "target", 0, 6) -> targetStr = text.substring(valStart, valEnd)
                keyLen == 5 && text.regionMatches(keyStart, "state", 0, 5) -> stateStr = text.substring(valStart, valEnd)
                keyLen == 3 && text.regionMatches(keyStart, "idx", 0, 3) -> idxVal = text.substring(valStart, valEnd).toIntOrNull()
                keyLen == 2 && text.regionMatches(keyStart, "ts", 0, 2) -> tsVal = text.substring(valStart, valEnd).toLongOrNull() ?: 0L
            }
        } else if (vCh == '-' || vCh in '0'..'9') {
            val numStart = i
            if (vCh == '-') i++
            if (i >= len || text[i] !in '0'..'9') return null
            var acc = 0L
            while (i < len && text[i] in '0'..'9') {
                acc = acc * 10L + (text[i] - '0')
                i++
            }
            if (i < len && (text[i] == '.' || text[i] == 'e' || text[i] == 'E')) return null
            val num = if (vCh == '-') -acc else acc
            when {
                keyLen == 2 && text.regionMatches(keyStart, "ts", 0, 2) -> tsVal = num
                keyLen == 3 && text.regionMatches(keyStart, "idx", 0, 3) -> idxVal = num.toInt()
            }
        } else if (vCh == 'n' && text.regionMatches(i, "null", 0, 4)) {
            i += 4
        } else if (vCh == 't' && text.regionMatches(i, "true", 0, 4)) {
            i += 4
        } else if (vCh == 'f' && text.regionMatches(i, "false", 0, 5)) {
            i += 5
        } else {
            return null
        }
    }
    return null
}
internal fun parseGridTextMessage(text: String): GridServerEvent? {
    tryParseHotGridTextMessage(text)?.let { return it }
    return runCatching { val obj = HubJson.parseToJsonElement(text).jsonObject; when (obj["type"]?.asDisplayString()?.lowercase()) { "subscribed" -> { val targets = obj["targets"]?.asStringList() ?: return null; val version = obj["version"]?.asDisplayString()?.toLongOrNull() ?: 0L; val maxDim = obj["maxDim"]?.asDisplayString()?.toIntOrNull() ?: 0; val maxFps = obj["maxFps"]?.asDisplayString()?.toDoubleOrNull() ?: 0.0; GridServerEvent.Subscribed(targets = targets, version = version, maxDim = maxDim, maxFps = maxFps) }; "target_state" -> { val target = obj["target"]?.asDisplayString()?.takeIf { it.isNotEmpty() } ?: return null; val state = obj["state"]?.asDisplayString()?.takeIf { it.isNotEmpty() } ?: return null; val idx = obj["idx"]?.asDisplayString()?.toIntOrNull(); GridServerEvent.TargetState(target = target, state = state, idx = idx) }; "pong" -> { val ts = obj["ts"]?.jsonPrimitive?.longOrNull ?: 0L; GridServerEvent.Pong(ts = ts) } else -> null } }.getOrNull()
}
internal fun parseGridBinaryFrame(raw: ByteArray, subscribedTargets: List<String>): GridBinaryFrame? { if (raw.size <= 7 || raw[0] != WS_GRID_FRAME_JPEG) return null; val idx = raw[1].toInt() and 0xFF; val target = subscribedTargets.getOrNull(idx) ?: return null; val seq = ((raw[2].toLong() and 0xFFL) shl 24) or ((raw[3].toLong() and 0xFFL) shl 16) or ((raw[4].toLong() and 0xFFL) shl 8) or (raw[5].toLong() and 0xFFL); val flags = raw[6].toInt() and 0xFF; return GridBinaryFrame(targetIdx = idx, target = target, seq = seq, flags = flags, jpegOffset = 7, jpegLength = raw.size - 7) }
internal fun parseGridBinaryFrame(raw: ByteString, subscribedTargets: List<String>): GridBinaryFrame? { if (raw.size <= 7 || raw[0] != WS_GRID_FRAME_JPEG) return null; val idx = raw[1].toInt() and 0xFF; val target = subscribedTargets.getOrNull(idx) ?: return null; val seq = ((raw[2].toLong() and 0xFFL) shl 24) or ((raw[3].toLong() and 0xFFL) shl 16) or ((raw[4].toLong() and 0xFFL) shl 8) or (raw[5].toLong() and 0xFFL); val flags = raw[6].toInt() and 0xFF; return GridBinaryFrame(targetIdx = idx, target = target, seq = seq, flags = flags, jpegOffset = 7, jpegLength = raw.size - 7) }
class DesktopGridClient {
    var connected by mutableStateOf(false)
        private set
    private val _thumbs = KeyedStateMap<ImageBitmap>()
    val thumbs: Map<String, ImageBitmap> get() = _thumbs
    private val _targetStates = KeyedStateMap<String>()
    val targetStates: Map<String, String> get() = _targetStates
    private val frameCoalescer = GridFrameCoalescer()
    private val mainHandler = Handler(Looper.getMainLooper()); private val stateLock = Any(); private var decodeExec: ExecutorService? = null; private var ws: WebSocket? = null; @Volatile private var connGen: Long = 0L; @Volatile private var subscribedTargets: List<String> = emptyList(); private var activeUrl: String = ""; private var activeToken: String = ""; private var wantedTargets: List<String> = emptyList(); private var wantedFps: Int = 2; private var wantedMaxDim: Int = 480; private var expectsAppPong: Boolean = false; private var sawAppPong: Boolean = false; private var sawSubscribed: Boolean = false; private var openedAtMs: Long = 0L; private var lastActivityMs: Long = 0L; private var isPaused: Boolean = false; private var connectTimeoutRunnable: Runnable? = null; private var livenessRunnable: Runnable? = null; private var reconnectRunnable: Runnable? = null; fun sync(url: String?, token: String, targets: List<String>, active: Boolean, fps: Int = 2, maxDim: Int = 480, expectAppPong: Boolean = false) { wantedTargets = targets; wantedFps = fps; wantedMaxDim = maxDim; expectsAppPong = expectAppPong; if (!active || url.isNullOrBlank() || targets.isEmpty()) { pause(); if (url.isNullOrBlank()) disconnect(); return }; isPaused = false; val currentWs = synchronized(stateLock) { ws }; if (currentWs != null && activeUrl == url && activeToken == token) { if (connected) { sendResume(); sendSubscribe() }; return }; connect(url, token) }
    fun pause() {
        if (isPaused) return; isPaused = true
        if (connected) {
            synchronized(stateLock) { ws }?.send("""{"type":"pause"}""")
        }
    }
    fun disconnect() { cancelTimers(); frameCoalescer.clear(); val prevWs: WebSocket?; val prevExec: ExecutorService?; synchronized(stateLock) { connGen += 1L; prevWs = ws; ws = null; prevExec = decodeExec; decodeExec = null; subscribedTargets = emptyList(); sawAppPong = false; sawSubscribed = false }; if (prevWs != null || prevExec != null) { SharedHttp.wsClient.dispatcher.executorService.execute { prevWs?.cancel(); prevExec?.shutdownNow() } }; activeUrl = ""; activeToken = ""; connected = false; _targetStates.clear() }; fun dispose() { disconnect() }; private fun cancelTimers() { connectTimeoutRunnable?.let { mainHandler.removeCallbacks(it) }; connectTimeoutRunnable = null; livenessRunnable?.let { mainHandler.removeCallbacks(it) }; livenessRunnable = null; reconnectRunnable?.let { mainHandler.removeCallbacks(it) }; reconnectRunnable = null }; private fun ensureDecodeExecLocked(): ExecutorService { val cur = decodeExec; if (cur != null && !cur.isShutdown) return cur; return Executors.newSingleThreadExecutor().also { decodeExec = it } }
    private fun connect(url: String, token: String) {
        cancelTimers(); val myGen: Long
        val prevWs: WebSocket?
        val exec: ExecutorService; synchronized(stateLock) { myGen = ++connGen; prevWs = ws; ws = null; subscribedTargets = wantedTargets.toList(); sawAppPong = false; sawSubscribed = false; openedAtMs = 0L; lastActivityMs = SystemClock.elapsedRealtime(); exec = ensureDecodeExecLocked() }
        if (prevWs != null) { SharedHttp.wsClient.dispatcher.executorService.execute { prevWs.cancel() } }; activeUrl = url; activeToken = token; connected = false; val reqBuilder = ApiClient.attachClientHeaders(Request.Builder().url(url)); if (token.isNotBlank()) { reqBuilder.addHeader("Authorization", "Bearer $token") }
        val attemptEnded = AtomicBoolean(false)
        val socket = SharedHttp.wsClient.newWebSocket(reqBuilder.build(), object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) {
                if (connGen != myGen) return; val now = SystemClock.elapsedRealtime(); synchronized(stateLock) { if (connGen != myGen) return; openedAtMs = now; lastActivityMs = now }
                mainHandler.post {
                    if (connGen != myGen) return@post
                    connectTimeoutRunnable?.let { mainHandler.removeCallbacks(it) }
                    connectTimeoutRunnable = null; connected = true
                    if (!isPaused) { sendSubscribe(webSocket) } else {
                        webSocket.send("""{"type":"pause"}""")
                    }
                    startLivenessWatchdog(myGen, webSocket, attemptEnded)
                }
            }
            override fun onMessage(webSocket: WebSocket, text: String) { if (connGen != myGen) return; synchronized(stateLock) { if (connGen != myGen) return; lastActivityMs = SystemClock.elapsedRealtime() }; when (val ev = parseGridTextMessage(text)) { is GridServerEvent.Subscribed -> { synchronized(stateLock) { if (connGen == myGen) { subscribedTargets = ev.targets; sawSubscribed = true } } }; is GridServerEvent.TargetState -> { mainHandler.post { if (connGen != myGen) return@post; _targetStates[ev.target] = ev.state } }; is GridServerEvent.Pong -> { synchronized(stateLock) { if (connGen == myGen) { sawAppPong = true } } }; null -> Unit } }
            override fun onMessage(webSocket: WebSocket, bytes: ByteString) {
                if (connGen != myGen) return; synchronized(stateLock) { if (connGen != myGen) return; lastActivityMs = SystemClock.elapsedRealtime() }; val targetsSnapshot = synchronized(stateLock) { subscribedTargets }; val frame = parseGridBinaryFrame(bytes, targetsSnapshot) ?: return
                if (frameCoalescer.enqueue(myGen, frame, bytes)) {
                    runCatching {
                        exec.execute {
                            while (true) {
                                val next = frameCoalescer.pollNext() ?: break
                                if (connGen != next.gen) continue
                                val raw = next.materializeRaw()
                                val bmp = BitmapFactory.decodeByteArray(raw, next.frame.jpegOffset, next.frame.jpegLength)
                                    ?.asImageBitmap() ?: continue
                                val targetId = next.frame.target
                                val frameGen = next.gen
                                mainHandler.post {
                                    if (connGen != frameGen) return@post
                                    _thumbs[targetId] = bmp
                                    if (_targetStates[targetId] != "live") {
                                        _targetStates[targetId] = "live"
                                    }
                                }
                            }
                        }
                    }
                }
            }
            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) { handleDrop(webSocket, myGen, attemptEnded) }
            override fun onClosed(webSocket: WebSocket, code: Int, reason: String) { handleDrop(webSocket, myGen, attemptEnded) }
        })
        val stillCurrent = synchronized(stateLock) { if (connGen == myGen && !attemptEnded.get()) { ws = socket; true } else { connGen == myGen } }; if (!stillCurrent) { socket.cancel(); return }; val timeoutTask = Runnable { if (connGen != myGen) return@Runnable; if (!connected) { socket.cancel(); handleDrop(socket, myGen, attemptEnded) } }; connectTimeoutRunnable = timeoutTask; mainHandler.postDelayed(timeoutTask, DesktopV2Protocol.WS_CONNECT_TIMEOUT_MS)
    }
    private fun startLivenessWatchdog(myGen: Long, socket: WebSocket, attemptEnded: AtomicBoolean) {
        livenessRunnable?.let { mainHandler.removeCallbacks(it) }
        val task = object : Runnable {
            override fun run() {
                if (connGen != myGen) return; val now = SystemClock.elapsedRealtime()
                val stale = synchronized(stateLock) {
                    if (connGen != myGen || ws !== socket) return; val idleMs = now - lastActivityMs; val openMs = if (openedAtMs > 0L) now - openedAtMs else 0L
                    when {
                        isPaused -> false; (expectsAppPong || sawAppPong) && idleMs > DesktopV2Protocol.PONG_TIMEOUT_MS -> true
                        !sawSubscribed && openMs > DesktopV2Protocol.PONG_TIMEOUT_MS -> true
                        else -> false
                    }
                }
                if (stale) { socket.cancel(); handleDrop(socket, myGen, attemptEnded); return }; if (!isPaused) { socket.send(buildControlPingJson(System.currentTimeMillis())) }; mainHandler.postDelayed(this, DesktopV2Protocol.PING_INTERVAL_MS)
            }
        }
        livenessRunnable = task; mainHandler.postDelayed(task, DesktopV2Protocol.PING_INTERVAL_MS)
    }
    private fun handleDrop(webSocket: WebSocket, myGen: Long, attemptEnded: AtomicBoolean) { synchronized(stateLock) { if (connGen != myGen) return; attemptEnded.set(true); if (ws === webSocket) ws = null }; mainHandler.post { if (connGen != myGen) return@post; connectTimeoutRunnable?.let { mainHandler.removeCallbacks(it) }; connectTimeoutRunnable = null; livenessRunnable?.let { mainHandler.removeCallbacks(it) }; livenessRunnable = null; connected = false; if (!isPaused && activeUrl.isNotBlank() && wantedTargets.isNotEmpty()) { val urlCopy = activeUrl; val tokCopy = activeToken; val retry = Runnable { val curWs = synchronized(stateLock) { ws }; if (!isPaused && activeUrl == urlCopy && curWs == null && wantedTargets.isNotEmpty()) { connect(urlCopy, tokCopy) } }; reconnectRunnable = retry; mainHandler.postDelayed(retry, 2000L) } } }
    private fun sendResume() {
        synchronized(stateLock) { ws }?.send("""{"type":"resume"}""")
    }
    private fun sendSubscribe(socketOverride: WebSocket? = null) { val targetsCopy = wantedTargets.toList(); synchronized(stateLock) { subscribedTargets = targetsCopy }; val payload = buildGridSubscribePayload(targetsCopy, wantedFps, wantedMaxDim); (socketOverride ?: synchronized(stateLock) { ws })?.send(payload) }
}
