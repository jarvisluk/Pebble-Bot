package ai.pebble.android.voice

import android.annotation.SuppressLint
import android.media.AudioFormat
import android.media.AudioRecord
import android.media.MediaRecorder
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import java.io.ByteArrayOutputStream
import java.util.concurrent.atomic.AtomicBoolean
import kotlin.math.sqrt

class LocalOnDeviceSpeechEngine(
    private val modelManager: VoiceModelManager,
    private val selectedModelIdProvider: () -> String,
) : VoiceRecognitionEngine {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private var captureJob: Job? = null
    private val isRecording = AtomicBoolean(false)
    private val isCancelled = AtomicBoolean(false)
    private var activeListener: VoiceEngineListener? = null
    private var activeHotwords: List<String> = emptyList()
    private var audioRecord: AudioRecord? = null

    override val kind: VoiceEngineMode = VoiceEngineMode.LOCAL

    override val isAvailable: Boolean
        get() = modelManager.isModelInstalled(selectedModelIdProvider()) && isOnnxRuntimePresent()

    @SuppressLint("MissingPermission")
    override fun start(language: VoiceLanguage, listener: VoiceEngineListener, hotwords: List<String>) {
        val modelId = selectedModelIdProvider()
        if (!modelManager.isModelInstalled(modelId)) {
            listener.onError(
                code = VoiceEngineErrorCode.MODEL_NOT_INSTALLED,
                message = "Local model '$modelId' is not downloaded yet.",
                recoverable = true,
            )
            return
        }
        if (!isOnnxRuntimePresent()) {
            listener.onError(
                code = VoiceEngineErrorCode.RUNTIME_UNAVAILABLE,
                message = "Local ONNX Runtime is not bundled in this build.",
                recoverable = true,
            )
            return
        }

        cancelInternal(notify = false)
        activeListener = listener
        activeHotwords = hotwords
        isCancelled.set(false)
        isRecording.set(true)

        captureJob = scope.launch {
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
                return@launch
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
                return@launch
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
                        val level = (rms * 4.5).toFloat().coerceIn(0f, 1f)
                        listener.onAudioLevel(level)
                    } else if (count < 0) {
                        break
                    }
                }
            } catch (t: Throwable) {
                if (!isCancelled.get()) {
                    listener.onError(
                        code = VoiceEngineErrorCode.AUDIO_ERROR,
                        message = t.message ?: "Local audio capture error.",
                        recoverable = true,
                    )
                }
                return@launch
            } finally {
                runCatching { record.stop() }
                runCatching { record.release() }
                if (audioRecord === record) {
                    audioRecord = null
                }
                isRecording.set(false)
            }

            if (isCancelled.get()) return@launch

            val audioBytes = pcmBuffer.toByteArray()
            if (audioBytes.size < MIN_AUDIO_BYTES) {
                listener.onError(
                    code = VoiceEngineErrorCode.NO_SPEECH,
                    message = "No speech detected.",
                    recoverable = false,
                )
                return@launch
            }

            // Never emit fabricated transcripts. Until a model-specific decoder pipeline is linked
            // with onnxruntime-android, surface a structured recoverable error so VoiceInputController
            // cleanly falls back to SystemSpeechEngine when autoFallbackToSystem is enabled.
            listener.onError(
                code = VoiceEngineErrorCode.RUNTIME_UNAVAILABLE,
                message = "Local inference decoder is unavailable for '$modelId'.",
                recoverable = true,
            )
        }
    }

    override fun stop() {
        isRecording.set(false)
    }

    override fun cancel() {
        cancelInternal(notify = false)
    }

    override fun release() {
        cancelInternal(notify = false)
    }

    private fun cancelInternal(@Suppress("UNUSED_PARAMETER") notify: Boolean) {
        isCancelled.set(true)
        isRecording.set(false)
        captureJob?.cancel()
        captureJob = null
        activeListener = null
        activeHotwords = emptyList()
        audioRecord?.let { rec ->
            runCatching { rec.stop() }
            runCatching { rec.release() }
        }
        audioRecord = null
    }

    private fun isOnnxRuntimePresent(): Boolean =
        runCatching {
            Class.forName("ai.onnxruntime.OrtEnvironment")
            true
        }.getOrDefault(false)

    companion object {
        const val SAMPLE_RATE_HZ = 16_000
        private const val CHUNK_SAMPLES = 1_600 // 100 ms at 16 kHz
        private const val MIN_AUDIO_BYTES = 3_200 // 100 ms of PCM16
    }
}
