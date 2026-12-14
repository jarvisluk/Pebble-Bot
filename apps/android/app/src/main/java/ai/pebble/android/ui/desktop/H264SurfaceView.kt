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
import android.util.Log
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
import java.util.concurrent.atomic.AtomicLong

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

private const val DESKTOP_LOG_TAG = "PebbleDesktop"
private const val CELLULAR_CONNECT_TIMEOUT_MS = 10_000L
private const val CELLULAR_FIRST_FRAME_WATCHDOG_MS = 8_000L
private const val MAX_PENDING_DECODE_FRAMES = 8

private val cachedDeviceHevcSupport: Boolean by lazy {
    runCatching {
        val list = MediaCodecList(MediaCodecList.REGULAR_CODECS)
        list.codecInfos.any { info ->
            !info.isEncoder && info.supportedTypes.any { it.equals(MediaFormat.MIMETYPE_VIDEO_HEVC, ignoreCase = true) }
        }
    }.getOrDefault(false)
}

private fun selectPreferredHardwareDecoderName(mime: String): String? = runCatching {
    val list = MediaCodecList(MediaCodecList.REGULAR_CODECS)
    var fallback: String? = null
    for (info in list.codecInfos) {
        if (info.isEncoder) continue
        if (!info.supportedTypes.any { it.equals(mime, ignoreCase = true) }) continue
        val isHw = if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
            info.isHardwareAccelerated && !info.isSoftwareOnly
        } else {
            val lower = info.name.lowercase()
            !lower.startsWith("omx.google.") && !lower.startsWith("c2.android.")
        }
        if (isHw) return@runCatching info.name
        if (fallback == null) fallback = info.name
    }
    fallback
}.getOrNull()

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
    private val bytesCounter = AtomicLong(0L)
    private val droppedFramesCounter = AtomicInteger(0)
    private val queueDepthGauge = AtomicInteger(0)
    private val qosStatsLock = Any()
    private var lastRttMs: Double = 0.0
    private var decodeMsSum: Double = 0.0
    private var decodeMsCount: Int = 0
    private var activeIsCellular: Boolean = false
    private var legacyCellularLowApplied: Boolean = false
    private var statsLogTick: Int = 0
    private var lastViewportSentW: Int = 0
    private var lastViewportSentH: Int = 0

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

    internal fun recordDecodeSample(decodeMs: Double) {
        if (decodeMs < 0.0 || decodeMs > 10_000.0) return
        synchronized(qosStatsLock) {
            decodeMsSum += decodeMs
            decodeMsCount += 1
        }
    }

    internal fun recordDroppedFrames(count: Int = 1) {
        if (count > 0) droppedFramesCounter.addAndGet(count)
    }

    internal fun updateQueueDepth(depth: Int) {
        queueDepthGauge.set(depth.coerceAtLeast(0))
    }

    internal fun updateViewportSize(width: Int, height: Int) {
        if (width <= 0 || height <= 0) return
        val sock: WebSocket?
        val presetToSend: String
        val capW: Int
        val capH: Int
        synchronized(stateLock) {
            if (!activeIsV2 || !wsOpened || activePreset != "auto") return
            val clampedW = if (activeIsCellular) minOf(width, 1920) else minOf(width, 2560)
            val clampedH = if (activeIsCellular) minOf(height, 1080) else minOf(height, 1600)
            val dw = kotlin.math.abs(clampedW - lastViewportSentW)
            val dh = kotlin.math.abs(clampedH - lastViewportSentH)
            if (lastViewportSentW > 0 && dw < 120 && dh < 120) return
            lastViewportSentW = clampedW
            lastViewportSentH = clampedH
            capW = clampedW
            capH = clampedH
            presetToSend = if (legacyCellularLowApplied) "medium" else activePreset
            sock = ws
        }
        sock?.send(
            JSONObject()
                .put("type", "profile")
                .put("preset", presetToSend)
                .put("maxWidth", capW)
                .put("maxHeight", capH)
                .toString(),
        )
    }

    private val fpsRunnable = object : Runnable {
        override fun run() {
            val fps = frameCounter.getAndSet(0)
            val bytes = bytesCounter.getAndSet(0L)
            val liveBitrateKbps = ((bytes * 8L + 500L) / 1000L).toInt()
            val dropped = droppedFramesCounter.getAndSet(0)
            val qDepth = queueDepthGauge.get()
            val rtt: Double
            val avgDecodeMs: Double
            synchronized(qosStatsLock) {
                rtt = lastRttMs
                avgDecodeMs = if (decodeMsCount > 0) {
                    kotlin.math.round((decodeMsSum / decodeMsCount) * 10.0) / 10.0
                } else {
                    0.0
                }
                decodeMsSum = 0.0
                decodeMsCount = 0
            }
            var feedbackSock: WebSocket? = null
            var shouldTrack = false
            var viewToDeliver: H264NativeSurfaceView? = null
            var isConn = false
            var logStats = false
            var logPreset = ""
            var logBitrate = 0
            var logCodec = ""
            synchronized(stateLock) {
                if (ws != null) {
                    shouldTrack = activeTrackFps || activeIsV2
                    viewToDeliver = activeViewLocked()
                    isConn = connected
                    if (activeIsV2 && hadFirstFrame) {
                        feedbackSock = ws
                        statsLogTick += 1
                        if (statsLogTick >= 5) {
                            statsLogTick = 0
                            logStats = true
                            logPreset = lastMeta?.preset.orEmpty()
                            logBitrate = lastMeta?.bitrateKbps ?: 0
                            logCodec = activeCodecLabel
                        }
                    }
                }
            }
            if (logStats) {
                Log.i(
                    DESKTOP_LOG_TAG,
                    "stats fps=$fps rtt=${rtt.toInt()}ms decode=${avgDecodeMs}ms dropped=$dropped q=$qDepth codec=$logCodec preset=$logPreset bitrate=${logBitrate}kbps",
                )
            }
            feedbackSock?.send(
                JSONObject()
                    .put("type", "qos_feedback")
                    .put("rttMs", rtt)
                    .put("decodeMs", avgDecodeMs)
                    .put("decodedFps", fps)
                    .put("droppedFrames", dropped)
                    .put("queueDepth", qDepth)
                    .toString(),
            )
            if (shouldTrack) {
                if (activeTrackFps) {
                    viewToDeliver?.deliverStatus(isConn, fps, liveBitrateKbps)
                }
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
        bytesCounter.set(0L)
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
            activeIsCellular = false
            legacyCellularLowApplied = false
            statsLogTick = 0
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
            mainHandler.post { view.deliverStatus(true, 0, 0) }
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
                    legacyCellularLowApplied = false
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
                bytesCounter.set(0L)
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
        bytesCounter.set(0L)
        val myGen: Long
        val myAttemptId = lease.attemptId
        val attemptFailedLatch = AtomicBoolean(false)
        val prevWs: WebSocket?
        val sView: H264NativeSurfaceView?
        val bView: H264NativeSurfaceView?
        val isCellular = lease.url.contains("net=cellular")
        synchronized(stateLock) {
            myGen = ++connGen
            prevWs = ws
            ws = null
            activeAttemptId = myAttemptId
            activeKey = lease.streamKey
            activeToken = lease.token
            activePreset = lease.preset
            activeIsV2 = lease.isV2
            activeIsCellular = isCellular
            legacyCellularLowApplied = false
            statsLogTick = 0
            activeTrackFps = lease.trackFps
            activeReconnectGen = lease.reconnectGen
            connected = false
            wsOpened = false
            hadFirstFrame = false
            currentStreamEpoch = -1
            activeCodecLabel = ""
            lastActivityMs = SystemClock.elapsedRealtime()
            lastViewportSentW = 0
            lastViewportSentH = 0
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
        synchronized(qosStatsLock) {
            lastRttMs = 0.0
            decodeMsSum = 0.0
            decodeMsCount = 0
        }
        frameCounter.set(0)
        droppedFramesCounter.set(0)
        queueDepthGauge.set(0)
        prevWs?.cancel()
        sView?.beginAttempt(myAttemptId)
        bView?.beginAttempt(myAttemptId)

        val reqBuilder = ApiClient.attachClientHeaders(Request.Builder().url(lease.url))
        if (lease.token.isNotBlank()) {
            reqBuilder.addHeader("Authorization", "Bearer ${lease.token}")
        }
        if (lease.trackFps || lease.isV2) {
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
                    armFirstFrameWatchdog(myGen, myAttemptId, webSocket, attemptFailedLatch, isCellular)
                    if (lease.isV2) {
                        webSocket.send(buildControlPingJson(System.currentTimeMillis()))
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
                            view?.applyMetaSerialized(myAttemptId, meta, fps)
                        }
                        "video_ready" -> {
                            val epoch = obj.optInt("streamEpoch", -1)
                            val fps = obj.optInt("fps", 30).let { if (it > 0) it else 30 }
                            val codecName = obj.optString("codec", "").uppercase()
                            val presetName = obj.optString("preset", "")
                            val bitrate = obj.optInt("bitrateKbps", 0)
                            val transport = obj.optString("transportClass", "")
                            val backend = obj.optString("backend", "")
                            Log.i(
                                DESKTOP_LOG_TAG,
                                "video_ready epoch=$epoch codec=$codecName preset=$presetName fps=$fps bitrate=${bitrate}kbps transport=$transport backend=$backend",
                            )
                            var shouldForceLegacyCellularLow = false
                            var cellularCapW = 1920
                            var cellularCapH = 1080
                            val epochChanged = synchronized(stateLock) {
                                if (connGen != myGen) return@runCatching
                                if (codecName.isNotEmpty()) activeCodecLabel = codecName
                                lastMeta = lastMeta?.copy(
                                    preset = presetName.ifEmpty { lastMeta?.preset.orEmpty() },
                                    bitrateKbps = if (bitrate > 0) bitrate else lastMeta?.bitrateKbps ?: 0,
                                )
                                val presetLower = presetName.lowercase()
                                val transportLower = transport.lowercase()
                                if (
                                    activeIsCellular &&
                                    activePreset == "auto" &&
                                    !legacyCellularLowApplied &&
                                    transportLower != "cellular" &&
                                    (presetLower == "high" || presetLower == "ultra")
                                ) {
                                    legacyCellularLowApplied = true
                                    shouldForceLegacyCellularLow = true
                                    if (lastViewportSentW > 0) cellularCapW = minOf(lastViewportSentW, 1920)
                                    if (lastViewportSentH > 0) cellularCapH = minOf(lastViewportSentH, 1080)
                                }
                                val changed = epoch >= 0 && currentStreamEpoch >= 0 && epoch != currentStreamEpoch
                                if (epoch >= 0) currentStreamEpoch = epoch
                                changed
                            }
                            if (shouldForceLegacyCellularLow) {
                                Log.i(
                                    DESKTOP_LOG_TAG,
                                    "cellular fallback: requesting preset=medium (${cellularCapW}x${cellularCapH}) for server transport=$transport preset=$presetName",
                                )
                                webSocket.send(
                                    JSONObject()
                                        .put("type", "profile")
                                        .put("preset", "medium")
                                        .put("maxWidth", cellularCapW)
                                        .put("maxHeight", cellularCapH)
                                        .toString(),
                                )
                            }
                            activeView()?.updateStreamFpsSerialized(myAttemptId, fps)
                            if (epochChanged) {
                                mainHandler.post {
                                    if (connGen != myGen) return@post
                                    armFirstFrameWatchdog(myGen, myAttemptId, webSocket, attemptFailedLatch, isCellular)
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
                            ai.pebble.android.data.ClientDiagnosticsLogger.log(
                                if (st == "live") "info" else "warn",
                                "desktop",
                                "video target_state",
                                mapOf("state" to st, "code" to code, "error" to errMsg),
                            )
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
                            ai.pebble.android.data.ClientDiagnosticsLogger.log(
                                "error",
                                "desktop",
                                "video server error",
                                mapOf("code" to code, "error" to msg),
                            )
                            webSocket.cancel()
                            emitAttemptError(myGen, myAttemptId, attemptFailedLatch, code, msg)
                        }
                        "pong" -> {
                            val ts = obj.optLong("ts", 0L)
                            if (ts > 0L) {
                                val rtt = (System.currentTimeMillis() - ts).coerceIn(0L, 60_000L).toDouble()
                                synchronized(qosStatsLock) {
                                    lastRttMs = rtt
                                }
                            }
                        }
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
                bytesCounter.addAndGet(raw.size.toLong())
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
        val connectTimeoutMs = if (isCellular) CELLULAR_CONNECT_TIMEOUT_MS else DesktopV2Protocol.WS_CONNECT_TIMEOUT_MS
        mainHandler.postDelayed(connectTimeout, connectTimeoutMs)
    }

    private fun armFirstFrameWatchdog(
        myGen: Long,
        myAttemptId: Long,
        socket: WebSocket,
        attemptFailedLatch: AtomicBoolean,
        isCellular: Boolean = false,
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
        val watchdogMs = if (isCellular) CELLULAR_FIRST_FRAME_WATCHDOG_MS else DesktopV2Protocol.FIRST_FRAME_WATCHDOG_MS
        mainHandler.postDelayed(task, watchdogMs)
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
                view?.deliverStatus(true, frameCounter.get(), 0)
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
            if (!snap.second.compareAndSet(false, true)) return
            snap.third?.cancel()
            mainHandler.post {
                val isCurrent = synchronized(stateLock) { activeAttemptId == attemptId }
                if (!isCurrent) return@post
                cancelWatchdogs()
                val view = activeView()
                view?.deliverStatus(false, 0, 0)
                view?.deliverStreamError(attemptId, DesktopV2Protocol.ERR_DECODER_FAILED, message, true)
            }
        } else {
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
        Log.w(DESKTOP_LOG_TAG, "stream_error attempt=$myAttemptId code=$code msg=$msg")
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
            view?.deliverStatus(false, 0, 0)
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
    onStatus: (connected: Boolean, fps: Int, bitrateKbps: Int) -> Unit = { _, _, _ -> },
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
    var onStatus: ((Boolean, Int, Int) -> Unit)? = null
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

    private var surface: Surface? = null
    private var codec: MediaCodec? = null
    private var codecAttemptId: Long = -1L
    private var activeAttemptId: Long = 0L
    private val availableInputIndices = ArrayDeque<Int>()
    private val pendingFrames = ArrayDeque<QueuedFrame>()
    private val idlePtsSet = HashSet<Long>()
    private val queuedInputTimeNs = LinkedHashMap<Long, Long>()
    private data class PendingStillJpeg(
        val attemptId: Long,
        val header: DesktopV2FrameHeader,
        val raw: ByteArray,
        val payloadOffset: Int,
        val payloadLen: Int,
    )
    private val stillJpegLock = Any()
    private var latestStillJpeg: PendingStillJpeg? = null
    private var stillJpegScheduled: Boolean = false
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
    private var lastReportedBitrateKbps: Int = -1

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

    fun deliverStatus(connected: Boolean, fps: Int, bitrateKbps: Int = 0) {
        if (lastReportedConnected == connected && lastReportedFps == fps && lastReportedBitrateKbps == bitrateKbps) return
        lastReportedConnected = connected
        lastReportedFps = fps
        lastReportedBitrateKbps = bitrateKbps
        onStatus?.invoke(connected, fps, bitrateKbps)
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
        val shouldSchedule: Boolean
        synchronized(stillJpegLock) {
            if (latestStillJpeg != null) {
                hub.recordDroppedFrames(1)
            }
            latestStillJpeg = PendingStillJpeg(attemptId, header, raw, payloadOffset, payloadLen)
            shouldSchedule = !stillJpegScheduled
            if (shouldSchedule) stillJpegScheduled = true
        }
        if (shouldSchedule) {
            postDecode { drainStillJpegOnDecodeThread() }
        }
    }

    private fun drainStillJpegOnDecodeThread() {
        while (true) {
            val item = synchronized(stillJpegLock) {
                val next = latestStillJpeg
                latestStillJpeg = null
                if (next == null) {
                    stillJpegScheduled = false
                }
                next
            } ?: return
            if (item.attemptId != activeAttemptId) continue
            val t0 = SystemClock.elapsedRealtimeNanos()
            val bmp: Bitmap? = runCatching {
                BitmapFactory.decodeByteArray(item.raw, item.payloadOffset, item.payloadLen)
            }.getOrNull()
            val decodeMs = (SystemClock.elapsedRealtimeNanos() - t0) / 1_000_000.0
            if (bmp == null) {
                hub.notifyDecoderError(item.attemptId, "failed to decode StillJPEG frame")
                continue
            }
            hub.recordDecodeSample(decodeMs)
            val header = item.header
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
            hub.notifyFrameRendered(item.attemptId, header.isIdleHeartbeat, "JPEG")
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
        queuedInputTimeNs.clear()
        hub.updateQueueDepth(0)
        synchronized(stillJpegLock) {
            latestStillJpeg = null
        }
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
        val surf = surface ?: return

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
            val dropped = pendingFrames.size
            if (dropped > 0) hub.recordDroppedFrames(dropped)
            pendingFrames.clear()
        } else if (pendingFrames.size >= MAX_PENDING_DECODE_FRAMES) {
            hub.recordDroppedFrames(pendingFrames.size + 1)
            pendingFrames.clear()
            hub.updateQueueDepth(0)
            needKeyframe = true
            hub.requestKeyframe()
            return
        }

        pendingFrames.addLast(frame)
        hub.updateQueueDepth(pendingFrames.size)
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
            format.setInteger(MediaFormat.KEY_PRIORITY, 0)
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.R) {
                format.setInteger(MediaFormat.KEY_LOW_LATENCY, 1)
            }
            val hwName = selectPreferredHardwareDecoderName(mime)
            val mc = if (hwName != null) {
                runCatching { MediaCodec.createByCodecName(hwName) }
                    .getOrElse { MediaCodec.createDecoderByType(mime) }
            } else {
                MediaCodec.createDecoderByType(mime)
            }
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
                        queuedInputTimeNs.remove(info.presentationTimeUs)?.let { enqNs ->
                            hub.recordDecodeSample((SystemClock.elapsedRealtimeNanos() - enqNs) / 1_000_000.0)
                        }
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
            val vendorLowLatencyKeys = arrayOf(
                "vendor.qti-ext-dec-low-latency.enable",
                "vendor.qti-ext-dec-picture-order.enable",
                "vendor.low-latency.enable",
                "vdec-lowlatency",
            )
            var vendorLowLatencyUsed = false
            try {
                format.setInteger(MediaFormat.KEY_OPERATING_RATE, maxOf(60, streamFps))
                for (k in vendorLowLatencyKeys) {
                    format.setInteger(k, 1)
                }
                mc.configure(format, surf, null, 0)
                vendorLowLatencyUsed = true
            } catch (_: Exception) {
                for (k in vendorLowLatencyKeys) {
                    format.removeKey(k)
                }
                try {
                    mc.configure(format, surf, null, 0)
                } catch (_: Exception) {
                    format.removeKey(MediaFormat.KEY_OPERATING_RATE)
                    mc.configure(format, surf, null, 0)
                }
            }
            Log.i(
                DESKTOP_LOG_TAG,
                "decoder configured name=${mc.name} codec=$codecLabel ${w}x${h} vendorLowLatency=$vendorLowLatencyUsed",
            )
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
                if (queuedInputTimeNs.size > 32) {
                    val iter = queuedInputTimeNs.entries.iterator()
                    if (iter.hasNext()) {
                        iter.next()
                        iter.remove()
                    }
                }
                queuedInputTimeNs[frame.ptsUs] = SystemClock.elapsedRealtimeNanos()
                val flags = if (frame.isKey) MediaCodec.BUFFER_FLAG_KEY_FRAME else 0
                mc.queueInputBuffer(inIdx, 0, written, frame.ptsUs, flags)
                hub.updateQueueDepth(pendingFrames.size)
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
        hub.updateViewportSize(width, height)
    }

    override fun onSurfaceTextureDestroyed(st: SurfaceTexture): Boolean {
        hub.detachView(owner, this)
        val h = synchronized(threadLock) { decodeHandler }
        if (h != null) {
            h.removeCallbacksAndMessages(null)
            val posted = runCatching {
                h.post {
                    releaseCodecOnlyOnDecodeThread()
                    surface?.release()
                    surface = null
                    runCatching { st.release() }
                }
            }.getOrDefault(false)
            if (posted) {
                return false
            }
        }
        return true
    }

    override fun onSurfaceTextureUpdated(st: SurfaceTexture) = Unit

    override fun onAttachedToWindow() {
        super.onAttachedToWindow()
        ensureDecodeHandler()
        if (textureView.isAvailable) {
            val st = textureView.surfaceTexture
            if (st != null) {
                val restoredSurface = Surface(st)
                updateTextureTransform(textureView.width, textureView.height)
                postDecode {
                    if (surface == null) {
                        surface = restoredSurface
                        val replay = pendingKeyFrame
                        if (replay != null && replay.attemptId == activeAttemptId) {
                            handleVideoFrameOnDecodeThread(replay)
                        }
                    } else {
                        restoredSurface.release()
                    }
                }
            }
        }
        hub.attachView(owner, this)
    }

    override fun onDetachedFromWindow() {
        hub.detachView(owner, this)
        val threadToQuit: HandlerThread?
        val handlerToStop: Handler?
        synchronized(threadLock) {
            threadToQuit = decodeThread
            handlerToStop = decodeHandler
            decodeThread = null
            decodeHandler = null
        }
        if (handlerToStop != null && threadToQuit != null && threadToQuit.isAlive) {
            handlerToStop.removeCallbacksAndMessages(null)
            val posted = runCatching {
                handlerToStop.post {
                    resetDecoderOnDecodeThread()
                    surface?.release()
                    surface = null
                    runCatching { threadToQuit.quitSafely() }
                }
            }.getOrDefault(false)
            if (!posted) {
                runCatching { threadToQuit.quitSafely() }
            }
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
