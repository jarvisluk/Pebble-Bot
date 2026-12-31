package ai.pebble.android.ui.desktop
import android.content.Context; import android.graphics.Bitmap; import android.graphics.BitmapFactory; import android.graphics.Matrix; import android.graphics.SurfaceTexture; import android.media.MediaCodec; import android.media.MediaCodecList; import android.media.MediaFormat; import android.os.Build; import android.os.Handler; import android.os.HandlerThread; import android.os.Looper; import android.os.SystemClock; import android.util.Log; import android.view.Surface; import android.view.TextureView; import android.view.View; import android.widget.FrameLayout; import android.widget.ImageView; import androidx.compose.runtime.Composable; import androidx.compose.runtime.DisposableEffect; import androidx.compose.runtime.Immutable; import androidx.compose.runtime.remember; import androidx.compose.ui.Modifier; import androidx.compose.ui.graphics.ImageBitmap; import androidx.compose.ui.viewinterop.AndroidView; import ai.pebble.android.data.ApiClient; import ai.pebble.android.data.SharedHttp; import ai.pebble.android.data.mapToJsonObject; import okhttp3.Request; import okhttp3.Response; import okhttp3.WebSocket; import okhttp3.WebSocketListener; import okio.ByteString; import org.json.JSONObject; import java.nio.ByteBuffer; import java.util.concurrent.CountDownLatch; import java.util.concurrent.TimeUnit; import java.util.concurrent.atomic.AtomicBoolean; import java.util.concurrent.atomic.AtomicInteger; import java.util.concurrent.atomic.AtomicLong
enum class DesktopStreamOwner {
    SIDEBAR,
    STAGE,
}
data class DesktopStreamMeta(val imageWidth: Double = 1280.0, val imageHeight: Double = 720.0, val logicalX: Double = 0.0, val logicalY: Double = 0.0, val logicalWidth: Double = 1440.0, val logicalHeight: Double = 900.0, val preset: String = "", val bitrateKbps: Int = 0)
private const val DESKTOP_LOG_TAG = "PebbleDesktop"; private const val CELLULAR_CONNECT_TIMEOUT_MS = 10_000L; private const val CELLULAR_FIRST_FRAME_WATCHDOG_MS = 8_000L; private const val MAX_PENDING_DECODE_FRAMES = 8; private fun selectPreferredHardwareDecoderName(mime: String): String? = PebbleMediaCodecTuning.selectHardwareDecoderName(mime); fun deviceSupportsHevcDecoder(): Boolean = PebbleMediaCodecTuning.supportsHardwareHevc
class DesktopStreamHub {
    private data class Lease(val streamKey: String, val url: String, val token: String, val preset: String, val isV2: Boolean, val attemptId: Long, val trackFps: Boolean, val reconnectGen: Int = 0)
    private val mainHandler = Handler(Looper.getMainLooper()); private val stateLock = Any(); private val leases = HashMap<DesktopStreamOwner, Lease>(); private var sidebarView: H264NativeSurfaceView? = null; private var stageView: H264NativeSurfaceView? = null; private var ws: WebSocket? = null; @Volatile private var connGen: Long = 0L; private var activeAttemptId: Long = 0L; private var activeKey: String = ""; private var activeToken: String = ""; private var activePreset: String = "auto"; private var activeIsV2: Boolean = false; private var activeTrackFps: Boolean = true; private var activeReconnectGen: Int = 0; private var connected: Boolean = false; private var wsOpened: Boolean = false; private var hadFirstFrame: Boolean = false; private var attemptStartedAtMs: Long = 0L; private var currentStreamEpoch: Int = -1; private var activeCodecLabel: String = ""; private var activeTransport: String = ""; private var activeTraceId: String = ""; private var lastActiveDecodeTickMs: Long = 0L; private var lastDecodeStallLogMs: Long = 0L; private var totalDecodedFrames: Long = 0L; private var decodeStallCount: Int = 0; private var lastActivityMs: Long = 0L; private var lastMeta: DesktopStreamMeta? = null; private var lastV2ConfigHeader: DesktopV2FrameHeader? = null
    private var lastV2Config: DesktopV2CodecConfig? = null; private var lastV2ConfigRawPayload: ByteString? = null; private var lastV2ConfigCodec: Int = -1; private var lastV2ConfigW: Int = -1; private var lastV2ConfigH: Int = -1; private var lastNotifiedCodecLabel: String = ""; private var lastFrameMainNotifyMs: Long = 0L; private var needsFrameMainNotify: Boolean = true; private var lastKeyPayload: ByteArray? = null; private var lastKeyByteString: ByteString? = null; private var lastKeyIsHevc: Boolean = false; private var lastKeyIsV2: Boolean = false; private var lastKeyHeader: DesktopV2FrameHeader? = null; private var lastVps: ByteArray? = null; private var lastSps: ByteArray? = null; private var lastPps: ByteArray? = null; private var activeAttemptFailedLatch: AtomicBoolean = AtomicBoolean(false); private val frameCounter = AtomicInteger(0); private val bytesCounter = AtomicLong(0L); private val droppedFramesCounter = AtomicInteger(0); private val queueDepthGauge = AtomicInteger(0); private val qosStatsLock = Any(); private val videoPingTracker = DesktopPingRttTracker(); private var lastRttMs: Double = 0.0; private var decodeMsSum: Double = 0.0; private var decodeMsCount: Int = 0; private var activeIsCellular: Boolean = false; private var legacyCellularLowApplied: Boolean = false; private var statsLogTick: Int = 0; private var lastViewportSentW: Int = 0; private var lastViewportSentH: Int = 0; private var connectTimeoutRunnable: Runnable? = null; private var firstFrameWatchdogRunnable: Runnable? = null; private var pingRunnable: Runnable? = null; var cachedFallbackTarget: String = ""
        private set
    var cachedFallbackBitmap: ImageBitmap? = null
        private set
    var cachedFallbackMeta: DesktopStreamMeta? = null
        private set
    private val stopGraceRunnable = Runnable { if (leases.isEmpty()) { stopNow(clearFrames = false) } }; internal fun recordDecodeSample(decodeMs: Double) { if (decodeMs < 0.0 || decodeMs > 10_000.0) return; synchronized(qosStatsLock) { decodeMsSum += decodeMs; decodeMsCount += 1 } }; internal fun recordDroppedFrames(count: Int = 1) { if (count > 0) droppedFramesCounter.addAndGet(count) }; internal fun updateQueueDepth(depth: Int) { queueDepthGauge.set(depth.coerceAtLeast(0)) }; internal fun updateViewportSize(width: Int, height: Int) { if (width <= 0 || height <= 0) return; val sock: WebSocket?; val presetToSend: String; val capW: Int; val capH: Int; synchronized(stateLock) { val cleanPreset = activePreset.trim().lowercase(); if (!activeIsV2 || !wsOpened || (cleanPreset != "auto" && cleanPreset != "ultra")) return; val (clampedW, clampedH) = if (cleanPreset == "ultra") { resolveDesktopViewportCap(width, height, cleanPreset, activeIsCellular) } else { minOf(width, 2560) to if (activeIsCellular) minOf(height, 1440) else minOf(height, 1600) }; val dw = kotlin.math.abs(clampedW - lastViewportSentW); val dh = kotlin.math.abs(clampedH - lastViewportSentH); if (lastViewportSentW > 0 && dw < 120 && dh < 120) return; lastViewportSentW = clampedW; lastViewportSentH = clampedH; capW = clampedW; capH = clampedH; presetToSend = activePreset; sock = ws }; sock?.send(buildDesktopProfileJson(presetToSend, capW, capH)) }
    private val fpsRunnable = object : Runnable {
        override fun run() {
            val fps = frameCounter.getAndSet(0); val bytes = bytesCounter.getAndSet(0L); val liveBitrateKbps = ((bytes * 8L + 500L) / 1000L).toInt(); val dropped = droppedFramesCounter.getAndSet(0); val qDepth = queueDepthGauge.get(); val rtt: Double; val avgDecodeMs: Double; synchronized(qosStatsLock) { rtt = lastRttMs; avgDecodeMs = if (decodeMsCount > 0) { kotlin.math.round((decodeMsSum / decodeMsCount) * 10.0) / 10.0 } else { 0.0 }; decodeMsSum = 0.0; decodeMsCount = 0 }; var feedbackSock: WebSocket? = null; var shouldTrack = false; var viewToDeliver: H264NativeSurfaceView? = null; var isConn = false; var logStats = false; var logPreset = ""; var logBitrate = 0; var logCodec = ""; var stallToLogMs = -1L; var stallCodec = ""; var stallTransport = ""; val nowMs = SystemClock.elapsedRealtime(); synchronized(stateLock) { if (ws != null) { shouldTrack = activeTrackFps || activeIsV2; viewToDeliver = activeViewLocked(); isConn = connected; if (fps > 0) { totalDecodedFrames += fps.toLong(); lastActiveDecodeTickMs = nowMs } else if (hadFirstFrame && lastActiveDecodeTickMs > 0L && (dropped > 0 || qDepth > 0 || avgDecodeMs >= 250.0)) { val stallMs = (nowMs - lastActiveDecodeTickMs).coerceAtLeast(avgDecodeMs.toLong()); if (stallMs >= 250L) { decodeStallCount += 1; if (nowMs - lastDecodeStallLogMs >= 5_000L) { lastDecodeStallLogMs = nowMs; stallToLogMs = stallMs; stallCodec = activeCodecLabel; stallTransport = activeTransport } } }; if (activeIsV2 && hadFirstFrame) { feedbackSock = ws; statsLogTick += 1; if (statsLogTick >= 5) { statsLogTick = 0; logStats = true; logPreset = lastMeta?.preset.orEmpty(); logBitrate = lastMeta?.bitrateKbps ?: 0; logCodec = activeCodecLabel } } } }
            if (stallToLogMs >= 250L) { ai.pebble.android.data.ClientDiagnosticsLogger.log("warn", "perf", "desktop_decode_stall (${stallToLogMs}ms)", mapOf("stallMs" to stallToLogMs.toString(), "droppedFrames" to dropped.toString(), "queueDepth" to qDepth.toString(), "codec" to stallCodec, "transport" to stallTransport)) }
            if (logStats) { Log.i(DESKTOP_LOG_TAG, "stats fps=$fps rtt=${rtt.toInt()}ms decode=${avgDecodeMs}ms dropped=$dropped q=$qDepth codec=$logCodec preset=$logPreset bitrate=${logBitrate}kbps") }; feedbackSock?.send(buildDesktopQosFeedbackJson(rtt, avgDecodeMs, fps, dropped, qDepth)); if (shouldTrack) { if (activeTrackFps) { viewToDeliver?.deliverStatus(isConn, fps, liveBitrateKbps) }; mainHandler.postDelayed(this, 1000L) }
        }
    }
    private fun activeViewLocked(): H264NativeSurfaceView? = stageView ?: sidebarView; private fun activeView(): H264NativeSurfaceView? = synchronized(stateLock) { activeViewLocked() }
    fun isConnectedFor(streamKey: String): Boolean = synchronized(stateLock) { ws != null && connected && activeKey == streamKey }
    fun currentMetaFor(streamKey: String): DesktopStreamMeta? = synchronized(stateLock) { if (activeKey == streamKey) lastMeta else null }
    fun cacheFallbackFrame(target: String, bitmap: ImageBitmap, meta: DesktopStreamMeta?) { cachedFallbackTarget = target; cachedFallbackBitmap = bitmap; if (meta != null) cachedFallbackMeta = meta }; fun cachedFallback(target: String): Pair<ImageBitmap, DesktopStreamMeta?>? { val bmp = cachedFallbackBitmap ?: return null; if (cachedFallbackTarget != target) return null; return bmp to cachedFallbackMeta }; fun clearFallbackCache() { cachedFallbackTarget = ""; cachedFallbackBitmap = null; cachedFallbackMeta = null }; internal fun attachView(owner: DesktopStreamOwner, view: H264NativeSurfaceView) { val shouldReplay = synchronized(stateLock) { val prev = activeViewLocked(); when (owner) { DesktopStreamOwner.STAGE -> stageView = view; DesktopStreamOwner.SIDEBAR -> sidebarView = view }; val next = activeViewLocked(); next != null && next === view && (next !== prev || connected) }; if (shouldReplay) { replayStateTo(view) } }
    internal fun detachView(owner: DesktopStreamOwner, view: H264NativeSurfaceView) { val nextToReplay = synchronized(stateLock) { val prev = activeViewLocked(); when (owner) { DesktopStreamOwner.STAGE -> if (stageView === view) stageView = null; DesktopStreamOwner.SIDEBAR -> if (sidebarView === view) sidebarView = null }; val next = activeViewLocked(); if (next != null && next !== prev && connected) next else null }; if (nextToReplay != null) { replayStateTo(nextToReplay) } }; internal fun updateLease(owner: DesktopStreamOwner, streamKey: String, url: String, token: String, preset: String, isV2: Boolean, attemptId: Long, active: Boolean, trackFps: Boolean, reconnectGen: Int = 0) { if (!active || url.isBlank() || streamKey.isBlank()) { releaseLease(owner, immediate = !active, clearFrames = false); return }; mainHandler.removeCallbacks(stopGraceRunnable); leases[owner] = Lease(streamKey = streamKey, url = url, token = token, preset = preset.ifBlank { "auto" }, isV2 = isV2, attemptId = attemptId, trackFps = trackFps, reconnectGen = reconnectGen); reconcile() }; internal fun releaseLease(owner: DesktopStreamOwner, immediate: Boolean = false, clearFrames: Boolean = false) { leases.remove(owner); if (leases.isNotEmpty()) { reconcile(); return }; if (immediate) { stopNow(clearFrames = clearFrames); return }; mainHandler.removeCallbacks(stopGraceRunnable); mainHandler.postDelayed(stopGraceRunnable, 500L) }
    fun sendInput(eventJson: String) { val cur = synchronized(stateLock) { ws } ?: return; cur.send(buildDesktopInputEnvelopeJson(eventJson)) }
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
    fun captureBitmap(): Bitmap? = activeView()?.captureBitmap()
    private fun generateDesktopTraceId(): String {
        val bytes = ByteArray(4)
        java.security.SecureRandom().nextBytes(bytes)
        val hex = StringBuilder(11)
        hex.append("ds_")
        for (b in bytes) {
            val v = b.toInt() and 0xFF
            hex.append("0123456789abcdef"[v ushr 4])
            hex.append("0123456789abcdef"[v and 0x0F])
        }
        return hex.toString()
    }
    private fun resolveDesktopTraceUrl(rawUrl: String): Pair<String, String> {
        val hashIdx = rawUrl.indexOf('#')
        val base = if (hashIdx >= 0) rawUrl.substring(0, hashIdx) else rawUrl
        val frag = if (hashIdx >= 0) rawUrl.substring(hashIdx) else ""
        val qIdx = base.indexOf('?')
        if (qIdx >= 0) {
            val query = base.substring(qIdx + 1)
            for (part in query.split('&')) {
                if (part.startsWith("trace_id=")) {
                    val existing = part.substringAfter("trace_id=").trim()
                    if (existing.isNotEmpty()) return rawUrl to existing
                }
            }
        }
        val traceId = generateDesktopTraceId()
        val sep = if (qIdx >= 0) {
            if (base.endsWith("?") || base.endsWith("&")) "" else "&"
        } else {
            "?"
        }
        return "$base${sep}trace_id=$traceId$frag" to traceId
    }
    fun stopNow(clearFrames: Boolean = true) { cancelWatchdogs(); mainHandler.removeCallbacks(stopGraceRunnable); mainHandler.removeCallbacks(fpsRunnable); bytesCounter.set(0L); synchronized(qosStatsLock) { videoPingTracker.reset(); lastRttMs = 0.0 }; leases.clear(); val prevWs: WebSocket?; val sView: H264NativeSurfaceView?; val bView: H264NativeSurfaceView?; var closeDurationMs = -1L; var closeCodec = ""; var closeTransport = ""; var closeTraceId = ""; var closeFrames = 0L; var closeStalls = 0; synchronized(stateLock) { if (attemptStartedAtMs > 0L && (ws != null || hadFirstFrame)) { closeDurationMs = (SystemClock.elapsedRealtime() - attemptStartedAtMs).coerceAtLeast(0L); closeCodec = activeCodecLabel; closeTransport = activeTransport; closeTraceId = activeTraceId; closeFrames = totalDecodedFrames; closeStalls = decodeStallCount }; attemptStartedAtMs = 0L; activeTransport = ""; activeTraceId = ""; lastActiveDecodeTickMs = 0L; totalDecodedFrames = 0L; decodeStallCount = 0; connGen += 1L; prevWs = ws; ws = null; activeAttemptId = 0L; activeKey = ""; activeToken = ""; activePreset = "auto"; activeIsV2 = false; activeIsCellular = false; legacyCellularLowApplied = false; statsLogTick = 0; activeReconnectGen = 0; connected = false; wsOpened = false; hadFirstFrame = false; currentStreamEpoch = -1; activeCodecLabel = ""; lastNotifiedCodecLabel = ""; lastFrameMainNotifyMs = 0L; needsFrameMainNotify = true; lastActivityMs = 0L; lastMeta = null; lastV2ConfigHeader = null; lastV2Config = null; lastV2ConfigRawPayload = null; lastV2ConfigCodec = -1; lastV2ConfigW = -1; lastV2ConfigH = -1; lastKeyPayload = null; lastKeyByteString = null; lastKeyIsHevc = false; lastKeyIsV2 = false; lastKeyHeader = null; lastVps = null; lastSps = null; lastPps = null; activeAttemptFailedLatch = AtomicBoolean(true); sView = stageView; bView = sidebarView }; if (closeDurationMs >= 0L) { val closeFields = LinkedHashMap<String, String>(8); closeFields["side"] = "client"; if (closeTraceId.isNotEmpty()) closeFields["traceId"] = closeTraceId; closeFields["durationMs"] = closeDurationMs.toString(); closeFields["reason"] = "closed"; closeFields["codec"] = closeCodec; closeFields["transport"] = closeTransport; closeFields["framesDecoded"] = closeFrames.toString(); closeFields["stallCount"] = closeStalls.toString(); ai.pebble.android.data.ClientDiagnosticsLogger.log("info", "perf", "desktop_session_close closed (${closeDurationMs}ms)", closeFields) }; frameCounter.set(0); if (prevWs != null) { SharedHttp.wsClient.dispatcher.executorService.execute { prevWs.cancel() } }; sView?.resetDecoder(clearStillFrame = clearFrames); bView?.resetDecoder(clearStillFrame = clearFrames) }; private fun cancelWatchdogs() { connectTimeoutRunnable?.let { mainHandler.removeCallbacks(it) }; connectTimeoutRunnable = null; firstFrameWatchdogRunnable?.let { mainHandler.removeCallbacks(it) }; firstFrameWatchdogRunnable = null; pingRunnable?.let { mainHandler.removeCallbacks(it) }; pingRunnable = null }
    private data class ReplaySnapshot(val attemptId: Long, val meta: DesktopStreamMeta?, val connected: Boolean, val isV2: Boolean, val v2ConfigHeader: DesktopV2FrameHeader?, val v2Config: DesktopV2CodecConfig?, val keyData: ByteArray?, val keyByteString: ByteString?, val keyHeader: DesktopV2FrameHeader?, val isHevc: Boolean, val vps: ByteArray?, val sps: ByteArray?, val pps: ByteArray?, val socket: WebSocket?)
    private fun replayStateTo(view: H264NativeSurfaceView) {
        val snap = synchronized(stateLock) { ReplaySnapshot(attemptId = activeAttemptId, meta = lastMeta, connected = connected, isV2 = lastKeyIsV2, v2ConfigHeader = lastV2ConfigHeader, v2Config = lastV2Config, keyData = lastKeyPayload, keyByteString = lastKeyByteString, keyHeader = lastKeyHeader, isHevc = lastKeyIsHevc, vps = lastVps, sps = lastSps, pps = lastPps, socket = ws) }
        snap.meta?.let { meta -> mainHandler.post { view.deliverMeta(meta) } }
        val keyData = snap.keyData
        val keyBs = snap.keyByteString
        if (snap.connected && (keyData != null || keyBs != null)) {
            if (snap.isV2 && snap.v2Config != null && snap.v2ConfigHeader != null && snap.keyHeader != null) { view.enqueueV2CodecConfig(snap.attemptId, snap.v2ConfigHeader, snap.v2Config); if (keyBs != null) { view.enqueueV2VideoFrame(snap.attemptId, snap.keyHeader, keyBs, payloadOffset = DesktopV2Protocol.HEADER_SIZE, payloadLen = snap.keyHeader.payloadLen.toInt(), trackFrame = false) } else if (keyData != null) { view.enqueueV2VideoFrame(snap.attemptId, snap.keyHeader, keyData, payloadOffset = DesktopV2Protocol.HEADER_SIZE, payloadLen = snap.keyHeader.payloadLen.toInt(), trackFrame = false) } } else if (keyData != null) { view.seedV1ParameterSets(snap.attemptId, snap.vps, snap.sps, snap.pps); view.enqueueV1Packet(snap.attemptId, keyData, isKey = true, isHevc = snap.isHevc, trackFrame = false) }
            mainHandler.post { view.deliverStatus(true, 0, 0) }
            snap.socket?.send("""{"type":"keyframe"}""")
        }
    }
    private fun reconcile() {
        val win = leases[DesktopStreamOwner.STAGE] ?: leases[DesktopStreamOwner.SIDEBAR]; if (win == null) { stopNow(clearFrames = false); return }; var restartFps = false; var stopFps = false; var sendPresetSocket: WebSocket? = null; var replayView: H264NativeSurfaceView? = null
        val canReuse = synchronized(stateLock) {
            val reusable = ws != null &&
                activeKey == win.streamKey &&
                activeToken == win.token &&
                activeIsV2 == win.isV2 &&
                activeAttemptId == win.attemptId &&
                activeReconnectGen == win.reconnectGen
            if (reusable) { if (activeTrackFps != win.trackFps) { activeTrackFps = win.trackFps; if (activeTrackFps) restartFps = true else stopFps = true }; if (activePreset != win.preset) { activePreset = win.preset; legacyCellularLowApplied = false; if (wsOpened) { sendPresetSocket = ws } }; if (connected) { replayView = activeViewLocked() } }
            reusable
        }
        if (canReuse) { if (stopFps) { mainHandler.removeCallbacks(fpsRunnable) } else if (restartFps) { mainHandler.removeCallbacks(fpsRunnable); frameCounter.set(0); bytesCounter.set(0L); mainHandler.postDelayed(fpsRunnable, 1000L) }; sendPresetSocket?.let { sock -> val isUltra = win.preset.trim().lowercase() == "ultra"; if (isUltra) { synchronized(stateLock) { lastViewportSentW = 3840; lastViewportSentH = 2160 } }; sock.send(buildDesktopProfileJson(win.preset, if (isUltra) 3840 else null, if (isUltra) 2160 else null)) }; replayView?.let { replayStateTo(it) }; return }; connectFresh(win)
    }
    private fun connectFresh(lease: Lease) {
        cancelWatchdogs(); mainHandler.removeCallbacks(fpsRunnable); bytesCounter.set(0L); val myGen: Long; val myAttemptId = lease.attemptId; val attemptFailedLatch = AtomicBoolean(false)
        val prevWs: WebSocket?
        val sView: H264NativeSurfaceView?
        val bView: H264NativeSurfaceView?
        val (resolvedUrl, resolvedTraceId) = resolveDesktopTraceUrl(lease.url)
        val isCellular = resolvedUrl.contains("net=cellular")
        val isStillJpeg = resolvedUrl.contains("codec=jpeg")
        val isRemoteTarget = resolvedUrl.contains("target=host%3A", ignoreCase = true) ||
            resolvedUrl.contains("target=host:", ignoreCase = true) ||
            resolvedUrl.contains("target=node%3A", ignoreCase = true) ||
            resolvedUrl.contains("target=node:", ignoreCase = true); synchronized(stateLock) { attemptStartedAtMs = SystemClock.elapsedRealtime(); activeTraceId = resolvedTraceId; myGen = ++connGen; prevWs = ws; ws = null; activeAttemptId = myAttemptId; activeKey = lease.streamKey; activeToken = lease.token; activePreset = lease.preset; activeIsV2 = lease.isV2; activeIsCellular = isCellular; legacyCellularLowApplied = false; statsLogTick = 0; activeTrackFps = lease.trackFps; activeReconnectGen = lease.reconnectGen; connected = false; wsOpened = false; hadFirstFrame = false; currentStreamEpoch = -1; activeCodecLabel = ""; lastNotifiedCodecLabel = ""; lastFrameMainNotifyMs = 0L; needsFrameMainNotify = true; lastActivityMs = SystemClock.elapsedRealtime(); lastViewportSentW = 0; lastViewportSentH = 0; lastMeta = null; lastV2ConfigHeader = null; lastV2Config = null; lastV2ConfigRawPayload = null; lastV2ConfigCodec = -1; lastV2ConfigW = -1; lastV2ConfigH = -1; lastKeyPayload = null; lastKeyByteString = null; lastKeyIsHevc = false; lastKeyIsV2 = lease.isV2; lastKeyHeader = null; lastVps = null; lastSps = null; lastPps = null; activeAttemptFailedLatch = attemptFailedLatch; sView = stageView; bView = sidebarView }; synchronized(qosStatsLock) { videoPingTracker.reset(); lastRttMs = 0.0; decodeMsSum = 0.0; decodeMsCount = 0 }; frameCounter.set(0); droppedFramesCounter.set(0); queueDepthGauge.set(0); if (prevWs != null) { SharedHttp.wsClient.dispatcher.executorService.execute { prevWs.cancel() } }; sView?.beginAttempt(myAttemptId); bView?.beginAttempt(myAttemptId); val reqBuilder = ApiClient.attachClientHeaders(Request.Builder().url(resolvedUrl)); if (lease.token.isNotBlank()) { reqBuilder.addHeader("Authorization", "Bearer ${lease.token}") }; if (lease.trackFps || lease.isV2) { mainHandler.postDelayed(fpsRunnable, 1000L) }; val attemptEnded = AtomicBoolean(false)
        val socket = SharedHttp.wsClient.newWebSocket(reqBuilder.build(), object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) { if (connGen != myGen) return; synchronized(stateLock) { if (connGen != myGen) return; wsOpened = true; lastActivityMs = SystemClock.elapsedRealtime() }; mainHandler.post { if (connGen != myGen) return@post; connectTimeoutRunnable?.let { mainHandler.removeCallbacks(it) }; connectTimeoutRunnable = null; activeView()?.deliverWsOpen(myAttemptId); armFirstFrameWatchdog(myGen, myAttemptId, webSocket, attemptFailedLatch, isCellular, isRemoteTarget, isStillJpeg); if (lease.isV2) { val ping = synchronized(qosStatsLock) { videoPingTracker.nextPing(nowMonoMs = SystemClock.elapsedRealtime(), wallMs = System.currentTimeMillis()) }; webSocket.send(ping.payload); startV2PingLoop(myGen, myAttemptId, webSocket, attemptFailedLatch) } } }
            override fun onMessage(webSocket: WebSocket, text: String) {
                if (connGen != myGen) return; synchronized(stateLock) { if (connGen != myGen) return; lastActivityMs = SystemClock.elapsedRealtime() }
                when (DesktopV2WireCore.parseMessageTypeFast(text)?.lowercase()) {
                    "pong" -> {
                        val measured = synchronized(qosStatsLock) {
                            videoPingTracker.handlePong(
                                raw = text,
                                nowMonoMs = SystemClock.elapsedRealtime(),
                                wallMs = System.currentTimeMillis(),
                            )
                        }
                        if (measured != null) {
                            synchronized(qosStatsLock) { lastRttMs = measured.toDouble() }
                        }
                        return
                    }
                    "video_qos" -> {
                        DesktopV2WireCore.parseVideoTelemetryFast(text)?.let { tel ->
                            val presetName = tel.preset.orEmpty()
                            val bitrate = tel.bitrateKbps ?: 0
                            val fps = tel.fps ?: 0
                            val updated = synchronized(stateLock) {
                                if (connGen != myGen) return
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
                            if (fps > 0) { activeView()?.updateStreamFpsSerialized(myAttemptId, fps) }
                            if (updated != null) { mainHandler.post { if (connGen != myGen) return@post; activeView()?.deliverMeta(updated) } }
                            return
                        }
                    }
                    "target_state" -> {
                        DesktopV2WireCore.parseTargetStateFast(text)?.let { ts ->
                            ai.pebble.android.data.ClientDiagnosticsLogger.log(if (ts.state == "live") "info" else "warn", "desktop", "video target_state", mapOf("state" to ts.state, "code" to ts.code, "error" to ts.error))
                            when {
                                ts.state == "permission_denied" || ts.code == DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED -> {
                                    webSocket.cancel()
                                    emitAttemptError(myGen, myAttemptId, attemptFailedLatch, DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED, ts.error)
                                }
                                ts.state == "offline" || ts.code == DesktopV2Protocol.ERR_TARGET_OFFLINE -> {
                                    webSocket.cancel()
                                    emitAttemptError(myGen, myAttemptId, attemptFailedLatch, DesktopV2Protocol.ERR_TARGET_OFFLINE, ts.error)
                                }
                            }
                            return
                        }
                    }
                    "connect_stage" -> {
                        DesktopV2WireCore.parseConnectStageFatalFast(text)?.let { ev ->
                            ai.pebble.android.data.ClientDiagnosticsLogger.log("error", "desktop", "video connect_stage fatal_error", mapOf("code" to ev.code, "error" to ev.message))
                            webSocket.cancel()
                            emitAttemptError(myGen, myAttemptId, attemptFailedLatch, ev.code, ev.message)
                            return
                        }
                    }
                    "error" -> {
                        DesktopV2WireCore.parseErrorEventFast(text)?.let { ev ->
                            val msg = ev.error.ifEmpty { "stream error" }
                            ai.pebble.android.data.ClientDiagnosticsLogger.log("error", "desktop", "video server error", mapOf("code" to ev.code, "error" to msg))
                            webSocket.cancel()
                            emitAttemptError(myGen, myAttemptId, attemptFailedLatch, ev.code, msg)
                            return
                        }
                    }
                }
                runCatching {
                    val obj = JSONObject(text)
                    when (obj.optString("type").lowercase()) {
                        "meta" -> { val w = obj.optInt("imageWidth", 1280); val h = obj.optInt("imageHeight", 720); val fps = obj.optInt("fps", 60).let { if (it > 0) it else 60 }; val meta = DesktopStreamMeta(imageWidth = w.toDouble(), imageHeight = h.toDouble(), logicalX = obj.optDouble("logicalX", 0.0), logicalY = obj.optDouble("logicalY", 0.0), logicalWidth = obj.optDouble("logicalWidth", 1440.0), logicalHeight = obj.optDouble("logicalHeight", 900.0), preset = obj.optString("preset", ""), bitrateKbps = obj.optInt("bitrateKbps", 0)); val view = synchronized(stateLock) { if (connGen != myGen) return@runCatching; lastMeta = meta; activeViewLocked() }; view?.applyMetaSerialized(myAttemptId, meta, fps) }
                        "video_ready" -> {
                            val epoch = obj.optInt("streamEpoch", -1); val fps = obj.optInt("fps", 60).let { if (it > 0) it else 60 }; val codecName = obj.optString("codec", "").uppercase(); val presetName = obj.optString("preset", ""); val bitrate = obj.optInt("bitrateKbps", 0); val transport = obj.optString("transportClass", ""); val backend = obj.optString("backend", ""); Log.i(DESKTOP_LOG_TAG, "video_ready epoch=$epoch codec=$codecName preset=$presetName fps=$fps bitrate=${bitrate}kbps transport=$transport backend=$backend"); var shouldForceLegacyCellularLow = false; var cellularCapW = 1920; var cellularCapH = 1080
                            val epochChanged = synchronized(stateLock) { if (connGen != myGen) return@runCatching; if (codecName.isNotEmpty()) activeCodecLabel = codecName; activeTransport = transport; lastMeta = lastMeta?.copy(preset = presetName.ifEmpty { lastMeta?.preset.orEmpty() }, bitrateKbps = if (bitrate > 0) bitrate else lastMeta?.bitrateKbps ?: 0); val presetLower = presetName.lowercase(); val transportLower = transport.lowercase(); if (activeIsCellular && activePreset == "auto" && !legacyCellularLowApplied && transportLower != "cellular" && presetLower == "ultra") { legacyCellularLowApplied = true; shouldForceLegacyCellularLow = true; if (lastViewportSentW > 0) cellularCapW = minOf(lastViewportSentW, 2560); if (lastViewportSentH > 0) cellularCapH = minOf(lastViewportSentH, 1440) }; val changed = epoch >= 0 && currentStreamEpoch >= 0 && epoch != currentStreamEpoch; if (epoch >= 0) currentStreamEpoch = epoch; changed }; if (shouldForceLegacyCellularLow) { Log.i(DESKTOP_LOG_TAG, "cellular viewport sync: requesting auto (${cellularCapW}x${cellularCapH}) for server transport=$transport preset=$presetName"); webSocket.send(buildDesktopProfileJson("auto", cellularCapW, cellularCapH)) }; activeView()?.updateStreamFpsSerialized(myAttemptId, fps)
                            if (epochChanged) { mainHandler.post { if (connGen != myGen) return@post; armFirstFrameWatchdog(myGen, myAttemptId, webSocket, attemptFailedLatch, isCellular, isRemoteTarget, isStillJpeg) } }
                        }
                        "video_qos" -> { val fps = obj.optInt("fps", 0); val presetName = obj.optString("preset", ""); val bitrate = obj.optInt("bitrateKbps", 0); val updated = synchronized(stateLock) { if (connGen != myGen) return@runCatching; val prev = lastMeta; if (prev != null) { prev.copy(preset = presetName.ifEmpty { prev.preset }, bitrateKbps = if (bitrate > 0) bitrate else prev.bitrateKbps).also { lastMeta = it } } else { null } }; if (fps > 0) { activeView()?.updateStreamFpsSerialized(myAttemptId, fps) }; if (updated != null) { mainHandler.post { if (connGen != myGen) return@post; activeView()?.deliverMeta(updated) } } }
                        "target_state" -> { val st = obj.optString("state", "").lowercase(); val code = obj.optString("code", ""); val errMsg = obj.optString("error", ""); ai.pebble.android.data.ClientDiagnosticsLogger.log(if (st == "live") "info" else "warn", "desktop", "video target_state", mapOf("state" to st, "code" to code, "error" to errMsg)); when { st == "permission_denied" || code == DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED -> { webSocket.cancel(); emitAttemptError(myGen, myAttemptId, attemptFailedLatch, DesktopV2Protocol.ERR_SCREEN_RECORDING_DENIED, errMsg) }; st == "offline" || code == DesktopV2Protocol.ERR_TARGET_OFFLINE -> { webSocket.cancel(); emitAttemptError(myGen, myAttemptId, attemptFailedLatch, DesktopV2Protocol.ERR_TARGET_OFFLINE, errMsg) } } }
                    "error" -> { val code = obj.optString("code", ""); val msg = obj.optString("error", "stream error"); ai.pebble.android.data.ClientDiagnosticsLogger.log("error", "desktop", "video server error", mapOf("code" to code, "error" to msg)); webSocket.cancel(); emitAttemptError(myGen, myAttemptId, attemptFailedLatch, code, msg) }
                        "pong" -> {
                            val measured = synchronized(qosStatsLock) {
                                videoPingTracker.handlePong(
                                    raw = text,
                                    nowMonoMs = SystemClock.elapsedRealtime(),
                                    wallMs = System.currentTimeMillis(),
                                )
                            }
                            if (measured != null) {
                                synchronized(qosStatsLock) { lastRttMs = measured.toDouble() }
                            }
                        }
                    }
                }
            }
            override fun onMessage(webSocket: WebSocket, bytes: ByteString) { if (connGen != myGen) return; synchronized(stateLock) { if (connGen != myGen) return; lastActivityMs = SystemClock.elapsedRealtime() }; bytesCounter.addAndGet(bytes.size.toLong()); if (lease.isV2) { handleV2BinaryMessage(myGen, myAttemptId, webSocket, attemptFailedLatch, bytes) } else { handleV1BinaryMessage(myGen, myAttemptId, bytes.toByteArray()) } }
            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) { synchronized(stateLock) { if (connGen != myGen) return; attemptEnded.set(true); if (ws === webSocket) ws = null }; emitAttemptError(myGen, myAttemptId, attemptFailedLatch, "", t.message ?: "connection failed") }
            override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                synchronized(stateLock) { if (connGen != myGen) return; attemptEnded.set(true); if (ws === webSocket) ws = null }
                val classified = DesktopV2WireCore.classifySocketClose(code, reason)
                if (classified != null) {
                    ai.pebble.android.data.ClientDiagnosticsLogger.log("error", "desktop", "video ws fatal close", mapOf("code" to classified.code, "closeCode" to "$code", "error" to classified.message))
                    emitAttemptError(myGen, myAttemptId, attemptFailedLatch, classified.code, classified.message)
                    return
                }
                emitAttemptError(myGen, myAttemptId, attemptFailedLatch, "", reason.ifBlank { "closed" })
            }
        })
        val stillCurrent = synchronized(stateLock) { if (connGen == myGen && !attemptEnded.get()) { ws = socket; true } else { connGen == myGen } }; if (!stillCurrent) { socket.cancel(); return }; val connectTimeout = Runnable { val shouldFail = synchronized(stateLock) { connGen == myGen && !wsOpened }; if (shouldFail) { socket.cancel(); emitAttemptError(myGen, myAttemptId, attemptFailedLatch, DesktopV2Protocol.ERR_STREAM_TIMEOUT, "connect timeout") } }; connectTimeoutRunnable = connectTimeout; val connectTimeoutMs = if (isCellular) CELLULAR_CONNECT_TIMEOUT_MS else DesktopV2Protocol.WS_CONNECT_TIMEOUT_MS; mainHandler.postDelayed(connectTimeout, connectTimeoutMs)
    }
    private fun armFirstFrameWatchdog(myGen: Long, myAttemptId: Long, socket: WebSocket, attemptFailedLatch: AtomicBoolean, isCellular: Boolean = false, isRemoteTarget: Boolean = false, isStillJpeg: Boolean = false) { synchronized(stateLock) { if (connGen == myGen) needsFrameMainNotify = true }; firstFrameWatchdogRunnable?.let { mainHandler.removeCallbacks(it) }; val task = Runnable { if (connGen != myGen) return@Runnable; socket.cancel(); emitAttemptError(myGen, myAttemptId, attemptFailedLatch, DesktopV2Protocol.ERR_STREAM_TIMEOUT, "first frame timeout") }; firstFrameWatchdogRunnable = task; val watchdogMs = when { isCellular -> CELLULAR_FIRST_FRAME_WATCHDOG_MS; isRemoteTarget -> maxOf(DesktopV2Protocol.FIRST_FRAME_WATCHDOG_MS, if (isStillJpeg) 8_000L else 6_000L); else -> DesktopV2Protocol.FIRST_FRAME_WATCHDOG_MS }; mainHandler.postDelayed(task, watchdogMs) }
    private fun startV2PingLoop(myGen: Long, myAttemptId: Long, socket: WebSocket, attemptFailedLatch: AtomicBoolean) {
        pingRunnable?.let { mainHandler.removeCallbacks(it) }
        val pingIntervalMs = minOf(DesktopV2Protocol.PING_INTERVAL_MS, 2_000L)
        val task = object : Runnable {
            override fun run() { if (connGen != myGen) return; val now = SystemClock.elapsedRealtime(); val idleMs = synchronized(stateLock) { if (connGen != myGen || ws !== socket) return; now - lastActivityMs }; if (idleMs > DesktopV2Protocol.PONG_TIMEOUT_MS) { socket.cancel(); emitAttemptError(myGen, myAttemptId, attemptFailedLatch, DesktopV2Protocol.ERR_STREAM_TIMEOUT, "pong timeout"); return }; val ping = synchronized(qosStatsLock) { videoPingTracker.nextPing(nowMonoMs = now, wallMs = System.currentTimeMillis()) }; socket.send(ping.payload); mainHandler.postDelayed(this, pingIntervalMs) }
        }
        pingRunnable = task; mainHandler.postDelayed(task, pingIntervalMs)
    }
    private fun handleV2BinaryMessage(myGen: Long, myAttemptId: Long, webSocket: WebSocket, attemptFailedLatch: AtomicBoolean, raw: ByteString) {
        val buf = raw.asByteBuffer()
        val header = DesktopV2Protocol.parseHeader(buf); if (header == null) { webSocket.cancel(); emitAttemptError(myGen, myAttemptId, attemptFailedLatch, DesktopV2Protocol.ERR_DECODER_FAILED, "invalid v2 binary frame"); return }
        val view = synchronized(stateLock) {
            if (connGen != myGen) return; val prevMeta = lastMeta
            if (header.width > 0 && header.height > 0) {
                val lw = if (header.logicalW > 0) header.logicalW.toDouble() else header.width.toDouble()
                val lh = if (header.logicalH > 0) header.logicalH.toDouble() else header.height.toDouble()
                val metaChanged = prevMeta == null ||
                    prevMeta.imageWidth != header.width.toDouble() ||
                    prevMeta.imageHeight != header.height.toDouble() ||
                    prevMeta.logicalWidth != lw ||
                    prevMeta.logicalHeight != lh ||
                    prevMeta.logicalX != header.logicalX.toDouble() ||
                    prevMeta.logicalY != header.logicalY.toDouble()
                if (metaChanged) {
                    lastMeta = DesktopStreamMeta(imageWidth = header.width.toDouble(), imageHeight = header.height.toDouble(), logicalX = header.logicalX.toDouble(), logicalY = header.logicalY.toDouble(), logicalWidth = lw, logicalHeight = lh, preset = prevMeta?.preset.orEmpty(), bitrateKbps = prevMeta?.bitrateKbps ?: 0)
                }
            }
            if (header.streamEpoch != currentStreamEpoch) { currentStreamEpoch = header.streamEpoch }
            activeCodecLabel = when (header.codec) {
                DesktopV2Protocol.CODEC_HEVC -> "HEVC"; DesktopV2Protocol.CODEC_H264 -> "H.264"
                DesktopV2Protocol.CODEC_JPEG -> "JPEG"
                else -> activeCodecLabel
            }
            activeViewLocked()
        }
        when (header.msgType) {
            DesktopV2Protocol.MSG_TYPE_CODEC_CONFIG -> {
                val payloadLen = header.payloadLen.toInt()
                val isDupConfig = synchronized(stateLock) {
                    connGen == myGen &&
                        header.codec == lastV2ConfigCodec &&
                        header.width == lastV2ConfigW &&
                        header.height == lastV2ConfigH &&
                        DesktopV2WireCore.matchesRawCodecConfig(buf, payloadLen, lastV2ConfigRawPayload?.asByteBuffer())
                }
                if (isDupConfig) return
                val cfg = DesktopV2Protocol.parseCodecConfig(buf, offset = DesktopV2Protocol.HEADER_SIZE, length = payloadLen)
                if (cfg == null) { webSocket.cancel(); emitAttemptError(myGen, myAttemptId, attemptFailedLatch, DesktopV2Protocol.ERR_DECODER_FAILED, "invalid v2 codec config"); return }
                val rawPayloadSlice = raw.substring(DesktopV2Protocol.HEADER_SIZE, DesktopV2Protocol.HEADER_SIZE + payloadLen)
                synchronized(stateLock) {
                    if (connGen != myGen) return
                    lastV2ConfigHeader = header; lastV2Config = cfg; lastKeyIsHevc = header.isHevc; lastKeyIsV2 = true
                    lastV2ConfigCodec = header.codec; lastV2ConfigW = header.width; lastV2ConfigH = header.height; lastV2ConfigRawPayload = rawPayloadSlice
                }
                view?.enqueueV2CodecConfig(myAttemptId, header, cfg)
            }
            DesktopV2Protocol.MSG_TYPE_VIDEO_FRAME -> { if (header.isKey) { synchronized(stateLock) { if (connGen != myGen) return; lastKeyByteString = raw; lastKeyPayload = null; lastKeyHeader = header; lastKeyIsHevc = header.isHevc; lastKeyIsV2 = true } }; view?.enqueueV2VideoFrame(attemptId = myAttemptId, header = header, raw = raw, payloadOffset = DesktopV2Protocol.HEADER_SIZE, payloadLen = header.payloadLen.toInt(), trackFrame = true) }
            DesktopV2Protocol.MSG_TYPE_STILL_JPEG -> { view?.enqueueV2StillJpeg(attemptId = myAttemptId, header = header, raw = raw.toByteArray(), payloadOffset = DesktopV2Protocol.HEADER_SIZE, payloadLen = header.payloadLen.toInt()) }
        }
    }
    private fun handleV1BinaryMessage(myGen: Long, myAttemptId: Long, raw: ByteArray) { if (raw.size < 2) return; val kind = raw[0].toInt() and 0xFF; if (kind != 0x02 && kind != 0x03 && kind != 0x04 && kind != 0x05) return; val isKey = kind == 0x02 || kind == 0x04; val isHevc = kind == 0x04 || kind == 0x05; if (isKey) { cacheV1KeyPacket(myGen, raw.copyOfRange(1, raw.size), isHevc) }; val view = synchronized(stateLock) { if (connGen != myGen) return; activeCodecLabel = if (isHevc) "HEVC" else "H.264"; activeViewLocked() }; view?.enqueueV1Packet(myAttemptId, raw, isKey = isKey, isHevc = isHevc, trackFrame = true, offset = 1, length = raw.size - 1) }
    internal fun notifyFrameRendered(attemptId: Long, isIdleHeartbeat: Boolean, codecLabel: String) {
        var shouldPostToMain = false
        val snap = synchronized(stateLock) {
            if (activeAttemptId != attemptId) return
            if (!isIdleHeartbeat && activeTrackFps) { frameCounter.incrementAndGet() }
            val wasConnected = connected
            val nowMs = SystemClock.elapsedRealtime()
            val firstMs = if (!wasConnected && attemptStartedAtMs > 0L) (nowMs - attemptStartedAtMs).coerceAtLeast(0L) else -1L
            val isV2Now = activeIsV2
            connected = true
            hadFirstFrame = true
            lastActiveDecodeTickMs = nowMs
            if (codecLabel.isNotEmpty()) activeCodecLabel = codecLabel
            val codecChanged = activeCodecLabel != lastNotifiedCodecLabel
            if (firstMs >= 0L) {
                val hwDecode = !activeCodecLabel.equals("JPEG", ignoreCase = true)
                ai.pebble.android.data.ClientDiagnosticsLogger.log(if (firstMs >= 1500L) "warn" else "info", "perf", "video_first_frame (${firstMs}ms)", mapOf("firstFrameMs" to firstMs.toString(), "codec" to activeCodecLabel, "hwDecode" to hwDecode.toString(), "transport" to activeTransport, "v2" to isV2Now.toString()))
            }
            if (!wasConnected || codecChanged || needsFrameMainNotify || (nowMs - lastFrameMainNotifyMs) >= 5_000L) {
                shouldPostToMain = true
                needsFrameMainNotify = false
                lastNotifiedCodecLabel = activeCodecLabel
                lastFrameMainNotifyMs = nowMs
            }
            Triple(activeViewLocked(), !wasConnected, activeCodecLabel)
        }
        if (!shouldPostToMain) return
        mainHandler.post {
            val isCurrent = synchronized(stateLock) { activeAttemptId == attemptId }
            if (!isCurrent) return@post
            firstFrameWatchdogRunnable?.let { mainHandler.removeCallbacks(it) }
            firstFrameWatchdogRunnable = null
            val view = snap.first ?: activeView()
            if (snap.second) { view?.deliverStatus(true, frameCounter.get(), 0) }
            view?.deliverFrameRendered(attemptId, isIdleHeartbeat, snap.third)
        }
    }
    internal fun notifyDecoderError(attemptId: Long, message: String) { val snap = synchronized(stateLock) { if (activeAttemptId != attemptId) return; needsFrameMainNotify = true; val preFirst = !hadFirstFrame; val latch = activeAttemptFailedLatch; val sock = if (preFirst) ws else null; Triple(preFirst, latch, sock) }; if (snap.first) { if (!snap.second.compareAndSet(false, true)) return; snap.third?.cancel(); mainHandler.post { val isCurrent = synchronized(stateLock) { activeAttemptId == attemptId }; if (!isCurrent) return@post; cancelWatchdogs(); val view = activeView(); view?.deliverStatus(false, 0, 0); view?.deliverStreamError(attemptId, DesktopV2Protocol.ERR_DECODER_FAILED, message, true) } } else { requestKeyframe(); mainHandler.post { val isCurrent = synchronized(stateLock) { activeAttemptId == attemptId }; if (!isCurrent) return@post; activeView()?.deliverDecodeError(attemptId, message) } } }; private fun emitAttemptError(myGen: Long, myAttemptId: Long, attemptFailedLatch: AtomicBoolean, code: String, msg: String) { if (!attemptFailedLatch.compareAndSet(false, true)) return; Log.w(DESKTOP_LOG_TAG, "stream_error attempt=$myAttemptId code=$code msg=$msg"); val preFirstFrame = synchronized(stateLock) { if (connGen != myGen) return; val pre = !hadFirstFrame; connected = false; pre }; mainHandler.post { if (connGen != myGen) return@post; cancelWatchdogs(); val view = activeView(); view?.deliverStatus(false, 0, 0); view?.deliverStreamError(myAttemptId, code, msg, preFirstFrame) } }
    private fun cacheV1KeyPacket(myGen: Long, payload: ByteArray, isHevc: Boolean) { val ps = extractV1ParameterSets(payload, isHevc); synchronized(stateLock) { if (connGen != myGen) return; lastKeyPayload = payload; lastKeyIsHevc = isHevc; lastKeyIsV2 = false; if (ps.vps != null) lastVps = ps.vps; if (ps.sps != null) lastSps = ps.sps; if (ps.pps != null) lastPps = ps.pps } }
}
class H264StreamController {
    internal var streamHub: DesktopStreamHub? = null; fun sendInput(event: Map<String, Any?>) { streamHub?.sendInput(mapToJsonObject(event).toString()) }; fun requestKeyframe() { streamHub?.requestKeyframe() }; fun captureBitmap(): Bitmap? = streamHub?.captureBitmap()
}
@Composable fun H264SurfaceView(url: String, token: String, streamKey: String = url, preset: String = "auto", isV2: Boolean = false, attemptId: Long = 0L, active: Boolean = true, trackFps: Boolean = true, reconnectGen: Int = 0, owner: DesktopStreamOwner = DesktopStreamOwner.STAGE, streamHub: DesktopStreamHub? = null, controller: H264StreamController? = null, onWsOpen: (attemptId: Long) -> Unit = {}, onFrameRendered: (attemptId: Long, isIdleHeartbeat: Boolean, activeCodec: String) -> Unit = { _, _, _ -> }, onMeta: (DesktopStreamMeta) -> Unit = {}, onStatus: (connected: Boolean, fps: Int, bitrateKbps: Int) -> Unit = { _, _, _ -> }, onStreamError: (attemptId: Long, code: String, error: String, preFirstFrame: Boolean) -> Unit = { _, _, _, _ -> }, onDecodeError: (attemptId: Long, error: String) -> Unit = { _, _ -> }, modifier: Modifier = Modifier) { Unit;
    val internalCtrl = remember { controller ?: H264StreamController() }; val resolvedHub = remember(streamHub) { streamHub ?: DesktopStreamHub() }; val ownHub = streamHub == null; internalCtrl.streamHub = resolvedHub; DisposableEffect(resolvedHub, owner) { onDispose { resolvedHub.releaseLease(owner, immediate = ownHub, clearFrames = ownHub); if (ownHub) { resolvedHub.stopNow(clearFrames = true) } } }; AndroidView(modifier = modifier, factory = { ctx -> H264NativeSurfaceView(ctx, resolvedHub, owner).also { view -> view.onWsOpen = onWsOpen; view.onFrameRendered = onFrameRendered; view.onMeta = onMeta; view.onStatus = onStatus; view.onStreamError = onStreamError; view.onDecodeError = onDecodeError; view.updateConfig(streamKey, url, token, preset, isV2, attemptId, active, trackFps, reconnectGen) } }, update = { view -> view.onWsOpen = onWsOpen; view.onFrameRendered = onFrameRendered; view.onMeta = onMeta; view.onStatus = onStatus; view.onStreamError = onStreamError; view.onDecodeError = onDecodeError; view.updateConfig(streamKey, url, token, preset, isV2, attemptId, active, trackFps, reconnectGen) })
}
internal class H264NativeSurfaceView(context: Context, private val hub: DesktopStreamHub, private val owner: DesktopStreamOwner) : FrameLayout(context), TextureView.SurfaceTextureListener {
    private data class PendingStillJpeg(val attemptId: Long, val header: DesktopV2FrameHeader, val raw: ByteArray, val payloadOffset: Int, val payloadLen: Int)
    var onWsOpen: ((Long) -> Unit)? = null
    var onFrameRendered: ((Long, Boolean, String) -> Unit)? = null
    var onMeta: ((DesktopStreamMeta) -> Unit)? = null
    var onStatus: ((Boolean, Int, Int) -> Unit)? = null
    var onStreamError: ((Long, String, String, Boolean) -> Unit)? = null
    var onDecodeError: ((Long, String) -> Unit)? = null

