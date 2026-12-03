package ai.pebble.android.ui.desktop

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Matrix
import android.graphics.SurfaceTexture
import android.media.MediaCodec
import android.media.MediaCodecList
import android.media.MediaFormat
import android.os.Build
import android.os.Handler
import android.os.HandlerThread
import android.os.Looper
import android.os.SystemClock
import android.view.Surface
import android.view.TextureView
import android.view.View
import android.widget.FrameLayout
import android.widget.ImageView
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.remember
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.ImageBitmap
import androidx.compose.ui.viewinterop.AndroidView
import ai.pebble.android.data.ApiClient
import ai.pebble.android.data.SharedHttp
import ai.pebble.android.data.mapToJsonObject
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okio.ByteString
import org.json.JSONObject
import java.nio.ByteBuffer
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicInteger

enum class DesktopStreamOwner {
    SIDEBAR,
    STAGE,
}

data class DesktopStreamMeta(
    val imageWidth: Double = 1280.0,
    val imageHeight: Double = 720.0,
    val logicalX: Double = 0.0,
    val logicalY: Double = 0.0,
    val logicalWidth: Double = 1440.0,
    val logicalHeight: Double = 900.0,
    val preset: String = "",
    val bitrateKbps: Int = 0,
)

private val cachedDeviceHevcSupport: Boolean by lazy {
    runCatching {
        val list = MediaCodecList(MediaCodecList.REGULAR_CODECS)
        list.codecInfos.any { info ->
            !info.isEncoder && info.supportedTypes.any { it.equals(MediaFormat.MIMETYPE_VIDEO_HEVC, ignoreCase = true) }
        }
    }.getOrDefault(false)
}

fun deviceSupportsHevcDecoder(): Boolean = cachedDeviceHevcSupport

class DesktopStreamHub {
    private data class Lease(
        val streamKey: String,
        val url: String,
        val token: String,
        val preset: String,
        val isV2: Boolean,
        val attemptId: Long,
        val trackFps: Boolean,
        val reconnectGen: Int = 0,
    )

    private val mainHandler = Handler(Looper.getMainLooper())
    private val stateLock = Any()
    private val leases = HashMap<DesktopStreamOwner, Lease>()
    private var sidebarView: H264NativeSurfaceView? = null
    private var stageView: H264NativeSurfaceView? = null

    private var ws: WebSocket? = null
    @Volatile
    private var connGen: Long = 0L
    private var activeAttemptId: Long = 0L
    private var activeKey: String = ""
    private var activeToken: String = ""
    private var activePreset: String = "auto"
    private var activeIsV2: Boolean = false
    private var activeTrackFps: Boolean = true
    private var activeReconnectGen: Int = 0
    private var connected: Boolean = false
    private var wsOpened: Boolean = false
    private var hadFirstFrame: Boolean = false
    private var currentStreamEpoch: Int = -1
    private var activeCodecLabel: String = ""
    private var lastActivityMs: Long = 0L
    private var lastMeta: DesktopStreamMeta? = null
    private var lastV2ConfigHeader: DesktopV2FrameHeader? = null
    private var lastV2Config: DesktopV2CodecConfig? = null
    private var lastKeyPayload: ByteArray? = null
    private var lastKeyIsHevc: Boolean = false
    private var lastKeyIsV2: Boolean = false
    private var lastKeyHeader: DesktopV2FrameHeader? = null
    private var lastVps: ByteArray? = null
    private var lastSps: ByteArray? = null
    private var lastPps: ByteArray? = null
    private var activeAttemptFailedLatch: AtomicBoolean = AtomicBoolean(false)
    private val frameCounter = AtomicInteger(0)

    private var connectTimeoutRunnable: Runnable? = null
    private var firstFrameWatchdogRunnable: Runnable? = null
    private var pingRunnable: Runnable? = null

    var cachedFallbackTarget: String = ""
        private set
    var cachedFallbackBitmap: ImageBitmap? = null
        private set
    var cachedFallbackMeta: DesktopStreamMeta? = null
        private set

    private val stopGraceRunnable = Runnable {
        if (leases.isEmpty()) {
            stopNow(clearFrames = false)
        }
    }

    private val fpsRunnable = object : Runnable {
        override fun run() {
            val fps = frameCounter.getAndSet(0)
            val snap = synchronized(stateLock) {
                if (ws != null && activeTrackFps) {
                    Triple(activeViewLocked(), connected, true)
                } else {
                    Triple(null, false, false)
                }
            }
            if (snap.third) {
                snap.first?.deliverStatus(snap.second, fps)
                mainHandler.postDelayed(this, 1000L)
            }
        }
    }

    private fun activeViewLocked(): H264NativeSurfaceView? = stageView ?: sidebarView
    private fun activeView(): H264NativeSurfaceView? = synchronized(stateLock) { activeViewLocked() }

    fun isConnectedFor(streamKey: String): Boolean = synchronized(stateLock) {
        ws != null && connected && activeKey == streamKey
    }

    fun currentMetaFor(streamKey: String): DesktopStreamMeta? = synchronized(stateLock) {
        if (activeKey == streamKey) lastMeta else null
    }

    fun cacheFallbackFrame(target: String, bitmap: ImageBitmap, meta: DesktopStreamMeta?) {
        cachedFallbackTarget = target
        cachedFallbackBitmap = bitmap
        if (meta != null) cachedFallbackMeta = meta
    }

    fun cachedFallback(target: String): Pair<ImageBitmap, DesktopStreamMeta?>? {
        val bmp = cachedFallbackBitmap ?: return null
        if (cachedFallbackTarget != target) return null
        return bmp to cachedFallbackMeta
    }

    fun clearFallbackCache() {
        cachedFallbackTarget = ""
        cachedFallbackBitmap = null
        cachedFallbackMeta = null
    }

    internal fun attachView(owner: DesktopStreamOwner, view: H264NativeSurfaceView) {
        val shouldReplay = synchronized(stateLock) {
            val prev = activeViewLocked()
            when (owner) {
                DesktopStreamOwner.STAGE -> stageView = view
                DesktopStreamOwner.SIDEBAR -> sidebarView = view
            }
            val next = activeViewLocked()
            next != null && next === view && (next !== prev || connected)
        }
        if (shouldReplay) {
            replayStateTo(view)
        }
    }

    internal fun detachView(owner: DesktopStreamOwner, view: H264NativeSurfaceView) {
        val nextToReplay = synchronized(stateLock) {
            val prev = activeViewLocked()
            when (owner) {
                DesktopStreamOwner.STAGE -> if (stageView === view) stageView = null
                DesktopStreamOwner.SIDEBAR -> if (sidebarView === view) sidebarView = null
            }
            val next = activeViewLocked()
            if (next != null && next !== prev && connected) next else null
        }
        if (nextToReplay != null) {
            replayStateTo(nextToReplay)
        }
    }

    internal fun updateLease(
        owner: DesktopStreamOwner,
        streamKey: String,
        url: String,
        token: String,
        preset: String,
        isV2: Boolean,
        attemptId: Long,
        active: Boolean,
        trackFps: Boolean,
        reconnectGen: Int = 0,
    ) {
        if (!active || url.isBlank() || streamKey.isBlank()) {
            releaseLease(owner, immediate = !active, clearFrames = false)
            return
        }
        mainHandler.removeCallbacks(stopGraceRunnable)
        leases[owner] = Lease(
            streamKey = streamKey,
            url = url,
            token = token,
            preset = preset.ifBlank { "auto" },
            isV2 = isV2,
            attemptId = attemptId,
            trackFps = trackFps,
            reconnectGen = reconnectGen,
        )
        reconcile()
    }

    internal fun releaseLease(
        owner: DesktopStreamOwner,
        immediate: Boolean = false,
        clearFrames: Boolean = false,
    ) {
        leases.remove(owner)
        if (leases.isNotEmpty()) {
            reconcile()
            return
        }
        if (immediate) {
            stopNow(clearFrames = clearFrames)
            return
        }
        mainHandler.removeCallbacks(stopGraceRunnable)
        mainHandler.postDelayed(stopGraceRunnable, 500L)
    }

