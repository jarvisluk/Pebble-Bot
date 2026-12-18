package ai.pebble.android.ui.desktop

import android.os.Handler
import android.os.Looper
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import ai.pebble.android.data.ApiClient
import ai.pebble.android.data.SharedHttp
import okio.ByteString

typealias DesktopAudioFrameHeader = PebbleDesktopAudioFrameHeader

object DesktopAudioProtocol {
    const val VERSION: Int = PebbleDesktopAudioProtocol.VERSION
    const val CODEC_PCM16: Int = PebbleDesktopAudioProtocol.CODEC_PCM16
    const val HEADER_SIZE: Int = PebbleDesktopAudioProtocol.HEADER_SIZE
    const val DEFAULT_SAMPLE_RATE: Int = PebbleDesktopAudioProtocol.DEFAULT_SAMPLE_RATE

    fun parseHeader(
        raw: ByteArray,
        offset: Int = 0,
        totalLen: Int = raw.size - offset,
    ): DesktopAudioFrameHeader? = PebbleDesktopAudioProtocol.parseAudioHeader(raw, offset, totalLen)

    fun parseHeader(raw: ByteString): DesktopAudioFrameHeader? =
        PebbleDesktopAudioProtocol.parseAudioHeader(raw)

    fun makeAudioWsUrl(baseURL: String, target: String): String? =
        PebbleDesktopAudioProtocol.makeAudioWsUrl(baseURL, target)
}

/**
 * Compose-observable desktop audio client delegating all low-latency AudioTrack playback,
 * jitter queue management, and OkHttp WebSocket streaming to canonical [PebbleDesktopAudioClient].
 */
class DesktopAudioClient {
    var connected by mutableStateOf(false)
        private set

    private val mainHandler = Handler(Looper.getMainLooper())

    private val engine = PebbleDesktopAudioClient(
        wsClient = SharedHttp.wsClient,
        requestDecorator = { builder -> ApiClient.attachClientHeaders(builder) },
        defaultSampleRate = PebbleDesktopAudioProtocol.DEFAULT_SAMPLE_RATE,
        callbacks = PebbleDesktopAudioCallbacks(
            onConnectionChanged = { isConnected ->
                mainHandler.post { connected = isConnected }
            },
        ),
    )

    fun sync(url: String?, token: String, active: Boolean) {
        engine.sync(url = url, token = token, active = active, framedV2 = true)
    }

    fun setMuted(isMuted: Boolean) {
        engine.setMuted(isMuted)
    }

    fun setVolume(gain: Float) {
        engine.setVolume(gain)
    }

    fun disconnect() {
        engine.disconnect()
    }

    fun dispose() {
        engine.dispose()
    }
}