    private val textureView = TextureView(context)
    private val jpegImageView = ImageView(context).apply { scaleType = ImageView.ScaleType.FIT_CENTER; visibility = View.GONE }
    private val mainHandler = Handler(Looper.getMainLooper())
    private val stillJpegLock = Any()
    private var latestStillJpeg: PendingStillJpeg? = null
    private var stillJpegScheduled: Boolean = false
    private val stillJpegGen = AtomicLong(0L)
    private var stillJpegExecutor: java.util.concurrent.ExecutorService? = null
    @Volatile private var activeAttemptId: Long = 0L
    private var vps: ByteArray? = null
    private var sps: ByteArray? = null
    private var pps: ByteArray? = null
    private var showingStillJpeg: Boolean = false
    private var uiVideoW: Int = 0
    private var uiVideoH: Int = 0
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
    private val transformMatrix = Matrix()

    private val decoder = PebbleAsyncVideoDecoder(
        listener = object : PebbleAsyncVideoDecoder.Listener {
            override fun onFrameRendered(
                sessionId: Long,
                width: Int,
                height: Int,
                codecLabel: String,
                isIdleHeartbeat: Boolean,
            ) {
                stillJpegGen.incrementAndGet()
                if (showingStillJpeg) {
                    showingStillJpeg = false
                    mainHandler.post {
                        jpegImageView.visibility = View.GONE
                        jpegImageView.setImageDrawable(null)
                    }
                }
                hub.notifyFrameRendered(sessionId, isIdleHeartbeat = isIdleHeartbeat, codecLabel = codecLabel)
            }

            override fun onVideoSizeChanged(width: Int, height: Int) {
                mainHandler.post {
                    if (uiVideoW != width || uiVideoH != height) {
                        uiVideoW = width
                        uiVideoH = height
                        updateTextureTransform()
                    }
                }
            }

            override fun onDecodeError(sessionId: Long, message: String) {
                hub.notifyDecoderError(sessionId, message)
            }

            override fun onRequestKeyframe() {
                hub.requestKeyframe()
            }

            override fun onDecodeLatencySample(decodeMs: Double) {
                hub.recordDecodeSample(decodeMs)
            }

            override fun onFramesDropped(count: Int) {
                hub.recordDroppedFrames(count)
            }

            override fun onQueueDepthChanged(depth: Int) {
                hub.updateQueueDepth(depth)
            }
        },
        threadName = "pebble-video-decode",
        logTag = DESKTOP_LOG_TAG,
        maxPendingFrames = MAX_PENDING_DECODE_FRAMES,
    )