    fun sendInput(eventJson: String) {
        val cur = synchronized(stateLock) { ws } ?: return
        val payload = JSONObject().put("type", "input").put("event", JSONObject(eventJson)).toString()
        cur.send(payload)
    }

    fun sendPause() {
        val cur = synchronized(stateLock) { if (activeIsV2) ws else null } ?: return
        cur.send("""{"type":"pause"}""")
    }

    fun sendResume() {
        val cur = synchronized(stateLock) { if (activeIsV2) ws else null } ?: return
        cur.send("""{"type":"resume"}""")
    }

    fun requestKeyframe() {
        activeView()?.markNeedKeyframe()
        synchronized(stateLock) { ws }?.send("""{"type":"keyframe"}""")
    }

    fun stopNow(clearFrames: Boolean = true) {
        cancelWatchdogs()
        mainHandler.removeCallbacks(stopGraceRunnable)
        mainHandler.removeCallbacks(fpsRunnable)
        leases.clear()
        val prevWs: WebSocket?
        val sView: H264NativeSurfaceView?
        val bView: H264NativeSurfaceView?
        synchronized(stateLock) {
            connGen += 1L
            prevWs = ws
            ws = null
            activeAttemptId = 0L
            activeKey = ""
            activeToken = ""
            activePreset = "auto"
            activeIsV2 = false
            activeReconnectGen = 0
            connected = false
            wsOpened = false
            hadFirstFrame = false
            currentStreamEpoch = -1
            activeCodecLabel = ""
            lastActivityMs = 0L
            lastMeta = null
            lastV2ConfigHeader = null
            lastV2Config = null
            lastKeyPayload = null
            lastKeyIsHevc = false
            lastKeyIsV2 = false
            lastKeyHeader = null
            lastVps = null
            lastSps = null
            lastPps = null
            activeAttemptFailedLatch = AtomicBoolean(true)
            sView = stageView
            bView = sidebarView
        }
        frameCounter.set(0)
        prevWs?.cancel()
        sView?.resetDecoder(clearStillFrame = clearFrames)
        bView?.resetDecoder(clearStillFrame = clearFrames)
    }

    private fun cancelWatchdogs() {
        connectTimeoutRunnable?.let { mainHandler.removeCallbacks(it) }
        connectTimeoutRunnable = null
        firstFrameWatchdogRunnable?.let { mainHandler.removeCallbacks(it) }
        firstFrameWatchdogRunnable = null
        pingRunnable?.let { mainHandler.removeCallbacks(it) }
        pingRunnable = null
    }

    private data class ReplaySnapshot(
        val attemptId: Long,
        val meta: DesktopStreamMeta?,
        val connected: Boolean,
        val isV2: Boolean,
        val v2ConfigHeader: DesktopV2FrameHeader?,
        val v2Config: DesktopV2CodecConfig?,
        val keyData: ByteArray?,
        val keyHeader: DesktopV2FrameHeader?,
        val isHevc: Boolean,
        val vps: ByteArray?,
        val sps: ByteArray?,
        val pps: ByteArray?,
        val socket: WebSocket?,
    )

    private fun replayStateTo(view: H264NativeSurfaceView) {
        val snap = synchronized(stateLock) {
            ReplaySnapshot(
                attemptId = activeAttemptId,
                meta = lastMeta,
                connected = connected,
                isV2 = lastKeyIsV2,
                v2ConfigHeader = lastV2ConfigHeader,
                v2Config = lastV2Config,
                keyData = lastKeyPayload,
                keyHeader = lastKeyHeader,
                isHevc = lastKeyIsHevc,
                vps = lastVps,
                sps = lastSps,
                pps = lastPps,
                socket = ws,
            )
        }
        snap.meta?.let { meta ->
            mainHandler.post { view.deliverMeta(meta) }
        }
        val keyData = snap.keyData
        if (snap.connected && keyData != null) {
            if (snap.isV2 && snap.v2Config != null && snap.v2ConfigHeader != null && snap.keyHeader != null) {
                view.enqueueV2CodecConfig(snap.attemptId, snap.v2ConfigHeader, snap.v2Config)
                view.enqueueV2VideoFrame(snap.attemptId, snap.keyHeader, keyData, payloadOffset = DesktopV2Protocol.HEADER_SIZE, payloadLen = snap.keyHeader.payloadLen.toInt(), trackFrame = false)
            } else {
                view.seedV1ParameterSets(snap.attemptId, snap.vps, snap.sps, snap.pps)
                view.enqueueV1Packet(snap.attemptId, keyData, isKey = true, isHevc = snap.isHevc, trackFrame = false)
            }
            mainHandler.post { view.deliverStatus(true, 0) }
            snap.socket?.send("""{"type":"keyframe"}""")
        }
    }

    private fun reconcile() {
        val win = leases[DesktopStreamOwner.STAGE] ?: leases[DesktopStreamOwner.SIDEBAR]
        if (win == null) {
            stopNow(clearFrames = false)
            return
        }
        var restartFps = false
        var stopFps = false
        var sendPresetSocket: WebSocket? = null
        var replayView: H264NativeSurfaceView? = null
        val canReuse = synchronized(stateLock) {
            val reusable = ws != null &&
                activeKey == win.streamKey &&
                activeToken == win.token &&
                activeIsV2 == win.isV2 &&
                activeAttemptId == win.attemptId &&
                activeReconnectGen == win.reconnectGen
            if (reusable) {
                if (activeTrackFps != win.trackFps) {
                    activeTrackFps = win.trackFps
                    if (activeTrackFps) restartFps = true else stopFps = true
                }
                if (activePreset != win.preset) {
                    activePreset = win.preset
                    if (wsOpened) {
                        sendPresetSocket = ws
                    }
                }
                if (connected) {
                    replayView = activeViewLocked()
                }
            }
            reusable
        }
        if (canReuse) {
            if (stopFps) {
                mainHandler.removeCallbacks(fpsRunnable)
            } else if (restartFps) {
                mainHandler.removeCallbacks(fpsRunnable)
                frameCounter.set(0)
                mainHandler.postDelayed(fpsRunnable, 1000L)
            }
            sendPresetSocket?.send(JSONObject().put("type", "profile").put("preset", win.preset).toString())
            replayView?.let { replayStateTo(it) }
            return
        }

        connectFresh(win)
    }

