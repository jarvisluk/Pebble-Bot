package ai.pebble.android.ui.desktop

import android.media.AudioAttributes
import android.media.AudioFormat
import android.media.AudioTrack
import android.os.Handler
import android.os.Looper
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import ai.pebble.android.data.ApiClient
import ai.pebble.android.data.SharedHttp
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okio.ByteString
import java.net.URLEncoder
import java.nio.charset.StandardCharsets

data class DesktopAudioFrameHeader(
    val ver: Int,
    val codec: Int,
    val channels: Int,
    val sampleRate: Int,
    val ptsUs: Long,
    val payloadOffset: Int,
    val payloadLength: Int,
)

object DesktopAudioProtocol {
    const val VERSION: Int = 2
    const val CODEC_PCM16: Int = 1
    const val HEADER_SIZE: Int = 16
    const val DEFAULT_SAMPLE_RATE: Int = 24_000

    fun parseHeader(raw: ByteArray, offset: Int = 0, totalLen: Int = raw.size - offset): DesktopAudioFrameHeader? {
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
        if (sampleRate < 8_000 || sampleRate > 192_000) return null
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
        return DesktopAudioFrameHeader(
            ver = ver,
            codec = codec,
            channels = channels,
            sampleRate = sampleRate,
            ptsUs = ptsUs,
            payloadOffset = offset + HEADER_SIZE,
            payloadLength = payloadLen,
        )
    }

    fun parseHeader(raw: ByteString): DesktopAudioFrameHeader? {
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
        if (sampleRate < 8_000 || sampleRate > 192_000) return null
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
        return DesktopAudioFrameHeader(
            ver = ver,
            codec = codec,
            channels = channels,
            sampleRate = sampleRate,
            ptsUs = ptsUs,
            payloadOffset = HEADER_SIZE,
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
}

class DesktopAudioClient {
    var connected by mutableStateOf(false)
        private set

    private val mainHandler = Handler(Looper.getMainLooper())
    private val lock = Any()
    private var ws: WebSocket? = null
    private var audioTrack: AudioTrack? = null
    private var trackSampleRate: Int = 0
    private var trackChannels: Int = 0
    @Volatile private var connGen: Long = 0L
    private var activeUrl: String = ""
    private var activeToken: String = ""

    fun sync(url: String?, token: String, active: Boolean) {
        if (!active || url.isNullOrBlank()) {
            disconnect()
            return
        }
        val existing = synchronized(lock) { ws }
        if (existing != null && activeUrl == url && activeToken == token) {
            return
        }
        connect(url, token)
    }

    fun disconnect() {
        val prevWs: WebSocket?
        val prevTrack: AudioTrack?
        synchronized(lock) {
            connGen += 1L
            prevWs = ws
            ws = null
            prevTrack = audioTrack
            audioTrack = null
            trackSampleRate = 0
            trackChannels = 0
            activeUrl = ""
            activeToken = ""
        }
        if (prevWs != null || prevTrack != null) {
            SharedHttp.wsClient.dispatcher.executorService.execute {
                prevWs?.cancel()
                releaseTrack(prevTrack)
            }
        }
        mainHandler.post { connected = false }
    }

    fun dispose() {
        disconnect()
    }

    private fun connect(url: String, token: String) {
        val myGen: Long
        val prevWs: WebSocket?
        synchronized(lock) {
            myGen = ++connGen
            prevWs = ws
            ws = null
            activeUrl = url
            activeToken = token
        }
        if (prevWs != null) {
            SharedHttp.wsClient.dispatcher.executorService.execute { prevWs.cancel() }
        }
        mainHandler.post { connected = false }

        val reqBuilder = ApiClient.attachClientHeaders(Request.Builder().url(url))
        if (token.isNotBlank()) {
            reqBuilder.addHeader("Authorization", "Bearer $token")
        }
        val socket = SharedHttp.wsClient.newWebSocket(reqBuilder.build(), object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) {
                if (connGen != myGen) return
                mainHandler.post {
                    if (connGen == myGen) connected = true
                }
            }

            override fun onMessage(webSocket: WebSocket, bytes: ByteString) {
                if (connGen != myGen) return
                val header = DesktopAudioProtocol.parseHeader(bytes) ?: return
                playPcmFrame(myGen, header, bytes)
            }

            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                if (connGen != myGen) return
                synchronized(lock) {
                    if (ws === webSocket) ws = null
                }
                mainHandler.post {
                    if (connGen == myGen) connected = false
                }
            }

            override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                if (connGen != myGen) return
                synchronized(lock) {
                    if (ws === webSocket) ws = null
                }
                mainHandler.post {
                    if (connGen == myGen) connected = false
                }
            }
        })
        synchronized(lock) {
            if (connGen == myGen) {
                ws = socket
            } else {
                socket.cancel()
            }
        }
    }

    private fun playPcmFrame(myGen: Long, header: DesktopAudioFrameHeader, raw: ByteString) {
        val track = synchronized(lock) {
            if (connGen != myGen) return
            if (audioTrack == null || trackSampleRate != header.sampleRate || trackChannels != header.channels) {
                releaseTrack(audioTrack)
                audioTrack = createAudioTrack(header.sampleRate, header.channels)
                trackSampleRate = header.sampleRate
                trackChannels = header.channels
            }
            audioTrack
        } ?: return
        runCatching {
            if (track.playState != AudioTrack.PLAYSTATE_PLAYING) {
                track.play()
            }
            val buf = raw.asByteBuffer()
            buf.position(header.payloadOffset)
            buf.limit(header.payloadOffset + header.payloadLength)
            track.write(buf, header.payloadLength, AudioTrack.WRITE_NON_BLOCKING)
        }
    }

    private fun createAudioTrack(sampleRate: Int, channels: Int): AudioTrack? = runCatching {
        val channelMask = if (channels >= 2) AudioFormat.CHANNEL_OUT_STEREO else AudioFormat.CHANNEL_OUT_MONO
        val minBuf = AudioTrack.getMinBufferSize(sampleRate, channelMask, AudioFormat.ENCODING_PCM_16BIT)
            .coerceAtLeast(sampleRate * channels * 2 / 25)
        AudioTrack.Builder()
            .setAudioAttributes(
                AudioAttributes.Builder()
                    .setUsage(AudioAttributes.USAGE_MEDIA)
                    .setContentType(AudioAttributes.CONTENT_TYPE_UNKNOWN)
                    .build(),
            )
            .setAudioFormat(
                AudioFormat.Builder()
                    .setEncoding(AudioFormat.ENCODING_PCM_16BIT)
                    .setSampleRate(sampleRate)
                    .setChannelMask(channelMask)
                    .build(),
            )
            .setBufferSizeInBytes(minBuf * 2)
            .setTransferMode(AudioTrack.MODE_STREAM)
            .setPerformanceMode(AudioTrack.PERFORMANCE_MODE_LOW_LATENCY)
            .build()
    }.getOrNull()

    private fun releaseTrack(track: AudioTrack?) {
        if (track == null) return
        runCatching { track.pause() }
        runCatching { track.flush() }
        runCatching { track.stop() }
        runCatching { track.release() }
    }
}
