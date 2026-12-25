package ai.pebble.android.voice

import android.annotation.SuppressLint
import android.media.AudioFormat
import android.media.AudioRecord
import android.media.MediaRecorder
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import java.io.ByteArrayOutputStream
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.util.concurrent.atomic.AtomicBoolean
import kotlin.math.sqrt

/**
 * Wraps raw 16-bit signed little-endian mono PCM bytes in a standard 44-byte RIFF/WAVE header.
 */
fun encodePcm16ToWav(pcmBytes: ByteArray, sampleRate: Int = 16_000): ByteArray {
    val numChannels = 1
    val bitsPerSample = 16
    val dataSize = pcmBytes.size
    val byteRate = sampleRate * numChannels * (bitsPerSample / 8)
    val blockAlign = numChannels * (bitsPerSample / 8)
    val out = ByteArray(44 + dataSize)
    val header = ByteBuffer.wrap(out, 0, 44).order(ByteOrder.LITTLE_ENDIAN)
    header.put("RIFF".toByteArray(Charsets.US_ASCII))
    header.putInt(36 + dataSize)
    header.put("WAVE".toByteArray(Charsets.US_ASCII))
    header.put("fmt ".toByteArray(Charsets.US_ASCII))
    header.putInt(16)
    header.putShort(1) // PCM
    header.putShort(numChannels.toShort())
    header.putInt(sampleRate)
    header.putInt(byteRate)
    header.putShort(blockAlign.toShort())
    header.putShort(bitsPerSample.toShort())
    header.put("data".toByteArray(Charsets.US_ASCII))
    header.putInt(dataSize)
    System.arraycopy(pcmBytes, 0, out, 44, dataSize)
    return out
}

/**
 * Captures 16 kHz mono 16-bit PCM audio and forwards a WAV payload to Hub's
 * `/api/voice/transcribe` proxy (OpenAI-compatible custom ASR endpoint).
 */