    private fun connectFresh(lease: Lease) {
        cancelWatchdogs()
        mainHandler.removeCallbacks(fpsRunnable)
        val myGen: Long
        val myAttemptId = lease.attemptId
        val attemptFailedLatch = AtomicBoolean(false)
        val prevWs: WebSocket?
        val sView: H264NativeSurfaceView?
        val bView: H264NativeSurfaceView?
        synchronized(stateLock) {
            myGen = ++connGen
            prevWs = ws
            ws = null
            activeAttemptId = myAttemptId
            activeKey = lease.streamKey
            activeToken = lease.token
            activePreset = lease.preset
            activeIsV2 = lease.isV2
            activeTrackFps = lease.trackFps
            activeReconnectGen = lease.reconnectGen
            connected = false
            wsOpened = false
            hadFirstFrame = false
            currentStreamEpoch = -1
            activeCodecLabel = ""
            lastActivityMs = SystemClock.elapsedRealtime()
            lastMeta = null
            lastV2ConfigHeader = null
            lastV2Config = null
            lastKeyPayload = null
            lastKeyIsHevc = false
            lastKeyIsV2 = lease.isV2
            lastKeyHeader = null
            lastVps = null
            lastSps = null
            lastPps = null
            activeAttemptFailedLatch = attemptFailedLatch
            sView = stageView
            bView = sidebarView
        }
        frameCounter.set(0)
        prevWs?.cancel()
        // Keep last rendered visual frame during reconnect/step-down; only tear down codec state.
        sView?.beginAttempt(myAttemptId)
        bView?.beginAttempt(myAttemptId)

        val reqBuilder = ApiClient.attachClientHeaders(Request.Builder().url(lease.url))
        if (lease.token.isNotBlank()) {
            reqBuilder.addHeader("Authorization", "Bearer ${lease.token}")
        }
        if (lease.trackFps) {
            mainHandler.postDelayed(fpsRunnable, 1000L)
        }

        val attemptEnded = AtomicBoolean(false)
        val socket = SharedHttp.wsClient.newWebSocket(reqBuilder.build(), object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) {
                if (connGen != myGen) return
                synchronized(stateLock) {
                    if (connGen != myGen) return
                    wsOpened = true
                    lastActivityMs = SystemClock.elapsedRealtime()
                }
                mainHandler.post {
                    if (connGen != myGen) return@post
                    connectTimeoutRunnable?.let { mainHandler.removeCallbacks(it) }
                    connectTimeoutRunnable = null
                    activeView()?.deliverWsOpen(myAttemptId)
                    armFirstFrameWatchdog(myGen, myAttemptId, webSocket, attemptFailedLatch)
                    if (lease.isV2) {
                        startV2PingLoop(myGen, myAttemptId, webSocket, attemptFailedLatch)
                    }
                }
            }

            override fun onMessage(webSocket: WebSocket, text: String) {
                if (connGen != myGen) return
                synchronized(stateLock) {
                    if (connGen != myGen) return
                    lastActivityMs = SystemClock.elapsedRealtime()
                }
                runCatching {
                    val obj = JSONObject(text)
                    when (obj.optString("type").lowercase()) {
                        "meta" -> {
                            val w = obj.optInt("imageWidth", 1280)
                            val h = obj.optInt("imageHeight", 720)
                            val fps = obj.optInt("fps", 60).let { if (it > 0) it else 60 }
                            val meta = DesktopStreamMeta(
                                imageWidth = w.toDouble(),
                                imageHeight = h.toDouble(),
                                logicalX = obj.optDouble("logicalX", 0.0),
                                logicalY = obj.optDouble("logicalY", 0.0),
                                logicalWidth = obj.optDouble("logicalWidth", 1440.0),
                                logicalHeight = obj.optDouble("logicalHeight", 900.0),
                                preset = obj.optString("preset", ""),
                                bitrateKbps = obj.optInt("bitrateKbps", 0),
                            )
                            val view = synchronized(stateLock) {
                                if (connGen != myGen) return@runCatching
                                lastMeta = meta
                                activeViewLocked()
                            }
                            // Serialized onto decodeHandler inside H264NativeSurfaceView (no OkHttp vs mainHandler race!)
                            view?.applyMetaSerialized(myAttemptId, meta, fps)
                        }
                        "video_ready" -> {
                            val epoch = obj.optInt("streamEpoch", -1)
                            val fps = obj.optInt("fps", 30).let { if (it > 0) it else 30 }
                            val codecName = obj.optString("codec", "").uppercase()
                            val presetName = obj.optString("preset", "")
                            val bitrate = obj.optInt("bitrateKbps", 0)
                            val epochChanged = synchronized(stateLock) {
                                if (connGen != myGen) return@runCatching
                                if (codecName.isNotEmpty()) activeCodecLabel = codecName
                                lastMeta = lastMeta?.copy(
                                    preset = presetName.ifEmpty { lastMeta?.preset.orEmpty() },
                                    bitrateKbps = if (bitrate > 0) bitrate else lastMeta?.bitrateKbps ?: 0,
                                )
                                val changed = epoch >= 0 && currentStreamEpoch >= 0 && epoch != currentStreamEpoch
                                if (epoch >= 0) currentStreamEpoch = epoch
                                changed
                            }
                            activeView()?.updateStreamFpsSerialized(myAttemptId, fps)
                            if (epochChanged) {
                                mainHandler.post {
                                    if (connGen != myGen) return@post
                                    armFirstFrameWatchdog(myGen, myAttemptId, webSocket, attemptFailedLatch)
                                }
                            }
                        }
                        "video_qos" -> {
                            val fps = obj.optInt("fps", 0)
                            val presetName = obj.optString("preset", "")
                            val bitrate = obj.optInt("bitrateKbps", 0)
                            val updated = synchronized(stateLock) {
                                if (connGen != myGen) return@runCatching
                                val prev = lastMeta
                                if (prev != null) {
                                    prev.copy(
                                        preset = presetName.ifEmpty { prev.preset },
                                        bitrateKbps = if (bitrate > 0) bitrate else prev.bitrateKbps,
                                    ).also { lastMeta = it }
                                } else {
                                    null
                                }
                            }
                            if (fps > 0) {
                                activeView()?.updateStreamFpsSerialized(myAttemptId, fps)
                            }
                            if (updated != null) {
                                mainHandler.post {
                                    if (connGen != myGen) return@post
                                    activeView()?.deliverMeta(updated)
                                }
                            }
                        }
                        "target_state" -> {
                            val st = obj.optString("state", "").lowercase()
                            val code = obj.optString("code", "")
                            val errMsg = obj.optString("error", "")
                            when {
                                st == "permission_denied" || code == DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED -> {
                                    webSocket.cancel()
                                    emitAttemptError(
                                        myGen,
                                        myAttemptId,
                                        attemptFailedLatch,
                                        DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED,
                                        errMsg,
                                    )
                                }
                                st == "offline" || code == DesktopV2Protocol.ERR_TARGET_OFFLINE -> {
                                    webSocket.cancel()
                                    emitAttemptError(
                                        myGen,
                                        myAttemptId,
                                        attemptFailedLatch,
                                        DesktopV2Protocol.ERR_TARGET_OFFLINE,
                                        errMsg,
                                    )
                                }
                            }
                        }
                        "error" -> {
                            val code = obj.optString("code", "")
                            val msg = obj.optString("error", "stream error")
                            webSocket.cancel()
                            emitAttemptError(myGen, myAttemptId, attemptFailedLatch, code, msg)
                        }
                        "pong" -> Unit
                    }
                }
            }

            override fun onMessage(webSocket: WebSocket, bytes: ByteString) {
                if (connGen != myGen) return
                synchronized(stateLock) {
                    if (connGen != myGen) return
                    lastActivityMs = SystemClock.elapsedRealtime()
                }
                val raw = bytes.toByteArray()
                if (lease.isV2) {
                    handleV2BinaryMessage(myGen, myAttemptId, webSocket, attemptFailedLatch, raw)
                } else {
                    handleV1BinaryMessage(myGen, myAttemptId, raw)
                }
            }

            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                synchronized(stateLock) {
                    if (connGen != myGen) return
                    attemptEnded.set(true)
                    if (ws === webSocket) ws = null
                }
                emitAttemptError(myGen, myAttemptId, attemptFailedLatch, "", t.message ?: "connection failed")
            }

