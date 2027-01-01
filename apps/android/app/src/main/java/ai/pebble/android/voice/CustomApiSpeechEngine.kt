package ai.pebble.android.voice

import android.annotation.SuppressLint
import android.media.AudioFormat
import android.media.AudioRecord
import android.media.MediaRecorder
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Deferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.launch
import java.io.ByteArrayOutputStream
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.util.Collections
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import java.util.concurrent.atomic.AtomicReference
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
 * Captures 16 kHz mono 16-bit PCM audio with tail-buffer flush and VAD silence-boundary
 * progressive chunking, forwarding WAV segments to Hub's `/api/voice/transcribe` proxy.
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
    private val tailFlushMs: Long = DEFAULT_TAIL_FLUSH_MS,
    private val vadChunker: VoicePcmVadChunker = VoicePcmVadChunker(),
) : VoiceRecognitionEngine {
    private var captureJob: Job? = null
    private val isRecording = AtomicBoolean(false)
    private val isCancelled = AtomicBoolean(false)
    private val stopRequestedAtMs = AtomicLong(0L)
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
        stopRequestedAtMs.set(0L)
        vadChunker.reset()

        captureJob = scope.launch {
            val inFlightSegments = Collections.synchronizedList(mutableListOf<Deferred<String?>>())
            val completedPartials = Collections.synchronizedList(mutableListOf<String>())
            val lastChunkError = AtomicReference<Throwable?>(null)
            val fullSessionPcm = ByteArrayOutputStream()

            fun appendSessionPcm(bytes: ByteArray, length: Int) {
                if (length <= 0) return
                val remaining = MAX_SESSION_PCM_BYTES - fullSessionPcm.size()
                if (remaining > 0) {
                    fullSessionPcm.write(bytes, 0, minOf(remaining, length))
                }
            }

            fun buildCapturedWav(): Pair<ByteArray?, Double> {
                val pcm = fullSessionPcm.toByteArray()
                if (pcm.size < MIN_AUDIO_BYTES) return Pair(null, 0.0)
                val durationSec = pcm.size.toDouble() / (SAMPLE_RATE_HZ * 2.0)
                return Pair(encodePcm16ToWav(pcm, SAMPLE_RATE_HZ), durationSec)
            }

            fun enqueueSegment(pcmSegment: ByteArray) {
                val wavBytes = encodePcm16ToWav(pcmSegment, SAMPLE_RATE_HZ)
                val deferred = scope.async {
                    try {
                        val text = transcribeHandler(
                            wavBytes,
                            "dictation.wav",
                            "audio/wav",
                            language.storageKey,
                            hotwords,
                        ).trim()
                        if (!isCancelled.get() && text.isNotEmpty()) {
                            val combinedPartial = synchronized(completedPartials) {
                                completedPartials.add(text)
                                VoicePcmVadChunker.joinTranscriptSegments(completedPartials)
                            }
                            listener.onPartialText(combinedPartial)
                            text
                        } else {
                            null
                        }
                    } catch (e: CancellationException) {
                        throw e
                    } catch (t: Throwable) {
                        if (!isCancelled.get()) {
                            lastChunkError.set(t)
                        }
                        null
                    }
                }
                inFlightSegments.add(deferred)
            }

            val captureOk = if (pcmSourceFactory != null) {
                captureFromSource(pcmSourceFactory, listener, ::appendSessionPcm, ::enqueueSegment)
            } else {
                captureFromMicrophone(listener, ::appendSessionPcm, ::enqueueSegment)
            }
            if (!captureOk || isCancelled.get()) return@launch

            val hadStreamedSegments = synchronized(inFlightSegments) { inFlightSegments.isNotEmpty() }
            val tailBytes = vadChunker.flushRemaining(requireSpeech = hadStreamedSegments)

            val orderedSegments = mutableListOf<String>()
            val snapshot = synchronized(inFlightSegments) { inFlightSegments.toList() }
            for (d in snapshot) {
                val seg = d.await()
                if (!seg.isNullOrEmpty()) orderedSegments.add(seg)
            }

            if (isCancelled.get()) return@launch

            if (tailBytes != null && tailBytes.size >= MIN_AUDIO_BYTES) {
                val wavBytes = encodePcm16ToWav(tailBytes, SAMPLE_RATE_HZ)
                try {
                    val transcript = transcribeHandler(
                        wavBytes,
                        "dictation.wav",
                        "audio/wav",
                        language.storageKey,
                        hotwords,
                    ).trim()
                    if (isCancelled.get()) return@launch
                    if (transcript.isNotEmpty()) {
                        orderedSegments.add(transcript)
                    }
                } catch (e: CancellationException) {
                    throw e
                } catch (t: Throwable) {
                    if (!isCancelled.get()) {
                        if (orderedSegments.isEmpty()) {
                            val (capturedWav, durSec) = buildCapturedWav()
                            listener.onErrorWithAudio(
                                code = classifyVoiceASRError(t),
                                message = t.message ?: "Custom ASR transcription failed.",
                                recoverable = false,
                                capturedWavBytes = capturedWav,
                                durationSec = durSec,
                            )
                            return@launch
                        }
                    } else {
                        return@launch
                    }
                }
            }

            val combined = VoicePcmVadChunker.joinTranscriptSegments(orderedSegments)
            if (isCancelled.get()) return@launch
            if (combined.isEmpty()) {
                val chunkErr = lastChunkError.get()
                if (chunkErr != null) {
                    val (capturedWav, durSec) = buildCapturedWav()
                    listener.onErrorWithAudio(
                        code = classifyVoiceASRError(chunkErr),
                        message = chunkErr.message ?: "Custom ASR transcription failed.",
                        recoverable = false,
                        capturedWavBytes = capturedWav,
                        durationSec = durSec,
                    )
                } else {
                    val (capturedWav, durSec) = buildCapturedWav()
                    listener.onErrorWithAudio(
                        code = VoiceEngineErrorCode.NO_SPEECH,
                        message = "No speech detected.",
                        recoverable = false,
                        capturedWavBytes = capturedWav,
                        durationSec = durSec,
                    )
                }
            } else {
                listener.onFinalText(combined)
            }
        }
    }

    private fun captureFromSource(
        factory: () -> PcmAudioSource,
        listener: VoiceEngineListener,
        onRawPcm: (ByteArray, Int) -> Unit,
        onChunk: (ByteArray) -> Unit,
    ): Boolean {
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
                    onRawPcm(byteChunk, count * 2)
                    val rms = sqrt(sumSq / count) / Short.MAX_VALUE.toDouble()
                    listener.onAudioLevel((rms * 4.5).toFloat().coerceIn(0f, 1f))
                    vadChunker.append(readBuf, count, byteChunk)?.let(onChunk)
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
            return false
        } finally {
            isRecording.set(false)
        }
        return true
    }

    @SuppressLint("MissingPermission")
    private fun captureFromMicrophone(
        listener: VoiceEngineListener,
        onRawPcm: (ByteArray, Int) -> Unit,
        onChunk: (ByteArray) -> Unit,
    ): Boolean {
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
            return false
        }

        val bufferBytes = maxOf(minBuf, sampleRate * 2 / 4)
        val record = createAudioRecord(sampleRate, bufferBytes)
        if (record == null || record.state != AudioRecord.STATE_INITIALIZED) {
            record?.release()
            isRecording.set(false)
            listener.onError(
                code = VoiceEngineErrorCode.AUDIO_ERROR,
                message = "AudioRecord failed to initialize.",
                recoverable = true,
            )
            return false
        }

        audioRecord = record
        val readBuf = ShortArray(CHUNK_SAMPLES)
        val byteChunk = ByteArray(CHUNK_SAMPLES * 2)
        try {
            record.startRecording()
            listener.onReady()
            while (!isCancelled.get()) {
                if (!isRecording.get()) {
                    val stoppedAt = stopRequestedAtMs.get()
                    if (tailFlushMs <= 0L || stoppedAt == 0L || (System.currentTimeMillis() - stoppedAt) >= tailFlushMs) {
                        break
                    }
                }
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
                    onRawPcm(byteChunk, count * 2)
                    val rms = sqrt(sumSq / count) / Short.MAX_VALUE.toDouble()
                    listener.onAudioLevel((rms * 4.5).toFloat().coerceIn(0f, 1f))
                    vadChunker.append(readBuf, count, byteChunk)?.let(onChunk)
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
            return false
        } finally {
            runCatching { record.stop() }
            runCatching { record.release() }
            if (audioRecord === record) {
                audioRecord = null
            }
            isRecording.set(false)
        }
        return true
    }

    @SuppressLint("MissingPermission")
    private fun createAudioRecord(sampleRate: Int, bufferBytes: Int): AudioRecord? {
        for (source in intArrayOf(MediaRecorder.AudioSource.VOICE_RECOGNITION, MediaRecorder.AudioSource.MIC)) {
            val rec = runCatching {
                AudioRecord(
                    source,
                    sampleRate,
                    AudioFormat.CHANNEL_IN_MONO,
                    AudioFormat.ENCODING_PCM_16BIT,
                    bufferBytes,
                )
            }.getOrNull()
            if (rec != null && rec.state == AudioRecord.STATE_INITIALIZED) {
                return rec
            }
            rec?.release()
        }
        return null
    }

    override fun stop() {
        stopRequestedAtMs.compareAndSet(0L, System.currentTimeMillis())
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
        stopRequestedAtMs.set(0L)
        captureJob?.cancel()
        captureJob = null
        activeListener = null
        vadChunker.reset()
        audioRecord?.let { rec ->
            runCatching { rec.stop() }
            runCatching { rec.release() }
        }
        audioRecord = null
    }

    companion object {
        const val SAMPLE_RATE_HZ = 16_000
        const val DEFAULT_TAIL_FLUSH_MS = 200L
        private const val CHUNK_SAMPLES = 1_600 // 100 ms
        private const val MIN_AUDIO_BYTES = 3_200 // 100 ms of PCM16
        private const val MAX_SESSION_PCM_BYTES = SAMPLE_RATE_HZ * 2 * 300 // 5 minutes cap
    }
}