    init {
        textureView.surfaceTextureListener = this
        addView(textureView, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
        addView(jpegImageView, LayoutParams(LayoutParams.MATCH_PARENT, LayoutParams.MATCH_PARENT))
        decoder.ensureDecodeHandler()
        hub.attachView(owner, this)
    }

    fun deliverWsOpen(openAttemptId: Long) { onWsOpen?.invoke(openAttemptId) }
    fun deliverFrameRendered(frameAttemptId: Long, isIdleHeartbeat: Boolean, activeCodec: String) { onFrameRendered?.invoke(frameAttemptId, isIdleHeartbeat, activeCodec) }
    fun deliverStatus(connected: Boolean, fps: Int, bitrateKbps: Int = 0) { if (lastReportedConnected == connected && lastReportedFps == fps && lastReportedBitrateKbps == bitrateKbps) return; lastReportedConnected = connected; lastReportedFps = fps; lastReportedBitrateKbps = bitrateKbps; onStatus?.invoke(connected, fps, bitrateKbps) }
    fun deliverMeta(meta: DesktopStreamMeta) { uiVideoW = meta.imageWidth.toInt(); uiVideoH = meta.imageHeight.toInt(); updateTextureTransform(); onMeta?.invoke(meta) }
    fun deliverStreamError(errAttemptId: Long, code: String, msg: String, preFirstFrame: Boolean) { onStreamError?.invoke(errAttemptId, code, msg, preFirstFrame) }
    fun deliverDecodeError(errAttemptId: Long, msg: String) { onDecodeError?.invoke(errAttemptId, msg) }

    fun beginAttempt(nextAttemptId: Long) {
        activeAttemptId = nextAttemptId
        stillJpegGen.incrementAndGet()
        synchronized(stillJpegLock) { latestStillJpeg = null }
        decoder.beginSession(nextAttemptId)
        decoder.postOnDecodeThread {
            vps = null; sps = null; pps = null
        }
    }

    fun markNeedKeyframe() {
        decoder.markNeedKeyframe()
    }

    fun captureBitmap(): Bitmap? = runCatching {
        if (showingStillJpeg) {
            (jpegImageView.drawable as? android.graphics.drawable.BitmapDrawable)?.bitmap?.copy(Bitmap.Config.ARGB_8888, false)
        } else if (textureView.isAvailable) {
            textureView.bitmap
        } else {
            null
        }
    }.getOrNull()

    fun applyMetaSerialized(metaAttemptId: Long, meta: DesktopStreamMeta, fps: Int) {
        decoder.setStreamFps(metaAttemptId, if (fps > 0) fps else 60)
        decoder.updateVideoDimensions(metaAttemptId, meta.imageWidth.toInt(), meta.imageHeight.toInt(), requireKeyframeOnChange = true)
        decoder.postOnDecodeThread {
            if (metaAttemptId != activeAttemptId) return@postOnDecodeThread
            mainHandler.post { deliverMeta(meta) }
        }
    }

    fun updateStreamFpsSerialized(fpsAttemptId: Long, fps: Int) {
        if (fps > 0) decoder.setStreamFps(fpsAttemptId, fps)
    }

    fun seedV1ParameterSets(seedAttemptId: Long, initVps: ByteArray?, initSps: ByteArray?, initPps: ByteArray?) {
        decoder.postOnDecodeThread {
            if (seedAttemptId != activeAttemptId) return@postOnDecodeThread
            if (initVps != null) vps = initVps
            if (initSps != null) sps = initSps
            if (initPps != null) pps = initPps
        }
    }

    fun enqueueV2CodecConfig(cfgAttemptId: Long, header: DesktopV2FrameHeader, config: DesktopV2CodecConfig) {
        val csd = DesktopV2Protocol.buildMediaCodecCsd(config, isHevc = header.isHevc)
        if (csd == null) {
            hub.notifyDecoderError(cfgAttemptId, "missing parameter sets in CodecConfig")
            return
        }
        decoder.updateCodecConfig(
            sessionId = cfgAttemptId,
            isHevc = header.isHevc,
            width = if (header.width > 0) header.width else 1280,
            height = if (header.height > 0) header.height else 720,
            newCsd0 = csd.first,
            newCsd1 = csd.second,
            configureImmediately = false,
        )
        header.toStreamMeta()?.let { meta ->
            mainHandler.post { deliverMeta(meta) }
        }
    }

    fun enqueueV2VideoFrame(attemptId: Long, header: DesktopV2FrameHeader, raw: ByteString, payloadOffset: Int, payloadLen: Int, trackFrame: Boolean) {
        decoder.enqueueFrame(
            sessionId = attemptId,
            raw = null,
            buffer = raw.asByteBuffer(),
            offset = payloadOffset,
            length = payloadLen,
            width = header.width,
            height = header.height,
            isKey = header.isKey,
            isHevc = header.isHevc,
            isLengthPrefixed = true,
            isIdleHeartbeat = header.isIdleHeartbeat,
            isDiscontinuity = header.isDiscontinuity,
            ptsUs = header.ptsUs,
            trackFrame = trackFrame,
        )
    }

    fun enqueueV2VideoFrame(attemptId: Long, header: DesktopV2FrameHeader, raw: ByteArray, payloadOffset: Int, payloadLen: Int, trackFrame: Boolean) {
        decoder.enqueueFrame(
            sessionId = attemptId,
            raw = raw,
            buffer = null,
            offset = payloadOffset,
            length = payloadLen,
            width = header.width,
            height = header.height,
            isKey = header.isKey,
            isHevc = header.isHevc,
            isLengthPrefixed = true,
            isIdleHeartbeat = header.isIdleHeartbeat,
            isDiscontinuity = header.isDiscontinuity,
            ptsUs = header.ptsUs,
            trackFrame = trackFrame,
        )
    }

    private fun ensureStillJpegExecutorLocked(): java.util.concurrent.ExecutorService {
        val existing = stillJpegExecutor
        if (existing != null && !existing.isShutdown) return existing
        return java.util.concurrent.Executors.newSingleThreadExecutor { runnable ->
            Thread(runnable, "pebble-still-jpeg").apply { isDaemon = true }
        }.also { stillJpegExecutor = it }
    }

    fun enqueueV2StillJpeg(attemptId: Long, header: DesktopV2FrameHeader, raw: ByteArray, payloadOffset: Int, payloadLen: Int) {
        val execToRun: java.util.concurrent.ExecutorService?
        synchronized(stillJpegLock) {
            if (latestStillJpeg != null) { hub.recordDroppedFrames(1) }
            latestStillJpeg = PendingStillJpeg(attemptId, header, raw, payloadOffset, payloadLen)
            if (!stillJpegScheduled) {
                stillJpegScheduled = true
                execToRun = ensureStillJpegExecutorLocked()
            } else {
                execToRun = null
            }
        }
        if (execToRun != null) {
            runCatching { execToRun.execute { drainStillJpegOnWorkerThread() } }.onFailure {
                synchronized(stillJpegLock) { stillJpegScheduled = false }
            }
        }
    }

    private fun drainStillJpegOnWorkerThread() {
        while (true) {
            val item = synchronized(stillJpegLock) {
                val next = latestStillJpeg
                latestStillJpeg = null
                if (next == null) { stillJpegScheduled = false }
                next
            } ?: return
            if (item.attemptId != activeAttemptId) continue
            val genBeforeDecode = stillJpegGen.get()
            val t0 = SystemClock.elapsedRealtimeNanos()
            val bmp: Bitmap? = runCatching { BitmapFactory.decodeByteArray(item.raw, item.payloadOffset, item.payloadLen) }.getOrNull()
            val decodeMs = (SystemClock.elapsedRealtimeNanos() - t0) / 1_000_000.0
            if (bmp == null) { hub.notifyDecoderError(item.attemptId, "failed to decode StillJPEG frame"); continue }
            hub.recordDecodeSample(decodeMs)
            if (item.attemptId != activeAttemptId || stillJpegGen.get() != genBeforeDecode) {
                bmp.recycle()
                continue
            }
            val header = item.header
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
                if (item.attemptId != activeAttemptId || stillJpegGen.get() != genBeforeDecode) {
                    bmp.recycle()
                    return@post
                }
                jpegImageView.setImageBitmap(bmp)
                if (jpegImageView.visibility != View.VISIBLE) { jpegImageView.visibility = View.VISIBLE }
                deliverMeta(meta)
            }
            hub.notifyFrameRendered(item.attemptId, header.isIdleHeartbeat, "JPEG")
        }
    }