            override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                synchronized(stateLock) {
                    if (connGen != myGen) return
                    attemptEnded.set(true)
                    if (ws === webSocket) ws = null
                }
                // Surface both pre-frame AND post-frame disconnects to FSM (never leave Stage in infinite spinner!).
                emitAttemptError(myGen, myAttemptId, attemptFailedLatch, "", reason.ifBlank { "closed" })
            }
        })

        val stillCurrent = synchronized(stateLock) {
            if (connGen == myGen && !attemptEnded.get()) {
                ws = socket
                true
            } else {
                connGen == myGen
            }
        }
        if (!stillCurrent) {
            socket.cancel()
            return
        }

        // 5s WebSocket handshake connect timeout (docs/remote-desktop-v2.md §6.1)
        val connectTimeout = Runnable {
            val shouldFail = synchronized(stateLock) {
                connGen == myGen && !wsOpened
            }
            if (shouldFail) {
                socket.cancel()
                emitAttemptError(
                    myGen,
                    myAttemptId,
                    attemptFailedLatch,
                    DesktopV2Protocol.ERR_STREAM_TIMEOUT,
                    "connect timeout",
                )
            }
        }
        connectTimeoutRunnable = connectTimeout
        mainHandler.postDelayed(connectTimeout, DesktopV2Protocol.WS_CONNECT_TIMEOUT_MS)
    }

    private fun armFirstFrameWatchdog(
        myGen: Long,
        myAttemptId: Long,
        socket: WebSocket,
        attemptFailedLatch: AtomicBoolean,
    ) {
        firstFrameWatchdogRunnable?.let { mainHandler.removeCallbacks(it) }
        val task = Runnable {
            if (connGen != myGen) return@Runnable
            socket.cancel()
            emitAttemptError(
                myGen,
                myAttemptId,
                attemptFailedLatch,
                DesktopV2Protocol.ERR_STREAM_TIMEOUT,
                "first frame timeout",
            )
        }
        firstFrameWatchdogRunnable = task
        mainHandler.postDelayed(task, DesktopV2Protocol.FIRST_FRAME_WATCHDOG_MS)
    }

    private fun startV2PingLoop(
        myGen: Long,
        myAttemptId: Long,
        socket: WebSocket,
        attemptFailedLatch: AtomicBoolean,
    ) {
        pingRunnable?.let { mainHandler.removeCallbacks(it) }
        val task = object : Runnable {
            override fun run() {
                if (connGen != myGen) return
                val now = SystemClock.elapsedRealtime()
                val idleMs = synchronized(stateLock) {
                    if (connGen != myGen || ws !== socket) return
                    now - lastActivityMs
                }
                if (idleMs > DesktopV2Protocol.PONG_TIMEOUT_MS) {
                    socket.cancel()
                    emitAttemptError(
                        myGen,
                        myAttemptId,
                        attemptFailedLatch,
                        DesktopV2Protocol.ERR_STREAM_TIMEOUT,
                        "pong timeout",
                    )
                    return
                }
                socket.send(buildControlPingJson(System.currentTimeMillis()))
                mainHandler.postDelayed(this, DesktopV2Protocol.PING_INTERVAL_MS)
            }
        }
        pingRunnable = task
        mainHandler.postDelayed(task, DesktopV2Protocol.PING_INTERVAL_MS)
    }

    private fun handleV2BinaryMessage(
        myGen: Long,
        myAttemptId: Long,
        webSocket: WebSocket,
        attemptFailedLatch: AtomicBoolean,
        raw: ByteArray,
    ) {
        val header = DesktopV2Protocol.parseHeader(raw)
        if (header == null) {
            webSocket.cancel()
            emitAttemptError(
                myGen,
                myAttemptId,
                attemptFailedLatch,
                DesktopV2Protocol.ERR_DECODER_FAILED,
                "invalid v2 binary frame",
            )
            return
        }

        val view = synchronized(stateLock) {
            if (connGen != myGen) return
            val prevMeta = lastMeta
            header.toStreamMeta(
                preset = prevMeta?.preset.orEmpty(),
                bitrateKbps = prevMeta?.bitrateKbps ?: 0,
            )?.let { nextMeta ->
                lastMeta = nextMeta
            }
            if (header.streamEpoch != currentStreamEpoch) {
                currentStreamEpoch = header.streamEpoch
            }
            activeCodecLabel = when (header.codec) {
                DesktopV2Protocol.CODEC_HEVC -> "HEVC"
                DesktopV2Protocol.CODEC_H264 -> "H.264"
                DesktopV2Protocol.CODEC_JPEG -> "JPEG"
                else -> activeCodecLabel
            }
            activeViewLocked()
        }

        when (header.msgType) {
            DesktopV2Protocol.MSG_TYPE_CODEC_CONFIG -> {
                val cfg = DesktopV2Protocol.parseCodecConfig(
                    raw,
                    offset = DesktopV2Protocol.HEADER_SIZE,
                    length = header.payloadLen.toInt(),
                )
                if (cfg == null) {
                    webSocket.cancel()
                    emitAttemptError(
                        myGen,
                        myAttemptId,
                        attemptFailedLatch,
                        DesktopV2Protocol.ERR_DECODER_FAILED,
                        "invalid v2 codec config",
                    )
                    return
                }
                synchronized(stateLock) {
                    if (connGen != myGen) return
                    lastV2ConfigHeader = header
                    lastV2Config = cfg
                    lastKeyIsHevc = header.isHevc
                    lastKeyIsV2 = true
                }
                view?.enqueueV2CodecConfig(myAttemptId, header, cfg)
            }
            DesktopV2Protocol.MSG_TYPE_VIDEO_FRAME -> {
                if (header.isKey) {
                    synchronized(stateLock) {
                        if (connGen != myGen) return
                        lastKeyPayload = raw
                        lastKeyHeader = header
                        lastKeyIsHevc = header.isHevc
                        lastKeyIsV2 = true
                    }
                }
                view?.enqueueV2VideoFrame(
                    attemptId = myAttemptId,
                    header = header,
                    raw = raw,
                    payloadOffset = DesktopV2Protocol.HEADER_SIZE,
                    payloadLen = header.payloadLen.toInt(),
                    trackFrame = true,
                )
            }
            DesktopV2Protocol.MSG_TYPE_STILL_JPEG -> {
                view?.enqueueV2StillJpeg(
                    attemptId = myAttemptId,
                    header = header,
                    raw = raw,
                    payloadOffset = DesktopV2Protocol.HEADER_SIZE,
                    payloadLen = header.payloadLen.toInt(),
                )
            }
        }
    }

    private fun handleV1BinaryMessage(myGen: Long, myAttemptId: Long, raw: ByteArray) {
        if (raw.size < 2) return
        val kind = raw[0].toInt() and 0xFF
        if (kind != 0x02 && kind != 0x03 && kind != 0x04 && kind != 0x05) return
        val isKey = kind == 0x02 || kind == 0x04
        val isHevc = kind == 0x04 || kind == 0x05
        val payload = raw.copyOfRange(1, raw.size)
        if (isKey) {
            cacheV1KeyPacket(myGen, payload, isHevc)
        }
        val view = synchronized(stateLock) {
            if (connGen != myGen) return
            activeCodecLabel = if (isHevc) "HEVC" else "H.264"
            activeViewLocked()
        }
        view?.enqueueV1Packet(myAttemptId, payload, isKey = isKey, isHevc = isHevc, trackFrame = true)
    }

    internal fun notifyFrameRendered(attemptId: Long, isIdleHeartbeat: Boolean, codecLabel: String) {
        val snap = synchronized(stateLock) {
            if (activeAttemptId != attemptId) return
            if (!isIdleHeartbeat && activeTrackFps) {
                frameCounter.incrementAndGet()
            }
            val wasConnected = connected
            connected = true
            hadFirstFrame = true
            if (codecLabel.isNotEmpty()) activeCodecLabel = codecLabel
            Triple(activeViewLocked(), !wasConnected, activeCodecLabel)
        }
        mainHandler.post {
            val isCurrent = synchronized(stateLock) { activeAttemptId == attemptId }
            if (!isCurrent) return@post
            firstFrameWatchdogRunnable?.let { mainHandler.removeCallbacks(it) }
            firstFrameWatchdogRunnable = null
            val view = snap.first ?: activeView()
            if (snap.second) {
                view?.deliverStatus(true, frameCounter.get())
            }
            view?.deliverFrameRendered(attemptId, isIdleHeartbeat, snap.third)
        }
    }

    internal fun notifyDecoderError(attemptId: Long, message: String) {
        val snap = synchronized(stateLock) {
            if (activeAttemptId != attemptId) return
            val preFirst = !hadFirstFrame
            val latch = activeAttemptFailedLatch
            val sock = if (preFirst) ws else null
            Triple(preFirst, latch, sock)
        }
        if (snap.first) {
            // Single-fire latched failure before first frame -> clean tier step-down!
            if (!snap.second.compareAndSet(false, true)) return
            snap.third?.cancel()
            mainHandler.post {
                val isCurrent = synchronized(stateLock) { activeAttemptId == attemptId }
                if (!isCurrent) return@post
                cancelWatchdogs()
                val view = activeView()
                view?.deliverStatus(false, 0)
                view?.deliverStreamError(attemptId, DesktopV2Protocol.ERR_DECODER_FAILED, message, true)
            }
        } else {
            // During active streaming: report to FSM (3 consecutive fails -> Reconnecting) and request IDR.
            requestKeyframe()
            mainHandler.post {
                val isCurrent = synchronized(stateLock) { activeAttemptId == attemptId }
                if (!isCurrent) return@post
                activeView()?.deliverDecodeError(attemptId, message)
            }
        }
    }

    private fun emitAttemptError(
        myGen: Long,
        myAttemptId: Long,
        attemptFailedLatch: AtomicBoolean,
        code: String,
        msg: String,
    ) {
        if (!attemptFailedLatch.compareAndSet(false, true)) return
        val preFirstFrame = synchronized(stateLock) {
            if (connGen != myGen) return
            val pre = !hadFirstFrame
            connected = false
            pre
        }
        mainHandler.post {
            if (connGen != myGen) return@post
            cancelWatchdogs()
            val view = activeView()
            view?.deliverStatus(false, 0)
            view?.deliverStreamError(myAttemptId, code, msg, preFirstFrame)
        }
    }

    private fun cacheV1KeyPacket(myGen: Long, payload: ByteArray, isHevc: Boolean) {
        val nalus = splitAnnexBNalus(payload)
        var nextVps: ByteArray? = null
        var nextSps: ByteArray? = null
        var nextPps: ByteArray? = null
        for (n in nalus) {
            if (n.isEmpty()) continue
            if (isHevc) {
                when ((n[0].toInt() ushr 1) and 0x3F) {
                    32 -> nextVps = n
                    33 -> nextSps = n
                    34 -> nextPps = n
                }
            } else {
                when (n[0].toInt() and 0x1F) {
                    7 -> nextSps = n
                    8 -> nextPps = n
                }
            }
        }
        synchronized(stateLock) {
            if (connGen != myGen) return
            lastKeyPayload = payload
            lastKeyIsHevc = isHevc
            lastKeyIsV2 = false
            if (nextVps != null) lastVps = nextVps
            if (nextSps != null) lastSps = nextSps
            if (nextPps != null) lastPps = nextPps
        }
    }
}

