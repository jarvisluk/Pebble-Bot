// GENERATED FROM pebble-kit/sdk/android/pebble-desktop-ui/src/main/java/ai/pebble/desktop/PebbleAsyncVideoDecoder.kt
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-android-desktop.sh to update.

package ai.pebble.android.ui.desktop

import android.graphics.Matrix
import android.graphics.SurfaceTexture
import android.media.MediaCodec
import android.media.MediaFormat
import android.os.Handler
import android.os.HandlerThread
import android.os.Process
import android.os.SystemClock
import android.util.Log
import android.view.Surface
import java.nio.ByteBuffer
import java.util.ArrayDeque

/**
 * Canonical async [MediaCodec.Callback] hardware video decode engine shared by both
 * `bot-hub` (`H264SurfaceView`) and `pebble-remote-desktop` (`HardwareVideoSurface`).
 *
 * Combines:
 * - Non-blocking async `MediaCodec.setCallback` on a dedicated `HandlerThread` (zero `dequeueInputBuffer` polling)
 * - 3-stage vendor low-latency + `KEY_OPERATING_RATE` fallback via [PebbleMediaCodecTuning]
 * - Zero-allocation [PendingVideoFrame] object pooling (cap 16) + zero-copy [ByteBuffer] Annex-B conversion
 * - Per-PTS `queuedInputTimeNs` decode latency telemetry + keyframe request on severe backlog
 * - Crop-rect aware output dimension reporting with zero steady-state main-thread hops
 */
