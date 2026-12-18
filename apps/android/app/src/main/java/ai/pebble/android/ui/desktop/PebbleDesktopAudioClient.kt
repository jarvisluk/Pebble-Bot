// GENERATED FROM pebble-kit/sdk/android/pebble-desktop-ui/src/main/java/ai/pebble/desktop/PebbleDesktopAudioClient.kt
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-android-desktop.sh to update.

package ai.pebble.android.ui.desktop

import android.media.AudioAttributes
import android.media.AudioFormat
import android.media.AudioTrack
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okio.ByteString
import java.net.URLEncoder
import java.nio.ByteBuffer
import java.nio.charset.StandardCharsets
import java.util.concurrent.ArrayBlockingQueue
import java.util.concurrent.Executors
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import java.util.concurrent.atomic.AtomicReference

/**
 * Parsed 16-byte big-endian Desktop V2 audio frame header.
 *
 * Layout:
 *   [0]     Version    (2)
 *   [1]     Codec      (1 = PCM16LE)
 *   [2]     Channels   (1..2)
 *   [3]     Reserved
 *   [4:8]   SampleRate (uint32be, 8000..192000)
 *   [8:16]  PTSUs      (uint64be)
 */
data class PebbleDesktopAudioFrameHeader(
    val ver: Int,
    val codec: Int,
    val channels: Int,
    val sampleRate: Int,
    val ptsUs: Long,
    val payloadOffset: Int,
    val payloadLength: Int,
)

/**
 * Canonical Pebble Desktop V2 audio framing protocol and URL helpers.
 */
object PebbleDesktopAudioProtocol {
    const val VERSION: Int = 2
    const val CODEC_PCM16: Int = 1
    const val HEADER_SIZE: Int = 16
    const val DEFAULT_SAMPLE_RATE: Int = 24_000
    const val DEFAULT_PLAYBACK_SAMPLE_RATE: Int = 48_000
    const val DEFAULT_CHANNELS: Int = 2
    const val MIN_SAMPLE_RATE: Int = 8_000
    const val MAX_SAMPLE_RATE: Int = 192_000

    fun parseAudioHeader(
        raw: ByteArray,
        offset: Int = 0,
        totalLen: Int = raw.size - offset,
    ): PebbleDesktopAudioFrameHeader? {
        if (offset < 0 || totalLen < HEADER_SIZE || offset + totalLen > raw.size) return null
        val ver = raw[offset].toInt() and 0xFF
        if (ver != VERSION) return null
        val codec = raw[offset + 1].toInt() and 0xFF
        if (codec != CODEC_PCM16) return null
        val channels = raw[offset + 2].toInt() and 0xFF
        if (channels !in 1..2) return null
        val sampleRate = ((raw[offset + 4].toInt() and 0xFF) shl 24) or
            ((raw[offset + 5].toInt() and 0xFF) shl 16) or
            ((raw[offset + 6].toInt() and 0xFF) shl 8) or
            (raw[offset + 7].toInt() and 0xFF)
        if (sampleRate < MIN_SAMPLE_RATE || sampleRate > MAX_SAMPLE_RATE) return null
        val ptsUs = ((raw[offset + 8].toLong() and 0xFFL) shl 56) or
            ((raw[offset + 9].toLong() and 0xFFL) shl 48) or
            ((raw[offset + 10].toLong() and 0xFFL) shl 40) or
            ((raw[offset + 11].toLong() and 0xFFL) shl 32) or
            ((raw[offset + 12].toLong() and 0xFFL) shl 24) or
            ((raw[offset + 13].toLong() and 0xFFL) shl 16) or
            ((raw[offset + 14].toLong() and 0xFFL) shl 8) or
            (raw[offset + 15].toLong() and 0xFFL)
        val payloadLen = totalLen - HEADER_SIZE
        if (payloadLen <= 0 || payloadLen % (2 * channels) != 0) return null
        return PebbleDesktopAudioFrameHeader(
            ver = ver,
            codec = codec,
            channels = channels,
            sampleRate = sampleRate,
            ptsUs = ptsUs,
            payloadOffset = offset + HEADER_SIZE,
            payloadLength = payloadLen,
        )
    }