class H264StreamController {
    internal var streamHub: DesktopStreamHub? = null

    fun sendInput(event: Map<String, Any?>) {
        streamHub?.sendInput(mapToJsonObject(event).toString())
    }

    fun requestKeyframe() {
        streamHub?.requestKeyframe()
    }
}

@Composable
fun H264SurfaceView(
    url: String,
    token: String,
    streamKey: String = url,
    preset: String = "auto",
    isV2: Boolean = false,
    attemptId: Long = 0L,
    active: Boolean = true,
    trackFps: Boolean = true,
    reconnectGen: Int = 0,
    owner: DesktopStreamOwner = DesktopStreamOwner.STAGE,
    streamHub: DesktopStreamHub? = null,
    controller: H264StreamController? = null,
    onWsOpen: (attemptId: Long) -> Unit = {},
    onFrameRendered: (attemptId: Long, isIdleHeartbeat: Boolean, activeCodec: String) -> Unit = { _, _, _ -> },
    onMeta: (DesktopStreamMeta) -> Unit = {},
    onStatus: (connected: Boolean, fps: Int) -> Unit = { _, _ -> },
    onStreamError: (attemptId: Long, code: String, error: String, preFirstFrame: Boolean) -> Unit = { _, _, _, _ -> },
    onDecodeError: (attemptId: Long, error: String) -> Unit = { _, _ -> },
    modifier: Modifier = Modifier,
) {
    val internalCtrl = remember { controller ?: H264StreamController() }
    val resolvedHub = remember(streamHub) { streamHub ?: DesktopStreamHub() }
    val ownHub = streamHub == null
    internalCtrl.streamHub = resolvedHub

    DisposableEffect(resolvedHub, owner) {
        onDispose {
            resolvedHub.releaseLease(owner, immediate = ownHub, clearFrames = ownHub)
            if (ownHub) {
                resolvedHub.stopNow(clearFrames = true)
            }
        }
    }

    AndroidView(
        modifier = modifier,
        factory = { ctx ->
            H264NativeSurfaceView(ctx, resolvedHub, owner).also { view ->
                view.onWsOpen = onWsOpen
                view.onFrameRendered = onFrameRendered
                view.onMeta = onMeta
                view.onStatus = onStatus
                view.onStreamError = onStreamError
                view.onDecodeError = onDecodeError
                view.updateConfig(streamKey, url, token, preset, isV2, attemptId, active, trackFps, reconnectGen)
            }
        },
        update = { view ->
            view.onWsOpen = onWsOpen
            view.onFrameRendered = onFrameRendered
            view.onMeta = onMeta
            view.onStatus = onStatus
            view.onStreamError = onStreamError
            view.onDecodeError = onDecodeError
            view.updateConfig(streamKey, url, token, preset, isV2, attemptId, active, trackFps, reconnectGen)
        },
    )
}