class PebbleAsyncVideoDecoder(
    private val listener: Listener,
    private val threadName: String = "pebble-video-decode",
    private val logTag: String = "PebbleVideoDecoder",
    private val maxPendingFrames: Int = DEFAULT_MAX_PENDING_FRAMES,
) {
    interface Listener {
        /**
         * Invoked on the decode thread immediately after a frame is released to the [Surface].
         * Callers should avoid posting to the main thread on steady-state frames.
         */
        fun onFrameRendered(
            sessionId: Long,
            width: Int,
            height: Int,
            codecLabel: String,
            isIdleHeartbeat: Boolean,
        )

        /**
         * Invoked on the decode thread only when the visible output video dimensions change
         * (including crop-rect updates from `onOutputFormatChanged`).
         */
        fun onVideoSizeChanged(width: Int, height: Int)

        /**
         * Invoked on the decode thread when MediaCodec configuration or decoding fails.
         */
        fun onDecodeError(sessionId: Long, message: String)

        fun onRequestKeyframe() {}
        fun onDecodeLatencySample(decodeMs: Double) {}
        fun onFramesDropped(count: Int) {}
        fun onQueueDepthChanged(depth: Int) {}
    }

    private class PendingVideoFrame(
        var sessionId: Long = 0L,
        var raw: ByteArray? = null,
        var buffer: ByteBuffer? = null,
        var offset: Int = 0,
        var length: Int = 0,
        var width: Int = 0,
        var height: Int = 0,
        var isKey: Boolean = false,
        var isHevc: Boolean = false,
        var isLengthPrefixed: Boolean = true,
        var isIdleHeartbeat: Boolean = false,
        var isDiscontinuity: Boolean = false,
        var ptsUs: Long = 0L,
        var trackFrame: Boolean = true,
    )

    private val threadLock = Any()
    private var decodeThread: HandlerThread? = null
    @Volatile
    private var decodeHandler: Handler? = null
    @Volatile
    private var isShutdown: Boolean = false

    private val frameQueueLock = Any()
    private val pendingFrames = ArrayDeque<PendingVideoFrame>(16)
    private val pendingFramePool = ArrayDeque<PendingVideoFrame>(16)
    private var drainScheduled: Boolean = false
    @Volatile
    private var shedUntilKeyframe: Boolean = false
    private val drainRunnable = Runnable { processIncomingFramesOnDecodeThread() }

    // Decode-thread-only state
    private var surface: Surface? = null
    private var codec: MediaCodec? = null
    private var codecSessionId: Long = -1L
    @Volatile
    private var activeSessionId: Long = 0L
    private val availableInputIndices = ArrayDeque<Int>(16)
    private val readyToFeedFrames = ArrayDeque<PendingVideoFrame>(16)
    // Zero-allocation primitive ring table for per-PTS decode latency & idle
    // tracking on 120Hz streams (replaces boxed LinkedHashMap<Long, Long> +
    // HashSet<Long> which allocated 3+ GC objects per frame).
    private val ptsTrackCap = 64
    private val ptsTrackPts = LongArray(ptsTrackCap)
    private val ptsTrackTimeNs = LongArray(ptsTrackCap)
    private val ptsTrackIdle = BooleanArray(ptsTrackCap)
    private val ptsTrackValid = BooleanArray(ptsTrackCap)
    private var ptsTrackCursor = 0
    private var lastReportedQueueDepth = -1
    private var pendingKeyFrame: PendingVideoFrame? = null

    private fun recordQueuedPts(ptsUs: Long, enqNs: Long, isIdle: Boolean) {
        val idx = ptsTrackCursor
        ptsTrackCursor = (idx + 1) and (ptsTrackCap - 1)
        ptsTrackPts[idx] = ptsUs
        ptsTrackTimeNs[idx] = enqNs
        ptsTrackIdle[idx] = isIdle
        ptsTrackValid[idx] = true
    }

    private fun consumeQueuedPts(ptsUs: Long): Long {
        for (i in 0 until ptsTrackCap) {
            if (ptsTrackValid[i] && ptsTrackPts[i] == ptsUs) {
                ptsTrackValid[i] = false
                val enqNs = ptsTrackTimeNs[i]
                return if (ptsTrackIdle[i]) -enqNs else enqNs
            }
        }
        return 0L
    }

    private fun clearQueuedPts() {
        ptsTrackValid.fill(false)
        ptsTrackCursor = 0
    }

    private fun reportQueueDepth(depth: Int) {
        if (depth != lastReportedQueueDepth) {
            lastReportedQueueDepth = depth
            listener.onQueueDepthChanged(depth)
        }
    }

    private var csd0: ByteArray? = null
    private var csd1: ByteArray? = null
    private var pendingCodecIsHevc: Boolean = false
    private var configuredCodec: String = ""
    private var configuredCsd0: ByteArray? = null
    private var configuredCsd1: ByteArray? = null
    private var configuredW: Int = 0
    private var configuredH: Int = 0
    private var configuredMaxInputSize: Int = 0
    private var needKeyframe: Boolean = true
    private var decodeVideoW: Int = 0
    private var decodeVideoH: Int = 0
    private var reportedVideoW: Int = 0
    private var reportedVideoH: Int = 0
    private var streamFps: Int = 60
    private var syntheticPtsUs: Long = 0L

    fun ensureDecodeHandler(): Handler {
        decodeHandler?.let { existing ->
            if (!isShutdown) return existing
        }
        return synchronized(threadLock) {
            val existing = decodeHandler
            val thread = decodeThread
            if (existing != null && thread != null && thread.isAlive) {
                return@synchronized existing
            }
            isShutdown = false
            val nextThread = HandlerThread(threadName, Process.THREAD_PRIORITY_DISPLAY).apply { start() }
            val nextHandler = Handler(nextThread.looper)
            decodeThread = nextThread
            decodeHandler = nextHandler
            nextHandler
        }
    }

    fun postOnDecodeThread(block: () -> Unit) {
        if (isShutdown) return
        ensureDecodeHandler().post(block)
    }

    fun postOnDecodeThreadIfAlive(block: () -> Unit): Boolean {
        val h = synchronized(threadLock) {
            val t = decodeThread
            if (t != null && t.isAlive) decodeHandler else null
        } ?: return false
        return h.post(block)
    }

    fun beginSession(sessionId: Long) {
        activeSessionId = sessionId
        synchronized(frameQueueLock) {
            clearIncomingQueueLocked()
            shedUntilKeyframe = false
        }
        postOnDecodeThread {
            activeSessionId = sessionId
            resetDecoderStateOnDecodeThread()
        }
    }

    fun setStreamFps(sessionId: Long, fps: Int) {
        if (fps <= 0) return
        postOnDecodeThread {
            if (sessionId != activeSessionId) return@postOnDecodeThread
            streamFps = fps
        }
    }

    fun updateVideoDimensions(sessionId: Long, width: Int, height: Int, requireKeyframeOnChange: Boolean = true) {
        if (width <= 0 || height <= 0) return
        postOnDecodeThread {
            if (sessionId != activeSessionId) return@postOnDecodeThread
            decodeVideoW = width
            decodeVideoH = height
            if (requireKeyframeOnChange && configuredW > 0 && configuredH > 0 && (configuredW != width || configuredH != height)) {
                needKeyframe = true
            }
        }
    }

    fun markNeedKeyframe() {
        synchronized(frameQueueLock) {
            clearIncomingQueueLocked()
            shedUntilKeyframe = true
        }
        postOnDecodeThread {
            needKeyframe = true
            clearReadyQueueOnDecodeThread()
            listener.onQueueDepthChanged(0)
        }
    }

    fun reset() {
        synchronized(frameQueueLock) {
            clearIncomingQueueLocked()
            shedUntilKeyframe = false
        }
        postOnDecodeThreadIfAlive {
            resetDecoderStateOnDecodeThread()
        }
    }

    fun attachSurface(newSurface: Surface, onlyIfMissing: Boolean = false) {
        postOnDecodeThread {
            if (onlyIfMissing && surface != null) {
                newSurface.release()
                return@postOnDecodeThread
            }
            surface?.release()
            surface = newSurface
            val replay = pendingKeyFrame
            if (replay != null && replay.sessionId == activeSessionId) {
                handleVideoFrameOnDecodeThread(replay, isReplay = true)
            } else {
                val c0 = csd0
                if (c0 != null && decodeVideoW > 0 && decodeVideoH > 0 && codec == null) {
                    configureAsyncCodecOnDecodeThread(
                        cfgSessionId = activeSessionId,
                        isHevc = pendingCodecIsHevc,
                        w = decodeVideoW,
                        h = decodeVideoH,
                        packetSize = 0,
                        newCsd0 = c0,
                        newCsd1 = csd1,
                        surf = newSurface,
                    )
                }
            }
        }
    }

    /**
     * Releases the active codec and surface on the decode thread.
     * If [surfaceTextureToRelease] is non-null and posting succeeds, returns `false` so the caller
     * can return `false` from `onSurfaceTextureDestroyed` and let the decode thread release it safely.
     */
    fun detachSurface(surfaceTextureToRelease: SurfaceTexture? = null): Boolean {
        val h = synchronized(threadLock) {
            val t = decodeThread
            if (t != null && t.isAlive) decodeHandler else null
        } ?: return true
        val posted = runCatching {
            h.post {
                releaseCodecOnlyOnDecodeThread()
                surface?.release()
                surface = null
                if (surfaceTextureToRelease != null) {
                    runCatching { surfaceTextureToRelease.release() }
                }
            }
        }.getOrDefault(false)
        return !(posted && surfaceTextureToRelease != null)
    }

    fun shutdown() {
        isShutdown = true
        synchronized(frameQueueLock) {
            clearIncomingQueueLocked()
            shedUntilKeyframe = false
        }
        val (handlerToStop, threadToQuit) = synchronized(threadLock) {
            val h = decodeHandler
            val t = decodeThread
            decodeHandler = null
            decodeThread = null
            h to t
        }
        if (handlerToStop != null && threadToQuit != null && threadToQuit.isAlive) {
            handlerToStop.removeCallbacksAndMessages(null)
            val posted = runCatching {
                handlerToStop.post {
                    resetDecoderStateOnDecodeThread()
                    surface?.release()
                    surface = null
                    runCatching { threadToQuit.quitSafely() }
                }
            }.getOrDefault(false)
            if (!posted) {
                runCatching { threadToQuit.quitSafely() }
            }
        }
    }

    fun updateCodecConfig(
        sessionId: Long,
        isHevc: Boolean,
        width: Int,
        height: Int,
        newCsd0: ByteArray,
        newCsd1: ByteArray?,
        configureImmediately: Boolean = false,
    ) {
        postOnDecodeThread {
            if (sessionId != activeSessionId) return@postOnDecodeThread
            val safeW = if (width > 0) width else if (decodeVideoW > 0) decodeVideoW else 1280
            val safeH = if (height > 0) height else if (decodeVideoH > 0) decodeVideoH else 720
            val targetCodec = if (isHevc) "hevc" else "h264"
            val changed = configuredCodec != targetCodec ||
                configuredW != safeW ||
                configuredH != safeH ||
                !newCsd0.contentEquals(csd0) ||
                !nullableBytesEqual(newCsd1, csd1)
            decodeVideoW = safeW
            decodeVideoH = safeH
            csd0 = newCsd0
            csd1 = newCsd1
            pendingCodecIsHevc = isHevc
            if (codec != null && changed) {
                releaseCodecOnlyOnDecodeThread()
                needKeyframe = true
            }
            if (configureImmediately && (changed || codec == null)) {
                val surf = surface
                if (surf != null) {
                    configureAsyncCodecOnDecodeThread(
                        cfgSessionId = sessionId,
                        isHevc = isHevc,
                        w = safeW,
                        h = safeH,
                        packetSize = 0,
                        newCsd0 = newCsd0,
                        newCsd1 = newCsd1,
                        surf = surf,
                    )
                }
            }
        }
    }

    fun enqueueFrame(
        sessionId: Long,
        raw: ByteArray? = null,
        buffer: ByteBuffer? = null,
        offset: Int,
        length: Int,
        width: Int = 0,
        height: Int = 0,
        isKey: Boolean,
        isHevc: Boolean,
        isLengthPrefixed: Boolean = true,
        isIdleHeartbeat: Boolean = false,
        isDiscontinuity: Boolean = false,
        ptsUs: Long = 0L,
        trackFrame: Boolean = true,
    ) {
        if (isShutdown || sessionId != activeSessionId) return
        var droppedCount = 0
        var requestKey = false
        var shouldSchedule = false
        synchronized(frameQueueLock) {
            if (isKey) {
                shedUntilKeyframe = false
                if (pendingFrames.isNotEmpty()) {
                    droppedCount = pendingFrames.size
                    clearIncomingQueueLocked()
                }
            } else if (shedUntilKeyframe) {
                return
            } else if (pendingFrames.size >= maxPendingFrames) {
                droppedCount = pendingFrames.size + 1
                clearIncomingQueueLocked()
                shedUntilKeyframe = true
                requestKey = true
                listener.onQueueDepthChanged(0)
            }
            if (!requestKey) {
                val frame = obtainFrameLocked(
                    sessionId = sessionId,
                    raw = raw,
                    buffer = buffer,
                    offset = offset,
                    length = length,
                    width = width,
                    height = height,
                    isKey = isKey,
                    isHevc = isHevc,
                    isLengthPrefixed = isLengthPrefixed,
                    isIdleHeartbeat = isIdleHeartbeat,
                    isDiscontinuity = isDiscontinuity,
                    ptsUs = ptsUs,
                    trackFrame = trackFrame,
                )
                pendingFrames.addLast(frame)
                shouldSchedule = !drainScheduled
                if (shouldSchedule) drainScheduled = true
            }
        }
        if (droppedCount > 0) {
            listener.onFramesDropped(droppedCount)
        }
        if (requestKey) {
            listener.onRequestKeyframe()
            return
        }
        if (shouldSchedule) {
            ensureDecodeHandler().post(drainRunnable)
        }
    }

    private fun obtainFrameLocked(
        sessionId: Long,
        raw: ByteArray?,
        buffer: ByteBuffer?,
        offset: Int,
        length: Int,
        width: Int,
        height: Int,
        isKey: Boolean,
        isHevc: Boolean,
        isLengthPrefixed: Boolean,
        isIdleHeartbeat: Boolean,
        isDiscontinuity: Boolean,
        ptsUs: Long,
        trackFrame: Boolean,
    ): PendingVideoFrame {
        val frame = pendingFramePool.pollLast() ?: PendingVideoFrame()
        frame.sessionId = sessionId
        frame.raw = raw
        frame.buffer = buffer
        frame.offset = offset
        frame.length = length
        frame.width = width
        frame.height = height
        frame.isKey = isKey
        frame.isHevc = isHevc
        frame.isLengthPrefixed = isLengthPrefixed
        frame.isIdleHeartbeat = isIdleHeartbeat
        frame.isDiscontinuity = isDiscontinuity
        frame.ptsUs = ptsUs
        frame.trackFrame = trackFrame
        return frame
    }

    private fun recycleFrameLocked(frame: PendingVideoFrame) {
        if (frame === pendingKeyFrame) return
        frame.raw = null
        frame.buffer = null
        frame.offset = 0
        frame.length = 0
        if (pendingFramePool.size < POOL_CAPACITY) {
            pendingFramePool.addLast(frame)
        }
    }

    private fun recycleFrame(frame: PendingVideoFrame) {
        synchronized(frameQueueLock) {
            recycleFrameLocked(frame)
        }
    }

    private fun clearIncomingQueueLocked() {
        while (pendingFrames.isNotEmpty()) {
            recycleFrameLocked(pendingFrames.removeFirst())
        }
        drainScheduled = false
    }

    private fun clearReadyQueueOnDecodeThread() {
        synchronized(frameQueueLock) {
            while (readyToFeedFrames.isNotEmpty()) {
                recycleFrameLocked(readyToFeedFrames.removeFirst())
            }
        }
    }

    private fun processIncomingFramesOnDecodeThread() {
        while (true) {
            val frame = synchronized(frameQueueLock) {
                if (pendingFrames.isEmpty()) {
                    drainScheduled = false
                    return
                }
                pendingFrames.removeFirst()
            }
            handleVideoFrameOnDecodeThread(frame, isReplay = false)
        }
    }

    private fun handleVideoFrameOnDecodeThread(frame: PendingVideoFrame, isReplay: Boolean) {
        if (frame.sessionId != activeSessionId) {
            if (!isReplay) recycleFrame(frame)
            return
        }
        if (frame.width > 0 && frame.height > 0) {
            decodeVideoW = frame.width
            decodeVideoH = frame.height
        }
        if (frame.ptsUs <= 0L) {
            frame.ptsUs = nextSyntheticPtsUs()
        }
        if (frame.isDiscontinuity) {
            needKeyframe = true
        }
        if (frame.isKey && !isReplay) {
            val prevKey = pendingKeyFrame
            pendingKeyFrame = frame
            if (prevKey != null && prevKey !== frame) {
                recycleFrame(prevKey)
            }
        }
        if (frame.trackFrame && needKeyframe && !frame.isKey) {
            if (!isReplay) recycleFrame(frame)
            return
        }
        val surf = surface
        if (surf == null) {
            if (!isReplay) recycleFrame(frame)
            return
        }
        val w = if (decodeVideoW > 0) decodeVideoW else 1280
        val h = if (decodeVideoH > 0) decodeVideoH else 720
        val targetCodec = if (frame.isHevc) "hevc" else "h264"
        val curCsd0 = csd0
        val curCsd1 = csd1
        val needsReconfigure = frame.isKey && curCsd0 != null && (
            codec == null ||
                codecSessionId != frame.sessionId ||
                configuredCodec != targetCodec ||
                configuredW != w ||
                configuredH != h ||
                frame.length > configuredMaxInputSize ||
                !curCsd0.contentEquals(configuredCsd0) ||
                !nullableBytesEqual(curCsd1, configuredCsd1)
            )
        if (needsReconfigure && codec != null) {
            releaseCodecOnlyOnDecodeThread()
        }
        if (codec == null) {
            val initCsd0 = curCsd0
            if (initCsd0 == null) {
                if (!isReplay) recycleFrame(frame)
                return
            }
            if (!configureAsyncCodecOnDecodeThread(
                    cfgSessionId = frame.sessionId,
                    isHevc = frame.isHevc,
                    w = w,
                    h = h,
                    packetSize = frame.length,
                    newCsd0 = initCsd0,
                    newCsd1 = curCsd1,
                    surf = surf,
                )
            ) {
                if (!isReplay) recycleFrame(frame)
                return
            }
        }
        if (frame.isKey) {
            val dropped = readyToFeedFrames.size
            if (dropped > 0) {
                clearReadyQueueOnDecodeThread()
                listener.onFramesDropped(dropped)
            }
        } else if (readyToFeedFrames.size >= maxPendingFrames) {
            val dropped = readyToFeedFrames.size + 1
            clearReadyQueueOnDecodeThread()
            if (!isReplay) recycleFrame(frame)
            needKeyframe = true
            shedUntilKeyframe = true
            listener.onFramesDropped(dropped)
            listener.onQueueDepthChanged(0)
            listener.onRequestKeyframe()
            return
        }
        readyToFeedFrames.addLast(frame)
        drainPendingInputsOnDecodeThread()
        reportQueueDepth(readyToFeedFrames.size)
    }

    private fun configureAsyncCodecOnDecodeThread(
        cfgSessionId: Long,
        isHevc: Boolean,
        w: Int,
        h: Int,
        packetSize: Int,
        newCsd0: ByteArray,
        newCsd1: ByteArray?,
        surf: Surface,
    ): Boolean {
        val handler = ensureDecodeHandler()
        var createdCodec: MediaCodec? = null
        return try {
            val mime = if (isHevc) MediaFormat.MIMETYPE_VIDEO_HEVC else MediaFormat.MIMETYPE_VIDEO_AVC
            val maxInputSize = PebbleMediaCodecTuning.computeMaxInputSize(w, h, packetSize)
            val format = PebbleMediaCodecTuning.createLowLatencyVideoFormat(
                mime = mime,
                width = w,
                height = h,
                csd0 = newCsd0,
                csd1 = newCsd1,
                maxInputSize = maxInputSize,
            )
            val mc = PebbleMediaCodecTuning.createPreferredDecoder(mime)
            createdCodec = mc
            val codecLabel = if (isHevc) "HEVC" else "H.264"
            mc.setCallback(
                object : MediaCodec.Callback() {
                    override fun onInputBufferAvailable(mcRef: MediaCodec, index: Int) {
                        if (mcRef !== codec || cfgSessionId != activeSessionId) return
                        availableInputIndices.addLast(index)
                        drainPendingInputsOnDecodeThread()
                    }

                    override fun onOutputBufferAvailable(
                        mcRef: MediaCodec,
                        index: Int,
                        info: MediaCodec.BufferInfo,
                    ) {
                        if (mcRef !== codec || cfgSessionId != activeSessionId) {
                            runCatching { mcRef.releaseOutputBuffer(index, false) }
                            return
                        }
                        val packed = consumeQueuedPts(info.presentationTimeUs)
                        val isIdle = packed < 0L
                        val enqNs = if (packed < 0L) -packed else packed
                        if (enqNs > 0L) {
                            listener.onDecodeLatencySample((SystemClock.elapsedRealtimeNanos() - enqNs) / 1_000_000.0)
                        }
                        runCatching { mcRef.releaseOutputBuffer(index, true) }
                            .onFailure { err ->
                                releaseCodecOnlyOnDecodeThread()
                                needKeyframe = true
                                listener.onDecodeError(cfgSessionId, err.message ?: "releaseOutputBuffer failed")
                                return
                            }
                        val outW = if (decodeVideoW > 0) decodeVideoW else configuredW
                        val outH = if (decodeVideoH > 0) decodeVideoH else configuredH
                        listener.onFrameRendered(
                            sessionId = cfgSessionId,
                            width = outW,
                            height = outH,
                            codecLabel = codecLabel,
                            isIdleHeartbeat = isIdle,
                        )
                    }

                    override fun onError(mcRef: MediaCodec, e: MediaCodec.CodecException) {
                        if (mcRef !== codec || cfgSessionId != activeSessionId) return
                        releaseCodecOnlyOnDecodeThread()
                        needKeyframe = true
                        listener.onDecodeError(
                            cfgSessionId,
                            e.diagnosticInfo.ifBlank { e.message ?: "MediaCodec error" },
                        )
                    }

                    override fun onOutputFormatChanged(mcRef: MediaCodec, outFormat: MediaFormat) {
                        if (mcRef !== codec || cfgSessionId != activeSessionId) return
                        val (outW, outH) = PebbleMediaCodecTuning.extractOutputDimensions(outFormat)
                        if (outW > 0 && outH > 0) {
                            decodeVideoW = outW
                            decodeVideoH = outH
                            if (reportedVideoW != outW || reportedVideoH != outH) {
                                reportedVideoW = outW
                                reportedVideoH = outH
                                listener.onVideoSizeChanged(outW, outH)
                            }
                        }
                    }
                },
                handler,
            )
            val targetFps = maxOf(60, streamFps)
            val vendorLowLatencyUsed = PebbleMediaCodecTuning.configureLowLatencyDecoder(
                codec = mc,
                format = format,
                surface = surf,
                targetFps = targetFps,
            )
            Log.i(
                logTag,
                "decoder configured name=${mc.name} codec=$codecLabel ${w}x${h} fps=$targetFps vendorLowLatency=$vendorLowLatencyUsed",
            )
            mc.start()
            codec = mc
            codecSessionId = cfgSessionId
            createdCodec = null
            configuredCodec = if (isHevc) "hevc" else "h264"
            configuredCsd0 = newCsd0.copyOf()
            configuredCsd1 = newCsd1?.copyOf()
            configuredW = w
            configuredH = h
            configuredMaxInputSize = maxInputSize
            if (reportedVideoW != w || reportedVideoH != h) {
                reportedVideoW = w
                reportedVideoH = h
                listener.onVideoSizeChanged(w, h)
            }
            true
        } catch (e: Exception) {
            runCatching { createdCodec?.release() }
            releaseCodecOnlyOnDecodeThread()
            needKeyframe = true
            listener.onDecodeError(cfgSessionId, e.message ?: "codec configure failed")
            false
        }
    }

    private fun drainPendingInputsOnDecodeThread() {
        val mc = codec ?: return
        while (availableInputIndices.isNotEmpty() && readyToFeedFrames.isNotEmpty()) {
            val inIdx = availableInputIndices.removeFirst()
            val frame = readyToFeedFrames.removeFirst()
            if (frame.sessionId != activeSessionId) {
                availableInputIndices.addFirst(inIdx)
                recycleFrame(frame)
                continue
            }
            try {
                val buf = mc.getInputBuffer(inIdx)
                if (buf == null || frame.length > buf.capacity()) {
                    recycleFrame(frame)
                    releaseCodecOnlyOnDecodeThread()
                    needKeyframe = true
                    listener.onDecodeError(frame.sessionId, "MediaCodec input buffer too small")
                    return
                }
                buf.clear()
                val frameBuf = frame.buffer
                val frameRaw = frame.raw
                val written = if (frame.isLengthPrefixed) {
                    when {
                        frameBuf != null -> DesktopV2WireCore.writeLengthPrefixedAsAnnexB(
                            frameBuf,
                            frame.offset,
                            frame.length,
                            buf,
                        )
                        frameRaw != null -> DesktopV2WireCore.writeLengthPrefixedAsAnnexB(
                            frameRaw,
                            frame.offset,
                            frame.length,
                            buf,
                        )
                        else -> -1
                    }
                } else {
                    when {
                        frameRaw != null -> {
                            buf.put(frameRaw, frame.offset, frame.length)
                            frame.length
                        }
                        frameBuf != null -> {
                            val dup = frameBuf.duplicate()
                            dup.limit(frame.offset + frame.length)
                            dup.position(frame.offset)
                            buf.put(dup)
                            frame.length
                        }
                        else -> -1
                    }
                }
                if (written <= 0) {
                    recycleFrame(frame)
                    releaseCodecOnlyOnDecodeThread()
                    needKeyframe = true
                    listener.onDecodeError(frame.sessionId, "invalid AVCC/HVCC frame payload")
                    return
                }
                recordQueuedPts(frame.ptsUs, SystemClock.elapsedRealtimeNanos(), frame.isIdleHeartbeat)
                val flags = if (frame.isKey) MediaCodec.BUFFER_FLAG_KEY_FRAME else 0
                mc.queueInputBuffer(inIdx, 0, written, frame.ptsUs, flags)
                if (frame.isKey) {
                    needKeyframe = false
                }
                recycleFrame(frame)
                reportQueueDepth(readyToFeedFrames.size)
            } catch (e: Exception) {
                recycleFrame(frame)
                releaseCodecOnlyOnDecodeThread()
                needKeyframe = true
                listener.onDecodeError(frame.sessionId, e.message ?: "queueInputBuffer failed")
                return
            }
        }
    }

    private fun nextSyntheticPtsUs(): Long {
        syntheticPtsUs += 1_000_000L / maxOf(1, streamFps)
        return syntheticPtsUs
    }

    private fun releaseCodecOnlyOnDecodeThread() {
        val mc = codec
        codec = null
        codecSessionId = -1L
        availableInputIndices.clear()
        clearReadyQueueOnDecodeThread()
        clearQueuedPts()
        reportQueueDepth(0)
        configuredCodec = ""
        configuredCsd0 = null
        configuredCsd1 = null
        configuredW = 0
        configuredH = 0
        configuredMaxInputSize = 0
        if (mc != null) {
            runCatching { mc.stop() }
            runCatching { mc.release() }
        }
    }

    private fun resetDecoderStateOnDecodeThread() {
        releaseCodecOnlyOnDecodeThread()
        csd0 = null
        csd1 = null
        pendingCodecIsHevc = false
        val prevKey = pendingKeyFrame
        pendingKeyFrame = null
        if (prevKey != null) {
            recycleFrame(prevKey)
        }
        needKeyframe = true
        reportedVideoW = 0
        reportedVideoH = 0
        syntheticPtsUs = 0L
    }

    companion object {
        const val DEFAULT_MAX_PENDING_FRAMES: Int = 8
        private const val POOL_CAPACITY: Int = 16

        /**
         * Computes a centered aspect-fit transform [Matrix] for a [android.view.TextureView].
         */
        fun computeAspectFitMatrix(
            viewW: Int,
            viewH: Int,
            videoW: Int,
            videoH: Int,
            outMatrix: Matrix,
        ): Boolean {
            if (viewW <= 0 || viewH <= 0 || videoW <= 0 || videoH <= 0) return false
            val vw = viewW.toFloat()
            val vh = viewH.toFloat()
            val scale = minOf(vw / videoW.toFloat(), vh / videoH.toFloat())
            val sx = (videoW * scale) / vw
            val sy = (videoH * scale) / vh
            outMatrix.reset()
            outMatrix.setScale(sx, sy, vw / 2f, vh / 2f)
            return true
        }

        private fun nullableBytesEqual(a: ByteArray?, b: ByteArray?): Boolean =
            when {
                a == null && b == null -> true
                a != null && b != null -> a.contentEquals(b)
                else -> false
            }
    }
}