    fun parseAudioHeader(raw: ByteString): PebbleDesktopAudioFrameHeader? {
        val totalLen = raw.size
        if (totalLen < HEADER_SIZE) return null
        val ver = raw[0].toInt() and 0xFF
        if (ver != VERSION) return null
        val codec = raw[1].toInt() and 0xFF
        if (codec != CODEC_PCM16) return null
        val channels = raw[2].toInt() and 0xFF
        if (channels !in 1..2) return null
        val sampleRate = ((raw[4].toInt() and 0xFF) shl 24) or
            ((raw[5].toInt() and 0xFF) shl 16) or
            ((raw[6].toInt() and 0xFF) shl 8) or
            (raw[7].toInt() and 0xFF)
        if (sampleRate < MIN_SAMPLE_RATE || sampleRate > MAX_SAMPLE_RATE) return null
        val ptsUs = ((raw[8].toLong() and 0xFFL) shl 56) or
            ((raw[9].toLong() and 0xFFL) shl 48) or
            ((raw[10].toLong() and 0xFFL) shl 40) or
            ((raw[11].toLong() and 0xFFL) shl 32) or
            ((raw[12].toLong() and 0xFFL) shl 24) or
            ((raw[13].toLong() and 0xFFL) shl 16) or
            ((raw[14].toLong() and 0xFFL) shl 8) or
            (raw[15].toLong() and 0xFFL)
        val payloadLen = totalLen - HEADER_SIZE
        if (payloadLen <= 0 || payloadLen % (2 * channels) != 0) return null
        return PebbleDesktopAudioFrameHeader(
            ver = ver,
            codec = codec,
            channels = channels,
            sampleRate = sampleRate,
            ptsUs = ptsUs,
            payloadOffset = HEADER_SIZE,
            payloadLength = payloadLen,
        )
    }

    fun parseAudioHeader(
        src: ByteBuffer,
        offset: Int = src.position(),
        totalLen: Int = src.remaining(),
    ): PebbleDesktopAudioFrameHeader? {
        if (offset < 0 || totalLen < HEADER_SIZE || offset + totalLen > src.limit()) return null
        val ver = src.get(offset).toInt() and 0xFF
        if (ver != VERSION) return null
        val codec = src.get(offset + 1).toInt() and 0xFF
        if (codec != CODEC_PCM16) return null
        val channels = src.get(offset + 2).toInt() and 0xFF
        if (channels !in 1..2) return null
        val sampleRate = ((src.get(offset + 4).toInt() and 0xFF) shl 24) or
            ((src.get(offset + 5).toInt() and 0xFF) shl 16) or
            ((src.get(offset + 6).toInt() and 0xFF) shl 8) or
            (src.get(offset + 7).toInt() and 0xFF)
        if (sampleRate < MIN_SAMPLE_RATE || sampleRate > MAX_SAMPLE_RATE) return null
        val ptsUs = ((src.get(offset + 8).toLong() and 0xFFL) shl 56) or
            ((src.get(offset + 9).toLong() and 0xFFL) shl 48) or
            ((src.get(offset + 10).toLong() and 0xFFL) shl 40) or
            ((src.get(offset + 11).toLong() and 0xFFL) shl 32) or
            ((src.get(offset + 12).toLong() and 0xFFL) shl 24) or
            ((src.get(offset + 13).toLong() and 0xFFL) shl 16) or
            ((src.get(offset + 14).toLong() and 0xFFL) shl 8) or
            (src.get(offset + 15).toLong() and 0xFFL)
        val payloadLen = totalLen - HEADER_SIZE
        if (payloadLen <= 0 || payloadLen % (2 * channels) != 0) return null
        return PebbleDesktopAudioFrameHeader(
            ver = ver,
            codec = codec,
            channels = channels,
            sampleRate = sampleRate,
            ptsUs = ptsUs,
            payloadOffset = offset + HEADER_SIZE,
            payloadLength = payloadLen,
        )
    }