    fun enqueueV1Packet(attemptId: Long, data: ByteArray, isKey: Boolean, isHevc: Boolean, trackFrame: Boolean, offset: Int = 0, length: Int = data.size - offset) {
        decoder.postOnDecodeThread {
            if (attemptId != activeAttemptId) return@postOnDecodeThread
            val ps = extractV1ParameterSets(data, isHevc, offset = offset, length = length)
            if (ps.naluCount == 0) return@postOnDecodeThread
            var csdUpdated = false
            if (ps.vps != null) { vps = ps.vps; csdUpdated = true }
            if (ps.sps != null) { sps = ps.sps; csdUpdated = true }
            if (ps.pps != null) { pps = ps.pps; csdUpdated = true }
            if (csdUpdated || isKey) {
                val curSps = sps
                val curPps = pps
                val sc = byteArrayOf(0, 0, 0, 1)
                if (curSps != null && curPps != null) {
                    val pair = if (isHevc) {
                        val curVps = vps
                        if (curVps != null) (sc + curVps + sc + curSps + sc + curPps) to null else null
                    } else {
                        (sc + curSps) to (sc + curPps)
                    }
                    if (pair != null) {
                        decoder.updateCodecConfig(
                            sessionId = attemptId,
                            isHevc = isHevc,
                            width = if (uiVideoW > 0) uiVideoW else 1280,
                            height = if (uiVideoH > 0) uiVideoH else 720,
                            newCsd0 = pair.first,
                            newCsd1 = pair.second,
                            configureImmediately = false,
                        )
                    }
                }
            }
            decoder.enqueueFrame(
                sessionId = attemptId,
                raw = data,
                buffer = null,
                offset = offset,
                length = length,
                isKey = isKey,
                isHevc = isHevc,
                isLengthPrefixed = false,
                isIdleHeartbeat = false,
                isDiscontinuity = false,
                ptsUs = 0L,
                trackFrame = trackFrame,
            )
        }
    }