internal class H264NativeSurfaceView(
    context: Context,
    private val hub: DesktopStreamHub,
    private val owner: DesktopStreamOwner,
) : FrameLayout(context), TextureView.SurfaceTextureListener {
    private data class QueuedFrame(
        val attemptId: Long,
        val data: ByteArray,
        val offset: Int,
        val length: Int,
        val isKey: Boolean,
        val isHevc: Boolean,
        val isLengthPrefixed: Boolean,
        val isIdleHeartbeat: Boolean,
        val ptsUs: Long,
        val trackFrame: Boolean,
    )

    var onWsOpen: ((Long) -> Unit)? = null
    var onFrameRendered: ((Long, Boolean, String) -> Unit)? = null
    var onMeta: ((DesktopStreamMeta) -> Unit)? = null
    var onStatus: ((Boolean, Int) -> Unit)? = null
    var onStreamError: ((Long, String, String, Boolean) -> Unit)? = null
    var onDecodeError: ((Long, String) -> Unit)? = null

    private val textureView = TextureView(context)
    private val jpegImageView = ImageView(context).apply {
        scaleType = ImageView.ScaleType.FIT_CENTER
        visibility = View.GONE
    }
    private val mainHandler = Handler(Looper.getMainLooper())

    private val threadLock = Any()
    private var decodeThread: HandlerThread? = null
    private var decodeHandler: Handler? = null

    // All fields below are strictly accessed ONLY on decodeHandler (single-threaded serialization!)
    private var surface: Surface? = null
    private var codec: MediaCodec? = null
    private var codecAttemptId: Long = -1L
    private var activeAttemptId: Long = 0L
    private val availableInputIndices = ArrayDeque<Int>()
    private val pendingFrames = ArrayDeque<QueuedFrame>()
    private val idlePtsSet = HashSet<Long>()
    private var pendingV2ConfigHeader: DesktopV2FrameHeader? = null
    private var pendingV2Config: DesktopV2CodecConfig? = null
    private var pendingKeyFrame: QueuedFrame? = null

    private var vps: ByteArray? = null
    private var sps: ByteArray? = null
    private var pps: ByteArray? = null
    private var csd0Override: ByteArray? = null
    private var csd1Override: ByteArray? = null
    private var configuredCodec: String = ""
    private var configuredCsd0: ByteArray? = null
    private var configuredCsd1: ByteArray? = null
    private var configuredW = 0
    private var configuredH = 0
    private var configuredMaxInputSize = 0
    private var needKeyframe = true
    private var decodeVideoW = 0
    private var decodeVideoH = 0
    private var showingStillJpeg = false
    private var streamFps = 30
    private var syntheticPtsUs = 0L

    // UI-thread only fields
    private var uiVideoW = 0
    private var uiVideoH = 0
    private var streamKey: String = ""
    private var url: String = ""
    private var token: String = ""
    private var preset: String = "auto"
    private var isV2: Boolean = false
    private var attemptId: Long = 0L
    private var active: Boolean = false
    private var trackFps: Boolean = true
    private var reconnectGen: Int = 0
    private var lastReportedConnected: Boolean? = null
    private var lastReportedFps: Int = -1

    init {
        textureView.surfaceTextureListener = this
        addView(textureView, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
        addView(jpegImageView, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
        ensureDecodeHandler()
        hub.attachView(owner, this)
    }

    private fun ensureDecodeHandler(): Handler = synchronized(threadLock) {
        val existing = decodeHandler
        val thread = decodeThread
        if (existing != null && thread != null && thread.isAlive) {
            return@synchronized existing
        }
        val nextThread = HandlerThread("pebble-video-decode").apply { start() }
        val nextHandler = Handler(nextThread.looper)
        decodeThread = nextThread
        decodeHandler = nextHandler
        nextHandler
    }

    private fun postDecode(block: () -> Unit) {
        val h = ensureDecodeHandler()
        h.post(block)
    }

    fun deliverWsOpen(openAttemptId: Long) {
        onWsOpen?.invoke(openAttemptId)
    }

    fun deliverFrameRendered(frameAttemptId: Long, isIdleHeartbeat: Boolean, activeCodec: String) {
        onFrameRendered?.invoke(frameAttemptId, isIdleHeartbeat, activeCodec)
    }

    fun deliverStatus(connected: Boolean, fps: Int) {
        if (lastReportedConnected == connected && lastReportedFps == fps) return
        lastReportedConnected = connected
        lastReportedFps = fps
        onStatus?.invoke(connected, fps)
    }

    fun deliverMeta(meta: DesktopStreamMeta) {
        uiVideoW = meta.imageWidth.toInt()
        uiVideoH = meta.imageHeight.toInt()
        updateTextureTransform()
        onMeta?.invoke(meta)
    }

    fun deliverStreamError(errAttemptId: Long, code: String, msg: String, preFirstFrame: Boolean) {
        onStreamError?.invoke(errAttemptId, code, msg, preFirstFrame)
    }

    fun deliverDecodeError(errAttemptId: Long, msg: String) {
        onDecodeError?.invoke(errAttemptId, msg)
    }

    fun beginAttempt(nextAttemptId: Long) {
        postDecode {
            activeAttemptId = nextAttemptId
            resetDecoderOnDecodeThread()
        }
    }

    fun markNeedKeyframe() {
        postDecode {
            needKeyframe = true
            pendingFrames.clear()
        }
    }

    fun applyMetaSerialized(metaAttemptId: Long, meta: DesktopStreamMeta, fps: Int) {
        postDecode {
            if (metaAttemptId != activeAttemptId) return@postDecode
            streamFps = if (fps > 0) fps else 30
            decodeVideoW = meta.imageWidth.toInt()
            decodeVideoH = meta.imageHeight.toInt()
            if (configuredW > 0 && configuredH > 0 && (configuredW != decodeVideoW || configuredH != decodeVideoH)) {
                needKeyframe = true
            }
            mainHandler.post { deliverMeta(meta) }
        }
    }

    fun updateStreamFpsSerialized(fpsAttemptId: Long, fps: Int) {
        postDecode {
            if (fpsAttemptId != activeAttemptId) return@postDecode
            if (fps > 0) streamFps = fps
        }
    }

    fun seedV1ParameterSets(seedAttemptId: Long, initVps: ByteArray?, initSps: ByteArray?, initPps: ByteArray?) {
        postDecode {
            if (seedAttemptId != activeAttemptId) return@postDecode
            if (initVps != null) vps = initVps
            if (initSps != null) sps = initSps
            if (initPps != null) pps = initPps
        }
    }

    fun enqueueV2CodecConfig(cfgAttemptId: Long, header: DesktopV2FrameHeader, config: DesktopV2CodecConfig) {
        postDecode {
            if (cfgAttemptId != activeAttemptId) return@postDecode
            val isHevc = header.isHevc
            val csd = DesktopV2Protocol.buildMediaCodecCsd(config, isHevc = isHevc)
            if (csd == null) {
                hub.notifyDecoderError(cfgAttemptId, "missing parameter sets in CodecConfig")
                return@postDecode
            }
            decodeVideoW = if (header.width > 0) header.width else 1280
            decodeVideoH = if (header.height > 0) header.height else 720
            csd0Override = csd.first
            csd1Override = csd.second
            vps = config.vps
            sps = config.sps
            pps = config.pps
            pendingV2ConfigHeader = header
            pendingV2Config = config

            header.toStreamMeta()?.let { meta ->
                mainHandler.post { deliverMeta(meta) }
            }

            // If decoder was already running with incompatible params, tear down now before next IDR.
            val targetCodec = if (isHevc) "hevc" else "h264"
            if (codec != null && (
                    configuredCodec != targetCodec ||
                        configuredW != decodeVideoW ||
                        configuredH != decodeVideoH ||
                        !csd.first.contentEquals(configuredCsd0) ||
                        !nullableBytesEqual(csd.second, configuredCsd1)
                    )
            ) {
                releaseCodecOnlyOnDecodeThread()
                needKeyframe = true
            }
        }
    }

    fun enqueueV2VideoFrame(
        attemptId: Long,
        header: DesktopV2FrameHeader,
        raw: ByteArray,
        payloadOffset: Int,
        payloadLen: Int,
        trackFrame: Boolean,
    ) {
        postDecode {
            if (attemptId != activeAttemptId) return@postDecode
            if (header.width > 0 && header.height > 0) {
                decodeVideoW = header.width
                decodeVideoH = header.height
            }
            val frame = QueuedFrame(
                attemptId = attemptId,
                data = raw,
                offset = payloadOffset,
                length = payloadLen,
                isKey = header.isKey,
                isHevc = header.isHevc,
                isLengthPrefixed = true,
                isIdleHeartbeat = header.isIdleHeartbeat,
                ptsUs = if (header.ptsUs > 0L) header.ptsUs else nextSyntheticPtsUs(),
                trackFrame = trackFrame,
            )
            if (frame.isKey) {
                pendingKeyFrame = frame
            }
            handleVideoFrameOnDecodeThread(frame)
        }
    }

    fun enqueueV2StillJpeg(
        attemptId: Long,
        header: DesktopV2FrameHeader,
        raw: ByteArray,
        payloadOffset: Int,
        payloadLen: Int,
    ) {
        postDecode {
            if (attemptId != activeAttemptId) return@postDecode
            val bmp: Bitmap? = runCatching {
                BitmapFactory.decodeByteArray(raw, payloadOffset, payloadLen)
            }.getOrNull()
            if (bmp == null) {
                hub.notifyDecoderError(attemptId, "failed to decode StillJPEG frame")
                return@postDecode
            }
            decodeVideoW = if (header.width > 0) header.width else bmp.width
            decodeVideoH = if (header.height > 0) header.height else bmp.height
            val meta = header.toStreamMeta() ?: DesktopStreamMeta(
                imageWidth = bmp.width.toDouble(),
                imageHeight = bmp.height.toDouble(),
                logicalX = header.logicalX.toDouble(),
                logicalY = header.logicalY.toDouble(),
                logicalWidth = (if (header.logicalW > 0) header.logicalW else bmp.width).toDouble(),
                logicalHeight = (if (header.logicalH > 0) header.logicalH else bmp.height).toDouble(),
            )
            showingStillJpeg = true
            mainHandler.post {
                jpegImageView.setImageBitmap(bmp)
                if (jpegImageView.visibility != View.VISIBLE) {
                    jpegImageView.visibility = View.VISIBLE
                }
                deliverMeta(meta)
            }
            hub.notifyFrameRendered(attemptId, header.isIdleHeartbeat, "JPEG")
        }
    }

    fun enqueueV1Packet(
        attemptId: Long,
        data: ByteArray,
        isKey: Boolean,
        isHevc: Boolean,
        trackFrame: Boolean,
    ) {
        postDecode {
            if (attemptId != activeAttemptId) return@postDecode
            if (trackFrame && needKeyframe && !isKey) return@postDecode
            val nalus = splitAnnexBNalus(data)
            if (nalus.isEmpty()) return@postDecode
            for (n in nalus) {
                if (n.isEmpty()) continue
                if (isHevc) {
                    when ((n[0].toInt() ushr 1) and 0x3F) {
                        32 -> vps = n
                        33 -> sps = n
                        34 -> pps = n
                    }
                } else {
                    when (n[0].toInt() and 0x1F) {
                        7 -> sps = n
                        8 -> pps = n
                    }
                }
            }
            csd0Override = null
            csd1Override = null
            val frame = QueuedFrame(
                attemptId = attemptId,
                data = data,
                offset = 0,
                length = data.size,
                isKey = isKey,
                isHevc = isHevc,
                isLengthPrefixed = false,
                isIdleHeartbeat = false,
                ptsUs = nextSyntheticPtsUs(),
                trackFrame = trackFrame,
            )
            if (isKey) {
                pendingKeyFrame = frame
            }
            handleVideoFrameOnDecodeThread(frame)
        }
    }

    fun updateConfig(
        nextKey: String,
        nextUrl: String,
        nextToken: String,
        nextPreset: String,
        nextIsV2: Boolean,
        nextAttemptId: Long,
        nextActive: Boolean,
        nextTrackFps: Boolean = true,
        nextReconnectGen: Int = 0,
    ) {
        streamKey = nextKey
        url = nextUrl
        token = nextToken
        preset = nextPreset.ifBlank { "auto" }
        isV2 = nextIsV2
        attemptId = nextAttemptId
        active = nextActive
        trackFps = nextTrackFps
        reconnectGen = nextReconnectGen
        hub.updateLease(
            owner = owner,
            streamKey = streamKey,
            url = url,
            token = token,
            preset = preset,
            isV2 = isV2,
            attemptId = attemptId,
            active = active,
            trackFps = trackFps,
            reconnectGen = reconnectGen,
        )
    }

    fun resetDecoder(clearStillFrame: Boolean = false) {
        postDecode {
            resetDecoderOnDecodeThread()
            if (clearStillFrame) showingStillJpeg = false
        }
        if (clearStillFrame) {
            mainHandler.post {
                jpegImageView.setImageDrawable(null)
                jpegImageView.visibility = View.GONE
            }
        }
    }

    private fun nextSyntheticPtsUs(): Long {
        syntheticPtsUs += 1_000_000L / maxOf(1, streamFps)
        return syntheticPtsUs
    }

    private fun releaseCodecOnlyOnDecodeThread() {
        runCatching { codec?.stop() }
        runCatching { codec?.release() }
        codec = null
        codecAttemptId = -1L
        availableInputIndices.clear()
        pendingFrames.clear()
        idlePtsSet.clear()
        configuredCodec = ""
        configuredCsd0 = null
        configuredCsd1 = null
        configuredW = 0
        configuredH = 0
        configuredMaxInputSize = 0
    }

    private fun resetDecoderOnDecodeThread() {
        releaseCodecOnlyOnDecodeThread()
        vps = null
        sps = null
        pps = null
        csd0Override = null
        csd1Override = null
        pendingV2ConfigHeader = null
        pendingV2Config = null
        pendingKeyFrame = null
        needKeyframe = true
    }

    private fun resolveCsdOnDecodeThread(isHevc: Boolean): Pair<ByteArray, ByteArray?>? {
        val c0 = csd0Override
        if (c0 != null) return c0 to csd1Override
        val curSps = sps ?: return null
        val curPps = pps ?: return null
        val sc = byteArrayOf(0, 0, 0, 1)
        return if (isHevc) {
            val curVps = vps ?: return null
            (sc + curVps + sc + curSps + sc + curPps) to null
        } else {
            (sc + curSps) to (sc + curPps)
        }
    }

    private fun handleVideoFrameOnDecodeThread(frame: QueuedFrame) {
        if (frame.attemptId != activeAttemptId) return
        if (frame.trackFrame && needKeyframe && !frame.isKey) return
        val surf = surface ?: return // pendingKeyFrame is retained and replayed onSurfaceTextureAvailable!

        val w = if (decodeVideoW > 0) decodeVideoW else 1280
        val h = if (decodeVideoH > 0) decodeVideoH else 720
        val targetCodec = if (frame.isHevc) "hevc" else "h264"
        val csd = resolveCsdOnDecodeThread(frame.isHevc)

        val needsReconfigure = frame.isKey && csd != null && (
            codec == null ||
                codecAttemptId != frame.attemptId ||
                configuredCodec != targetCodec ||
                configuredW != w ||
                configuredH != h ||
                frame.length > configuredMaxInputSize ||
                !csd.first.contentEquals(configuredCsd0) ||
                !nullableBytesEqual(csd.second, configuredCsd1)
            )

        if (needsReconfigure && codec != null) {
            releaseCodecOnlyOnDecodeThread()
        }

        if (codec == null) {
            val initCsd = csd ?: return
            if (!configureAsyncCodecOnDecodeThread(frame.attemptId, frame.isHevc, w, h, frame.length, initCsd, surf)) {
                return
            }
        }

        if (frame.isKey) {
            // Drop stale queued deltas behind a fresh keyframe to minimize latency & avoid decode corruption.
            pendingFrames.clear()
        } else if (pendingFrames.size >= 4) {
            // Queue backed up: drop deltas and wait for next IDR.
            pendingFrames.clear()
            needKeyframe = true
            hub.requestKeyframe()
            return
        }

        pendingFrames.addLast(frame)
        drainPendingInputsOnDecodeThread()
    }

    private fun configureAsyncCodecOnDecodeThread(
        cfgAttemptId: Long,
        isHevc: Boolean,
        w: Int,
        h: Int,
        packetSize: Int,
        csd: Pair<ByteArray, ByteArray?>,
        surf: Surface,
    ): Boolean {
        val handler = ensureDecodeHandler()
        var createdCodec: MediaCodec? = null
        return try {
            val mime = if (isHevc) MediaFormat.MIMETYPE_VIDEO_HEVC else MediaFormat.MIMETYPE_VIDEO_AVC
            val format = MediaFormat.createVideoFormat(mime, w, h)
            val maxInputSize = computeH264MaxInputSize(w, h, packetSize)
            format.setInteger(MediaFormat.KEY_MAX_INPUT_SIZE, maxInputSize)
            format.setByteBuffer("csd-0", ByteBuffer.wrap(csd.first))
            csd.second?.let { csd1 ->
                format.setByteBuffer("csd-1", ByteBuffer.wrap(csd1))
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                format.setInteger(MediaFormat.KEY_LOW_LATENCY, 1)
            }
            val mc = MediaCodec.createDecoderByType(mime)
            createdCodec = mc
            val codecLabel = if (isHevc) "HEVC" else "H.264"
            mc.setCallback(
                object : MediaCodec.Callback() {
                    override fun onInputBufferAvailable(mcRef: MediaCodec, index: Int) {
                        if (mcRef !== codec || cfgAttemptId != activeAttemptId) return
                        availableInputIndices.addLast(index)
                        drainPendingInputsOnDecodeThread()
                    }

                    override fun onOutputBufferAvailable(
                        mcRef: MediaCodec,
                        index: Int,
                        info: MediaCodec.BufferInfo,
                    ) {
                        if (mcRef !== codec || cfgAttemptId != activeAttemptId) {
                            runCatching { mcRef.releaseOutputBuffer(index, false) }
                            return
                        }
                        val isIdle = idlePtsSet.remove(info.presentationTimeUs)
                        runCatching { mcRef.releaseOutputBuffer(index, true) }
                            .onFailure { err ->
                                releaseCodecOnlyOnDecodeThread()
                                needKeyframe = true
                                hub.notifyDecoderError(cfgAttemptId, err.message ?: "releaseOutputBuffer failed")
                                return
                            }
                        if (showingStillJpeg) {
                            showingStillJpeg = false
                            mainHandler.post {
                                jpegImageView.visibility = View.GONE
                                jpegImageView.setImageDrawable(null)
                            }
                        }
                        hub.notifyFrameRendered(cfgAttemptId, isIdleHeartbeat = isIdle, codecLabel = codecLabel)
                    }

                    override fun onError(mcRef: MediaCodec, e: MediaCodec.CodecException) {
                        if (mcRef !== codec || cfgAttemptId != activeAttemptId) return
                        releaseCodecOnlyOnDecodeThread()
                        needKeyframe = true
                        hub.notifyDecoderError(cfgAttemptId, e.diagnosticInfo.ifBlank { e.message ?: "MediaCodec error" })
                    }

                    override fun onOutputFormatChanged(mcRef: MediaCodec, outFormat: MediaFormat) {
                        if (mcRef !== codec || cfgAttemptId != activeAttemptId) return
                        val outW = runCatching {
                            if (outFormat.containsKey("crop-right") && outFormat.containsKey("crop-left")) {
                                outFormat.getInteger("crop-right") - outFormat.getInteger("crop-left") + 1
                            } else {
                                outFormat.getInteger(MediaFormat.KEY_WIDTH)
                            }
                        }.getOrDefault(0)
                        val outH = runCatching {
                            if (outFormat.containsKey("crop-bottom") && outFormat.containsKey("crop-top")) {
                                outFormat.getInteger("crop-bottom") - outFormat.getInteger("crop-top") + 1
                            } else {
                                outFormat.getInteger(MediaFormat.KEY_HEIGHT)
                            }
                        }.getOrDefault(0)
                        if (outW > 0 && outH > 0) {
                            decodeVideoW = outW
                            decodeVideoH = outH
                            mainHandler.post {
                                uiVideoW = outW
                                uiVideoH = outH
                                updateTextureTransform()
                            }
                        }
                    }
                },
                handler,
            )
            mc.configure(format, surf, null, 0)
            mc.start()
            codec = mc
            codecAttemptId = cfgAttemptId
            createdCodec = null
            configuredCodec = if (isHevc) "hevc" else "h264"
            configuredCsd0 = csd.first.copyOf()
            configuredCsd1 = csd.second?.copyOf()
            configuredW = w
            configuredH = h
            configuredMaxInputSize = maxInputSize
            true
        } catch (e: Exception) {
            runCatching { createdCodec?.release() }
            releaseCodecOnlyOnDecodeThread()
            needKeyframe = true
            hub.notifyDecoderError(cfgAttemptId, e.message ?: "codec configure failed")
            false
        }
    }

    private fun drainPendingInputsOnDecodeThread() {
        val mc = codec ?: return
        while (availableInputIndices.isNotEmpty() && pendingFrames.isNotEmpty()) {
            val inIdx = availableInputIndices.removeFirst()
            val frame = pendingFrames.removeFirst()
            if (frame.attemptId != activeAttemptId) {
                availableInputIndices.addFirst(inIdx)
                continue
            }
            try {
                val buf = mc.getInputBuffer(inIdx)
                if (buf == null || frame.length > buf.capacity()) {
                    releaseCodecOnlyOnDecodeThread()
                    needKeyframe = true
                    hub.notifyDecoderError(frame.attemptId, "MediaCodec input buffer too small")
                    return
                }
                buf.clear()
                val written = if (frame.isLengthPrefixed) {
                    DesktopV2Protocol.writeLengthPrefixedAsAnnexB(frame.data, frame.offset, frame.length, buf)
                } else {
                    buf.put(frame.data, frame.offset, frame.length)
                    frame.length
                }
                if (written <= 0) {
                    releaseCodecOnlyOnDecodeThread()
                    needKeyframe = true
                    hub.notifyDecoderError(frame.attemptId, "invalid AVCC/HVCC frame payload")
                    return
                }
                if (frame.isIdleHeartbeat) {
                    if (idlePtsSet.size > 32) idlePtsSet.clear()
                    idlePtsSet.add(frame.ptsUs)
                }
                val flags = if (frame.isKey) MediaCodec.BUFFER_FLAG_KEY_FRAME else 0
                mc.queueInputBuffer(inIdx, 0, written, frame.ptsUs, flags)
                if (frame.isKey) {
                    needKeyframe = false
                }
            } catch (e: Exception) {
                releaseCodecOnlyOnDecodeThread()
                needKeyframe = true
                hub.notifyDecoderError(frame.attemptId, e.message ?: "queueInputBuffer failed")
                return
            }
        }
    }

    override fun onSurfaceTextureAvailable(st: SurfaceTexture, width: Int, height: Int) {
        val newSurface = Surface(st)
        updateTextureTransform(width, height)
        postDecode {
            surface?.release()
            surface = newSurface
            val replay = pendingKeyFrame
            if (replay != null && replay.attemptId == activeAttemptId) {
                handleVideoFrameOnDecodeThread(replay)
            }
        }
        hub.attachView(owner, this)
        hub.updateLease(
            owner = owner,
            streamKey = streamKey,
            url = url,
            token = token,
            preset = preset,
            isV2 = isV2,
            attemptId = attemptId,
            active = active,
            trackFps = trackFps,
            reconnectGen = reconnectGen,
        )
    }

    override fun onSurfaceTextureSizeChanged(st: SurfaceTexture, width: Int, height: Int) {
        updateTextureTransform(width, height)
    }

    override fun onSurfaceTextureDestroyed(st: SurfaceTexture): Boolean {
        hub.detachView(owner, this)
        // Synchronously detach codec & surface on decodeHandler before Android destroys SurfaceTexture.
        // decodeHandler never blocks on main thread so this latch completes in <1ms with zero deadlock risk.
        val latch = CountDownLatch(1)
        val posted = runCatching {
            val h = synchronized(threadLock) { decodeHandler }
            if (h != null) {
                h.post {
                    releaseCodecOnlyOnDecodeThread()
                    surface?.release()
                    surface = null
                    latch.countDown()
                }
            } else {
                false
            }
        }.getOrDefault(false)
        if (posted) {
            runCatching { latch.await(500L, TimeUnit.MILLISECONDS) }
        }
        return true
    }

    override fun onSurfaceTextureUpdated(st: SurfaceTexture) = Unit

    override fun onAttachedToWindow() {
        super.onAttachedToWindow()
        ensureDecodeHandler()
        hub.attachView(owner, this)
    }

    override fun onDetachedFromWindow() {
        hub.detachView(owner, this)
        val latch = CountDownLatch(1)
        val threadToQuit: HandlerThread?
        val handlerToStop: Handler?
        synchronized(threadLock) {
            threadToQuit = decodeThread
            handlerToStop = decodeHandler
            decodeThread = null
            decodeHandler = null
        }
        if (handlerToStop != null && threadToQuit != null && threadToQuit.isAlive) {
            handlerToStop.post {
                resetDecoderOnDecodeThread()
                surface?.release()
                surface = null
                latch.countDown()
            }
            runCatching { latch.await(500L, TimeUnit.MILLISECONDS) }
            runCatching { threadToQuit.quitSafely() }
        }
        super.onDetachedFromWindow()
    }

    private fun updateTextureTransform(viewW: Int = textureView.width, viewH: Int = textureView.height) {
        if (viewW <= 0 || viewH <= 0 || uiVideoW <= 0 || uiVideoH <= 0) return
        val scale = minOf(viewW.toFloat() / uiVideoW.toFloat(), viewH.toFloat() / uiVideoH.toFloat())
        val sx = (uiVideoW * scale) / viewW.toFloat()
        val sy = (uiVideoH * scale) / viewH.toFloat()
        val m = Matrix()
        m.setScale(sx, sy, viewW / 2f, viewH / 2f)
        textureView.setTransform(m)
    }
}

private fun nullableBytesEqual(a: ByteArray?, b: ByteArray?): Boolean =
    when {
        a == null && b == null -> true
        a != null && b != null -> a.contentEquals(b)
        else -> false
    }

internal fun computeH264MaxInputSize(width: Int, height: Int, packetSize: Int): Int {
    val safeW = maxOf(width, 1).toLong()
    val safeH = maxOf(height, 1).toLong()
    val pixelEstimate = safeW * safeH
    val packetEstimate = maxOf(packetSize, 0).toLong() * 2L
    val floorBytes = 1024L * 1024L
    val capBytes = 16L * 1024L * 1024L
    val requested = maxOf(pixelEstimate, packetEstimate, floorBytes)
    return minOf(maxOf(requested, packetSize.toLong()), capBytes).toInt()
}

private fun splitAnnexBNalus(data: ByteArray): List<ByteArray> {
    val out = ArrayList<ByteArray>()
    var i = 0
    var start = -1
    while (i < data.size) {
        val scLen = when {
            i + 3 < data.size && data[i] == 0.toByte() && data[i + 1] == 0.toByte() &&
                data[i + 2] == 0.toByte() && data[i + 3] == 1.toByte() -> 4
            i + 2 < data.size && data[i] == 0.toByte() && data[i + 1] == 0.toByte() &&
                data[i + 2] == 1.toByte() -> 3
            else -> 0
        }
        if (scLen > 0) {
            if (start in 0 until i) out.add(data.copyOfRange(start, i))
            i += scLen
            start = i
        } else {
            i++
        }
    }
    if (start in 0 until data.size) out.add(data.copyOfRange(start, data.size))
    return out
}