class CustomApiSpeechEngine(
    private val isConfiguredProvider: () -> Boolean,
    private val transcribeHandler: suspend (
        wavBytes: ByteArray,
        filename: String,
        mimeType: String,
        language: String,
        hotwords: List<String>,
    ) -> String,
    private val pcmSourceFactory: (() -> PcmAudioSource)? = null,
    private val scope: CoroutineScope = CoroutineScope(SupervisorJob() + Dispatchers.IO),
) : VoiceRecognitionEngine {
    private var captureJob: Job? = null
    private val isRecording = AtomicBoolean(false)
    private val isCancelled = AtomicBoolean(false)
    private var activeListener: VoiceEngineListener? = null
    private var audioRecord: AudioRecord? = null

    override val kind: VoiceEngineMode = VoiceEngineMode.CUSTOM_API

    override val isAvailable: Boolean
        get() = isConfiguredProvider()

    @SuppressLint("MissingPermission")
    override fun start(language: VoiceLanguage, listener: VoiceEngineListener, hotwords: List<String>) {
        if (!isConfiguredProvider()) {
            listener.onError(
                code = VoiceEngineErrorCode.UNAVAILABLE,
                message = "Custom ASR API is not configured.",
                recoverable = true,
            )
            return
        }

        cancelInternal()
        activeListener = listener
        isCancelled.set(false)
        isRecording.set(true)

        captureJob = scope.launch {
            val pcmBytes = if (pcmSourceFactory != null) {
                captureFromSource(pcmSourceFactory, listener)
            } else {
                captureFromMicrophone(listener)
            } ?: return@launch

            if (isCancelled.get()) return@launch
            if (pcmBytes.size < MIN_AUDIO_BYTES) {
                listener.onError(
                    code = VoiceEngineErrorCode.NO_SPEECH,
                    message = "No speech detected.",
                    recoverable = false,
                )
                return@launch
            }

            val wavBytes = encodePcm16ToWav(pcmBytes, SAMPLE_RATE_HZ)
            try {
                val transcript = transcribeHandler(
                    wavBytes,
                    "dictation.wav",
                    "audio/wav",
                    language.storageKey,
                    hotwords,
                ).trim()
                if (isCancelled.get()) return@launch
                if (transcript.isEmpty()) {
                    listener.onError(
                        code = VoiceEngineErrorCode.NO_SPEECH,
                        message = "No speech detected.",
                        recoverable = false,
                    )
                } else {
                    listener.onFinalText(transcript)
                }
            } catch (e: CancellationException) {
                throw e
            } catch (t: Throwable) {
                if (!isCancelled.get()) {
                    listener.onError(
                        code = VoiceEngineErrorCode.UNAVAILABLE,
                        message = t.message ?: "Custom ASR transcription failed.",
                        recoverable = false,
                    )
                }
            }
        }
    }

    private fun captureFromSource(
        factory: () -> PcmAudioSource,
        listener: VoiceEngineListener,
    ): ByteArray? {
        val pcmBuffer = ByteArrayOutputStream()
        val readBuf = ShortArray(CHUNK_SAMPLES)
        val byteChunk = ByteArray(CHUNK_SAMPLES * 2)
        try {
            factory().use { src ->
                listener.onReady()
                while (!isCancelled.get()) {
                    val count = src.read(readBuf)
                    if (count <= 0) break
                    var sumSq = 0.0
                    for (i in 0 until count) {
                        val sample = readBuf[i].toInt()
                        sumSq += (sample * sample).toDouble()
                        val byteOffset = i * 2
                        byteChunk[byteOffset] = (sample and 0xFF).toByte()
                        byteChunk[byteOffset + 1] = ((sample shr 8) and 0xFF).toByte()
                    }
                    pcmBuffer.write(byteChunk, 0, count * 2)
                    val rms = sqrt(sumSq / count) / Short.MAX_VALUE.toDouble()
                    listener.onAudioLevel((rms * 4.5).toFloat().coerceIn(0f, 1f))
                }
            }
        } catch (t: Throwable) {
            if (!isCancelled.get()) {
                listener.onError(
                    code = VoiceEngineErrorCode.AUDIO_ERROR,
                    message = t.message ?: "Audio capture error.",
                    recoverable = true,
                )
            }
            return null
        } finally {
            isRecording.set(false)
        }
        return pcmBuffer.toByteArray()
    }

    @SuppressLint("MissingPermission")
    private fun captureFromMicrophone(listener: VoiceEngineListener): ByteArray? {
        val sampleRate = SAMPLE_RATE_HZ
        val minBuf = AudioRecord.getMinBufferSize(
            sampleRate,
            AudioFormat.CHANNEL_IN_MONO,
            AudioFormat.ENCODING_PCM_16BIT,
        )
        if (minBuf <= 0) {
            isRecording.set(false)
            listener.onError(
                code = VoiceEngineErrorCode.AUDIO_ERROR,
                message = "Unable to initialize 16 kHz mono AudioRecord buffer.",
                recoverable = true,
            )
            return null
        }

        val record = runCatching {
            AudioRecord(
                MediaRecorder.AudioSource.MIC,
                sampleRate,
                AudioFormat.CHANNEL_IN_MONO,
                AudioFormat.ENCODING_PCM_16BIT,
                maxOf(minBuf, sampleRate * 2 / 4),
            )
        }.getOrNull()

        if (record == null || record.state != AudioRecord.STATE_INITIALIZED) {
            record?.release()
            isRecording.set(false)
            listener.onError(
                code = VoiceEngineErrorCode.AUDIO_ERROR,
                message = "AudioRecord failed to initialize.",
                recoverable = true,
            )
            return null
        }

        audioRecord = record
        val pcmBuffer = ByteArrayOutputStream()
        val readBuf = ShortArray(CHUNK_SAMPLES)
        val byteChunk = ByteArray(CHUNK_SAMPLES * 2)
        try {
            record.startRecording()
            listener.onReady()
            while (isRecording.get() && !isCancelled.get()) {
                val count = record.read(readBuf, 0, readBuf.size)
                if (count > 0) {
                    var sumSq = 0.0
                    for (i in 0 until count) {
                        val sample = readBuf[i].toInt()
                        sumSq += (sample * sample).toDouble()
                        val byteOffset = i * 2
                        byteChunk[byteOffset] = (sample and 0xFF).toByte()
                        byteChunk[byteOffset + 1] = ((sample shr 8) and 0xFF).toByte()
                    }
                    pcmBuffer.write(byteChunk, 0, count * 2)
                    val rms = sqrt(sumSq / count) / Short.MAX_VALUE.toDouble()
                    listener.onAudioLevel((rms * 4.5).toFloat().coerceIn(0f, 1f))
                } else if (count < 0) {
                    break
                }
            }
        } catch (t: Throwable) {
            if (!isCancelled.get()) {
                listener.onError(
                    code = VoiceEngineErrorCode.AUDIO_ERROR,
                    message = t.message ?: "Audio capture error.",
                    recoverable = true,
                )
            }
            return null
        } finally {
            runCatching { record.stop() }
            runCatching { record.release() }
            if (audioRecord === record) {
                audioRecord = null
            }
            isRecording.set(false)
        }
        return pcmBuffer.toByteArray()
    }

    override fun stop() {
        isRecording.set(false)
    }

    override fun cancel() {
        cancelInternal()
    }

    override fun release() {
        cancelInternal()
    }

    private fun cancelInternal() {
        isCancelled.set(true)
        isRecording.set(false)
        captureJob?.cancel()
        captureJob = null
        activeListener = null
        audioRecord?.let { rec ->
            runCatching { rec.stop() }
            runCatching { rec.release() }
        }
        audioRecord = null
    }

    companion object {
        const val SAMPLE_RATE_HZ = 16_000
        private const val CHUNK_SAMPLES = 1_600
        private const val MIN_AUDIO_BYTES = 3_200 // 100 ms of PCM16
    }
}