    fun updateConfig(nextKey: String, nextUrl: String, nextToken: String, nextPreset: String, nextIsV2: Boolean, nextAttemptId: Long, nextActive: Boolean, nextTrackFps: Boolean = true, nextReconnectGen: Int = 0) {
        streamKey = nextKey; url = nextUrl; token = nextToken; preset = nextPreset.ifBlank { "auto" }; isV2 = nextIsV2; attemptId = nextAttemptId; active = nextActive; trackFps = nextTrackFps; reconnectGen = nextReconnectGen
        hub.updateLease(owner = owner, streamKey = streamKey, url = url, token = token, preset = preset, isV2 = isV2, attemptId = attemptId, active = active, trackFps = trackFps, reconnectGen = reconnectGen)
    }

    fun resetDecoder(clearStillFrame: Boolean = false) {
        stillJpegGen.incrementAndGet()
        synchronized(stillJpegLock) { latestStillJpeg = null }
        decoder.reset()
        decoder.postOnDecodeThreadIfAlive {
            vps = null; sps = null; pps = null
            if (clearStillFrame) showingStillJpeg = false
        }
        if (clearStillFrame) {
            mainHandler.post {
                jpegImageView.setImageDrawable(null)
                jpegImageView.visibility = View.GONE
            }
        }
    }