    fun makeAudioWsUrl(baseURL: String, target: String): String? {
        val trimmed = baseURL.trim().trimEnd('/')
        if (trimmed.isEmpty()) return null
        val wsBase = when {
            trimmed.startsWith("https://", ignoreCase = true) -> "wss://" + trimmed.substring(8)
            trimmed.startsWith("http://", ignoreCase = true) -> "ws://" + trimmed.substring(7)
            else -> return null
        }
        val encodedTarget = URLEncoder.encode(target, StandardCharsets.UTF_8.name()).replace("+", "%20")
        return "$wsBase/api/desktop/v2/audio/ws?target=$encodedTarget"
    }

    private const val NEEDLE_SAMPLE_RATE = "\"sampleRate\""
    private const val NEEDLE_SAMPLE_RATE_SNAKE = "\"sample_rate\""
    private const val NEEDLE_CHANNELS = "\"channels\""

    /**
     * Lightweight zero-DOM, zero-allocation parser for JSON audio format messages such as
     * `{"sampleRate":48000,"channels":2}` or `{"sample_rate":48000,"channels":2}`.
     */
    fun parseJsonFormatFast(text: String): Pair<Int, Int>? {
        val rate = extractIntField(text, NEEDLE_SAMPLE_RATE)
            .let { if (it >= 0) it else extractIntField(text, NEEDLE_SAMPLE_RATE_SNAKE) }
        if (rate < MIN_SAMPLE_RATE || rate > MAX_SAMPLE_RATE) return null
        val rawChannels = extractIntField(text, NEEDLE_CHANNELS)
        val channels = (if (rawChannels >= 0) rawChannels else DEFAULT_CHANNELS).coerceIn(1, 2)
        return rate to channels
    }

    private fun extractIntField(text: String, needle: String): Int {
        val keyIdx = text.indexOf(needle)
        if (keyIdx < 0) return -1
        var i = keyIdx + needle.length
        val len = text.length
        while (i < len) {
            val ch = text[i]
            if (ch == ' ' || ch == '\t' || ch == ':') i++ else break
        }
        val start = i
        var value = 0
        while (i < len) {
            val ch = text[i]
            if (ch in '0'..'9') {
                if (value > 200_000_000) return -1
                value = value * 10 + (ch - '0')
                i++
            } else {
                break
            }
        }
        return if (i == start) -1 else value
    }
}

/**
 * State, telemetry, and error callbacks for [PebbleDesktopAudioClient].
 */
data class PebbleDesktopAudioCallbacks(
    val onConnectionChanged: (connected: Boolean) -> Unit = {},
    val onStarted: (sampleRate: Int, channels: Int) -> Unit = { _, _ -> },
    val onStopped: (activeMs: Long, droppedFrames: Long) -> Unit = { _, _ -> },
    val onQueueOverflow: (droppedFrames: Long) -> Unit = {},
    val onFormatChanged: (sampleRate: Int, channels: Int) -> Unit = { _, _ -> },
    val onError: (message: String, cause: Throwable?) -> Unit = { _, _ -> },
)