    override fun onSurfaceTextureAvailable(st: SurfaceTexture, width: Int, height: Int) {
        val newSurface = Surface(st)
        updateTextureTransform(width, height)
        decoder.attachSurface(newSurface)
        hub.attachView(owner, this)
        hub.updateLease(owner = owner, streamKey = streamKey, url = url, token = token, preset = preset, isV2 = isV2, attemptId = attemptId, active = active, trackFps = trackFps, reconnectGen = reconnectGen)
    }

    override fun onSurfaceTextureSizeChanged(st: SurfaceTexture, width: Int, height: Int) {
        updateTextureTransform(width, height)
        hub.updateViewportSize(width, height)
    }

    override fun onSurfaceTextureDestroyed(st: SurfaceTexture): Boolean {
        hub.detachView(owner, this)
        return decoder.detachSurface(st)
    }

    override fun onSurfaceTextureUpdated(st: SurfaceTexture) = Unit

    override fun onAttachedToWindow() {
        super.onAttachedToWindow()
        decoder.ensureDecodeHandler()
        if (textureView.isAvailable) {
            val st = textureView.surfaceTexture
            if (st != null) {
                updateTextureTransform(textureView.width, textureView.height)
                decoder.attachSurface(Surface(st), onlyIfMissing = true)
            }
        }
        hub.attachView(owner, this)
    }