/**
 * Canonical low-latency Android desktop audio streaming & playback engine.
 * Canonical source: pebble-kit/sdk/android/pebble-desktop-ui/src/main/java/ai/pebble/desktop/PebbleDesktopAudioClient.kt
 *
 * Combines:
 * - Native [AudioTrack] with `PERFORMANCE_MODE_LOW_LATENCY`, `MODE_STREAM`, and tight `minBuf` sizing.
 * - Dedicated `Thread.MAX_PRIORITY` playback loop with a bounded jitter queue (dropping oldest frames
 *   on overflow so glass-to-glass audio latency stays tightly bounded).
 * - Non-blocking [stop] / [disconnect] / [dispose] that offloads AudioFlinger binder IPC and socket
 *   teardown to a background daemon executor (<1ms return on UI thread).
 * - Built-in OkHttp WebSocket client supporting both Desktop V2 16-byte framed PCM16 packets and
 *   raw PCM16 streams with JSON format negotiation, plus direct PCM enqueueing for callers managing
 *   their own transport.
 * - Instant mute and gain/volume control.
 */
class PebbleDesktopAudioClient(
    private val wsClient: OkHttpClient? = null,
    private val requestDecorator: ((Request.Builder) -> Request.Builder)? = null,
    defaultSampleRate: Int = PebbleDesktopAudioProtocol.DEFAULT_PLAYBACK_SAMPLE_RATE,
    defaultChannels: Int = PebbleDesktopAudioProtocol.DEFAULT_CHANNELS,
    maxQueueFrames: Int = DEFAULT_MAX_QUEUE_FRAMES,
    private val contentType: Int = AudioAttributes.CONTENT_TYPE_UNKNOWN,
    private val callbacks: PebbleDesktopAudioCallbacks = PebbleDesktopAudioCallbacks(),
) {
    private val wsLock = Any()
    private var ws: WebSocket? = null
    @Volatile private var connGen: Long = 0L
    private var activeUrl: String = ""
    private var activeToken: String = ""
    private val connectedFlag = AtomicBoolean(false)

    private val running = AtomicBoolean(false)
    private val muted = AtomicBoolean(false)
    @Volatile private var volumeGain: Float = 1.0f

    private val queue = ArrayBlockingQueue<ByteBuffer>(maxQueueFrames.coerceAtLeast(2))
    private val droppedFrames = AtomicLong(0L)
    private val lastDropCallbackMs = AtomicLong(0L)
    @Volatile private var startedAtMs: Long = 0L

    @Volatile private var sampleRateHz: Int = defaultSampleRate.coerceIn(
        PebbleDesktopAudioProtocol.MIN_SAMPLE_RATE,
        PebbleDesktopAudioProtocol.MAX_SAMPLE_RATE,
    )
    @Volatile private var channelCount: Int = if (defaultChannels == 1) 1 else 2

    private val playbackThread = AtomicReference<Thread?>(null)
    private val audioTrack = AtomicReference<AudioTrack?>(null)

    companion object {
        const val DEFAULT_MAX_QUEUE_FRAMES: Int = 10
        private const val DROP_CALLBACK_INTERVAL_MS: Long = 5_000L

        private val teardownExecutor = Executors.newSingleThreadExecutor { runnable ->
            Thread(runnable, "pebble-audio-teardown").apply { isDaemon = true }
        }
    }

    fun isConnected(): Boolean = connectedFlag.get()

    fun isRunning(): Boolean = running.get()

    fun isMuted(): Boolean = muted.get()

    fun getVolume(): Float = volumeGain

    fun droppedFrameCount(): Long = droppedFrames.get()

    fun setMuted(isMuted: Boolean) {
        muted.set(isMuted)
        if (isMuted) {
            queue.clear()
        }
        applyTrackVolume(audioTrack.get())
    }

    fun setVolume(gain: Float) {
        val clamped = gain.coerceIn(0f, 1f)
        volumeGain = clamped
        applyTrackVolume(audioTrack.get())
    }

    /**
     * Reconfigures the target sample rate and channel count. Non-blocking; if playback is already
     * running, the active playback thread seamlessly swaps the underlying [AudioTrack].
     */
    fun configure(sampleRate: Int, channels: Int) {
        val safeRate = sampleRate.coerceIn(
            PebbleDesktopAudioProtocol.MIN_SAMPLE_RATE,
            PebbleDesktopAudioProtocol.MAX_SAMPLE_RATE,
        )
        val safeChannels = if (channels == 1) 1 else 2
        if (safeRate == sampleRateHz && safeChannels == channelCount) return
        sampleRateHz = safeRate
        channelCount = safeChannels
        callbacks.onFormatChanged(safeRate, safeChannels)
    }

    /**
     * Starts the low-latency audio playback thread if not already running.
     */
    fun start() {
        if (!running.compareAndSet(false, true)) return
        queue.clear()
        droppedFrames.set(0L)
        startedAtMs = System.currentTimeMillis()
        callbacks.onStarted(sampleRateHz, channelCount)
        val thread = Thread(::playbackLoop, "pebble-desktop-audio").apply {
            priority = Thread.MAX_PRIORITY
            isDaemon = true
        }
        playbackThread.set(thread)
        thread.start()
    }

    /**
     * Enqueues a raw 16-bit little-endian PCM byte array for immediate low-latency playback.
     */
    fun enqueuePcmFrame(pcmBytes: ByteArray) {
        if (pcmBytes.isEmpty()) return
        enqueuePcmFrame(ByteBuffer.wrap(pcmBytes))
    }

    /**
     * Enqueues a raw 16-bit little-endian PCM [ByteBuffer] for immediate low-latency playback.
     * Drops the oldest queued frame on overflow to keep end-to-end latency tightly bounded.
     */
    fun enqueuePcmFrame(pcmBuffer: ByteBuffer) {
        if (!running.get() || muted.get() || !pcmBuffer.hasRemaining()) return
        if (!queue.offer(pcmBuffer)) {
            queue.poll()
            queue.offer(pcmBuffer)
            val drops = droppedFrames.incrementAndGet()
            val nowMs = System.currentTimeMillis()
            val prev = lastDropCallbackMs.get()
            if (nowMs - prev >= DROP_CALLBACK_INTERVAL_MS && lastDropCallbackMs.compareAndSet(prev, nowMs)) {
                callbacks.onQueueOverflow(drops)
            }
        }
    }

    /**
     * Parses a Desktop V2 16-byte framed PCM16 packet from [ByteString] with zero intermediate
     * header or byte-array allocation, auto-configures format and starts playback if needed,
     * and enqueues the PCM payload.
     */
    fun enqueueFramedPacket(raw: ByteString): Boolean {
        val totalLen = raw.size
        if (totalLen <= PebbleDesktopAudioProtocol.HEADER_SIZE) return false
        if ((raw[0].toInt() and 0xFF) != PebbleDesktopAudioProtocol.VERSION) return false
        if ((raw[1].toInt() and 0xFF) != PebbleDesktopAudioProtocol.CODEC_PCM16) return false
        val channels = raw[2].toInt() and 0xFF
        if (channels !in 1..2) return false
        val sampleRate = ((raw[4].toInt() and 0xFF) shl 24) or
            ((raw[5].toInt() and 0xFF) shl 16) or
            ((raw[6].toInt() and 0xFF) shl 8) or
            (raw[7].toInt() and 0xFF)
        if (sampleRate < PebbleDesktopAudioProtocol.MIN_SAMPLE_RATE ||
            sampleRate > PebbleDesktopAudioProtocol.MAX_SAMPLE_RATE
        ) {
            return false
        }
        val payloadLen = totalLen - PebbleDesktopAudioProtocol.HEADER_SIZE
        if (payloadLen <= 0 || payloadLen % (2 * channels) != 0) return false
        if (sampleRate != sampleRateHz || channels != channelCount) {
            configure(sampleRate, channels)
        }
        if (!running.get()) {
            start()
        }
        if (muted.get()) return true
        val buf = raw.asByteBuffer()
        buf.position(PebbleDesktopAudioProtocol.HEADER_SIZE)
        buf.limit(totalLen)
        enqueuePcmFrame(buf)
        return true
    }

    /**
     * Idempotently reconciles the WebSocket audio stream with the desired `(url, token, active)` state.
     */
    fun sync(url: String?, token: String = "", active: Boolean, framedV2: Boolean = true) {
        if (!active || url.isNullOrBlank()) {
            disconnect()
            return
        }
        val alreadyActive = synchronized(wsLock) {
            ws != null && activeUrl == url && activeToken == token
        }
        if (alreadyActive) return
        connect(url = url, token = token, framedV2 = framedV2)
    }

    /**
     * Opens an OkHttp WebSocket connection to stream remote desktop audio.
     */
    fun connect(url: String, token: String = "", framedV2: Boolean = true) {
        val client = wsClient ?: run {
            callbacks.onError("OkHttpClient not configured for WebSocket audio", null)
            return
        }
        val myGen: Long
        val prevWs: WebSocket?
        synchronized(wsLock) {
            myGen = ++connGen
            prevWs = ws
            ws = null
            activeUrl = url
            activeToken = token
        }
        if (prevWs != null) {
            teardownExecutor.execute { runCatching { prevWs.cancel() } }
        }
        notifyConnectionChanged(false)

        val baseBuilder = Request.Builder().url(url)
        val reqBuilder = requestDecorator?.invoke(baseBuilder) ?: baseBuilder
        if (token.isNotBlank()) {
            reqBuilder.addHeader("Authorization", "Bearer $token")
        }

        val socket = client.newWebSocket(
            reqBuilder.build(),
            object : WebSocketListener() {
                override fun onOpen(webSocket: WebSocket, response: Response) {
                    if (connGen != myGen) {
                        runCatching { webSocket.cancel() }
                        return
                    }
                    notifyConnectionChanged(true)
                    if (!framedV2 && !running.get()) {
                        start()
                    }
                }

                override fun onMessage(webSocket: WebSocket, bytes: ByteString) {
                    if (connGen != myGen) return
                    if (framedV2) {
                        enqueueFramedPacket(bytes)
                    } else {
                        if (!running.get()) start()
                        enqueuePcmFrame(bytes.asByteBuffer())
                    }
                }

                override fun onMessage(webSocket: WebSocket, text: String) {
                    if (connGen != myGen) return
                    PebbleDesktopAudioProtocol.parseJsonFormatFast(text)?.let { (rate, ch) ->
                        configure(rate, ch)
                    }
                }

                override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                    if (connGen != myGen) return
                    synchronized(wsLock) {
                        if (ws === webSocket) ws = null
                    }
                    notifyConnectionChanged(false)
                    callbacks.onError(t.message ?: "Audio stream failed", t)
                }

                override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                    if (connGen != myGen) return
                    synchronized(wsLock) {
                        if (ws === webSocket) ws = null
                    }
                    notifyConnectionChanged(false)
                }
            },
        )

        synchronized(wsLock) {
            if (connGen == myGen) {
                ws = socket
            } else {
                teardownExecutor.execute { runCatching { socket.cancel() } }
            }
        }
    }

    /**
     * Non-blocking stop: flips flags, clears the PCM queue, interrupts the playback thread,
     * and dispatches [AudioTrack] release to a background daemon thread so callers on the
     * main thread never block on AudioFlinger binder IPC.
     */
    fun stop() {
        val wasRunning = running.getAndSet(false)
        queue.clear()
        playbackThread.getAndSet(null)?.interrupt()
        val track = audioTrack.getAndSet(null)
        if (track != null) {
            teardownExecutor.execute { releaseTrack(track) }
        }
        if (wasRunning && startedAtMs > 0L) {
            val activeMs = (System.currentTimeMillis() - startedAtMs).coerceAtLeast(0L)
            val drops = droppedFrames.get()
            startedAtMs = 0L
            callbacks.onStopped(activeMs, drops)
        }
    }

    /**
     * Non-blocking disconnect: cancels any active WebSocket and stops audio playback.
     */
    fun disconnect() {
        val prevWs: WebSocket?
        synchronized(wsLock) {
            connGen += 1L
            prevWs = ws
            ws = null
            activeUrl = ""
            activeToken = ""
        }
        if (prevWs != null) {
            teardownExecutor.execute { runCatching { prevWs.cancel() } }
        }
        stop()
        notifyConnectionChanged(false)
    }

    fun dispose() {
        disconnect()
    }

    private fun notifyConnectionChanged(connected: Boolean) {
        if (connectedFlag.getAndSet(connected) != connected) {
            callbacks.onConnectionChanged(connected)
        }
    }

    private fun playbackLoop() {
        val self = Thread.currentThread()
        var currentRate = sampleRateHz
        var currentChannels = channelCount
        var track = createTrack(currentRate, currentChannels) ?: run {
            if (playbackThread.compareAndSet(self, null)) {
                running.set(false)
            }
            return
        }
        if (!running.get() || self.isInterrupted) {
            releaseTrack(track)
            return
        }
        audioTrack.set(track)
        applyTrackVolume(track)
        runCatching { track.play() }
        try {
            while (running.get() && !self.isInterrupted) {
                val chunk = try {
                    queue.take()
                } catch (_: InterruptedException) {
                    break
                }
                if (muted.get() || !running.get()) continue

                val desiredRate = sampleRateHz
                val desiredChannels = channelCount
                if (desiredRate != currentRate || desiredChannels != currentChannels) {
                    val replacement = createTrack(desiredRate, desiredChannels)
                    if (replacement != null) {
                        val old = audioTrack.getAndSet(replacement)
                        if (old != null) {
                            teardownExecutor.execute { releaseTrack(old) }
                        }
                        track = replacement
                        currentRate = desiredRate
                        currentChannels = desiredChannels
                        applyTrackVolume(track)
                        runCatching { track.play() }
                    }
                }

                runCatching {
                    val written = track.write(chunk, chunk.remaining(), AudioTrack.WRITE_BLOCKING)
                    if (written < 0 && track.playState != AudioTrack.PLAYSTATE_PLAYING) {
                        track.play()
                    }
                }
            }
        } finally {
            if (audioTrack.compareAndSet(track, null)) {
                releaseTrack(track)
            }
            if (playbackThread.compareAndSet(self, null)) {
                running.set(false)
            }
        }
    }

    private fun applyTrackVolume(track: AudioTrack?) {
        if (track == null) return
        val effective = if (muted.get()) 0f else volumeGain
        runCatching { track.setVolume(effective) }
    }

    private fun createTrack(rate: Int, channels: Int): AudioTrack? = runCatching {
        val channelMask = if (channels == 1) {
            AudioFormat.CHANNEL_OUT_MONO
        } else {
            AudioFormat.CHANNEL_OUT_STEREO
        }
        val minBuf = AudioTrack.getMinBufferSize(
            rate,
            channelMask,
            AudioFormat.ENCODING_PCM_16BIT,
        ).coerceAtLeast(rate * channels * 2 / 25)

        AudioTrack.Builder()
            .setAudioAttributes(
                AudioAttributes.Builder()
                    .setUsage(AudioAttributes.USAGE_MEDIA)
                    .setContentType(contentType)
                    .build(),
            )
            .setAudioFormat(
                AudioFormat.Builder()
                    .setSampleRate(rate)
                    .setChannelMask(channelMask)
                    .setEncoding(AudioFormat.ENCODING_PCM_16BIT)
                    .build(),
            )
            .setBufferSizeInBytes(minBuf)
            .setTransferMode(AudioTrack.MODE_STREAM)
            .setPerformanceMode(AudioTrack.PERFORMANCE_MODE_LOW_LATENCY)
            .build()
    }.getOrNull()

    private fun releaseTrack(track: AudioTrack) {
        runCatching { track.pause() }
        runCatching { track.flush() }
        runCatching { track.stop() }
        runCatching { track.release() }
    }
}