    override fun onDetachedFromWindow() {
        stillJpegGen.incrementAndGet()
        synchronized(stillJpegLock) {
            latestStillJpeg = null
            stillJpegScheduled = false
            stillJpegExecutor?.shutdownNow()
            stillJpegExecutor = null
        }
        hub.detachView(owner, this)
        decoder.shutdown()
        super.onDetachedFromWindow()
    }

    private fun updateTextureTransform(viewW: Int = textureView.width, viewH: Int = textureView.height) {
        if (PebbleAsyncVideoDecoder.computeAspectFitMatrix(viewW, viewH, uiVideoW, uiVideoH, transformMatrix)) {
            textureView.setTransform(transformMatrix)
        }
    }
}
private fun nullableBytesEqual(a: ByteArray?, b: ByteArray?): Boolean =
    when {
        a == null && b == null -> true
        a != null && b != null -> a.contentEquals(b)
        else -> false
    }
internal fun resolveDesktopViewportCap(widthPixels: Int, heightPixels: Int, preset: String, isCellular: Boolean): Pair<Int, Int> {
    val cleanPreset = preset.trim().lowercase()
    val longSide = maxOf(widthPixels, heightPixels)
    val shortSide = minOf(widthPixels, heightPixels)
    if (cleanPreset == "ultra") {
        val maxW = if (longSide > 3840) minOf(longSide, 4096) else 3840
        return maxW to 2160
    }
    val rawMax = longSide.coerceIn(640, 2560)
    val rawMin = shortSide.coerceIn(480, 1600)
    return if (isCellular) {
        minOf(rawMax, 1920) to minOf(rawMin, 1080)
    } else {
        minOf(rawMax, 2560) to minOf(rawMin, 1600)
    }
}
internal fun computeH264MaxInputSize(width: Int, height: Int, packetSize: Int): Int =
    PebbleMediaCodecTuning.computeMaxInputSize(width, height, packetSize)
internal data class V1ParamSets(val vps: ByteArray?, val sps: ByteArray?, val pps: ByteArray?, val naluCount: Int)

internal fun buildDesktopQosFeedbackJson(
    rttMs: Double,
    decodeMs: Double,
    decodedFps: Int,
    droppedFrames: Int,
    queueDepth: Int,
): String = buildString(112) {
    append("{\"type\":\"qos_feedback\",\"rttMs\":")
    append(if (rttMs.isFinite()) rttMs else 0.0)
    append(",\"decodeMs\":")
    append(if (decodeMs.isFinite()) decodeMs else 0.0)
    append(",\"decodedFps\":")
    append(decodedFps)
    append(",\"droppedFrames\":")
    append(droppedFrames)
    append(",\"queueDepth\":")
    append(queueDepth)
    append('}')
}

internal fun buildDesktopProfileJson(
    preset: String,
    maxWidth: Int? = null,
    maxHeight: Int? = null,
): String = buildString(72) {
    append("{\"type\":\"profile\",\"preset\":\"")
    for (i in 0 until preset.length) {
        when (val ch = preset[i]) {
            '"' -> append("\\\"")
            '\\' -> append("\\\\")
            else -> if (ch >= ' ') append(ch)
        }
    }
    append('"')
    if (maxWidth != null) {
        append(",\"maxWidth\":")
        append(maxWidth)
    }
    if (maxHeight != null) {
        append(",\"maxHeight\":")
        append(maxHeight)
    }
    append('}')
}

internal fun buildDesktopInputEnvelopeJson(eventJson: String): String = buildString(eventJson.length + 28) {
    append("{\"type\":\"input\",\"event\":")
    append(eventJson)
    append('}')
}

internal fun extractV1ParameterSets(data: ByteArray, isHevc: Boolean, offset: Int = 0, length: Int = data.size - offset): V1ParamSets {
    var vps: ByteArray? = null
    var sps: ByteArray? = null
    var pps: ByteArray? = null
    var naluCount = 0
    val base = maxOf(0, offset)
    val end = minOf(data.size, offset + maxOf(0, length))
    var i = base
    var start = -1
    fun recordRange(s: Int, e: Int) {
        if (s !in base until e) return
        naluCount += 1
        val b0 = data[s].toInt()
        if (isHevc) {
            when ((b0 ushr 1) and 0x3F) {
                32 -> vps = data.copyOfRange(s, e)
                33 -> sps = data.copyOfRange(s, e)
                34 -> pps = data.copyOfRange(s, e)
            }
        } else {
            when (b0 and 0x1F) {
                7 -> sps = data.copyOfRange(s, e)
                8 -> pps = data.copyOfRange(s, e)
            }
        }
    }
    // Boyer-Moore-Horspool 3-byte stride scan anchored on 0x01 of Annex-B 00 00 01 / 00 00 00 01 start codes.
    var p = i + 2
    while (p < end) {
        val b = data[p].toInt()
        if (b == 1) {
            if (data[p - 1].toInt() == 0 && data[p - 2].toInt() == 0) {
                val scStart = if (p - 3 >= i && data[p - 3].toInt() == 0) p - 3 else p - 2
                recordRange(start, scStart)
                i = p + 1
                start = i
                p = i + 2
                continue
            }
            p += 3
        } else if (b == 0) {
            p += 1
        } else {
            p += 3
        }
    }
    recordRange(start, end)
    return V1ParamSets(vps = vps, sps = sps, pps = pps, naluCount = naluCount)
}

internal sealed interface HotVideoTextMessage {
    data class Pong(val ts: Long) : HotVideoTextMessage
    data class VideoQos(val fps: Int, val preset: String, val bitrateKbps: Int) : HotVideoTextMessage
}

internal fun tryParseHotVideoTextMessage(text: String): HotVideoTextMessage? {
    return when (DesktopV2WireCore.parseMessageTypeFast(text)?.lowercase()) {
        "pong" -> {
            val ts = DesktopV2WireCore.parsePongTsFast(text) ?: return null
            HotVideoTextMessage.Pong(ts = ts)
        }
        "video_qos" -> {
            val tel = DesktopV2WireCore.parseVideoTelemetryFast(text) ?: return null
            HotVideoTextMessage.VideoQos(
                fps = tel.fps ?: 0,
                preset = tel.preset.orEmpty(),
                bitrateKbps = tel.bitrateKbps ?: 0,
            )
        }
        else -> null
    }
}
