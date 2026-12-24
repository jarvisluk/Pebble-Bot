package ai.pebble.android.voice

import java.io.Closeable
import java.io.File
import java.io.FileInputStream
import java.io.InputStream
import java.nio.ByteBuffer
import java.nio.ByteOrder
import kotlin.math.sqrt

/**
 * Minimal abstraction over a 16-bit mono PCM audio stream.
 * Allows production microphone capture and deterministic WAV fixtures in tests
 * to share the same consumption and RMS level computation path.
 */
interface PcmAudioSource : Closeable {
    /**
     * Reads up to [buffer.size] 16-bit signed PCM samples into [buffer].
     * @return number of samples read, or -1 if end-of-stream has been reached.
     */
    fun read(buffer: ShortArray): Int

    override fun close()
}

/**
 * Reads 16-bit little-endian mono PCM audio from a RIFF/WAVE fixture file.
 */
class WavPcmFixtureSource(
    file: File,
) : PcmAudioSource {
    private val input: InputStream = FileInputStream(file).buffered()
    val sampleRate: Int
    val channels: Int
    val bitsPerSample: Int
    private var remainingDataBytes: Int
    private var closed = false
    private var byteScratch = ByteArray(0)

    init {
        try {
            val header = readExact(12)
                ?: throw IllegalArgumentException("Invalid WAV file (too short): ${file.name}")
            val riff = String(header, 0, 4, Charsets.US_ASCII)
            val wave = String(header, 8, 4, Charsets.US_ASCII)
            if (riff != "RIFF" || wave != "WAVE") {
                throw IllegalArgumentException("Not a RIFF/WAVE file: ${file.name}")
            }

            var parsedSampleRate = -1
            var parsedChannels = -1
            var parsedBitsPerSample = -1
            var parsedDataSize = -1

            while (parsedDataSize < 0) {
                val chunkHeader = readExact(8) ?: break
                val chunkId = String(chunkHeader, 0, 4, Charsets.US_ASCII)
                val chunkSize = ByteBuffer.wrap(chunkHeader, 4, 4)
                    .order(ByteOrder.LITTLE_ENDIAN)
                    .int
                require(chunkSize >= 0) { "Negative WAV chunk size in ${file.name}: $chunkId" }

                when (chunkId) {
                    "fmt " -> {
                        val fmt = readExact(chunkSize)
                            ?: throw IllegalArgumentException("Truncated fmt chunk in ${file.name}")
                        require(chunkSize >= 16) { "fmt chunk too short in ${file.name}: $chunkSize" }
                        val bb = ByteBuffer.wrap(fmt).order(ByteOrder.LITTLE_ENDIAN)
                        val audioFormat = bb.short.toInt() and 0xFFFF
                        parsedChannels = bb.short.toInt() and 0xFFFF
                        parsedSampleRate = bb.int
                        bb.int // byteRate
                        bb.short // blockAlign
                        parsedBitsPerSample = bb.short.toInt() and 0xFFFF

                        require(audioFormat == PCM_AUDIO_FORMAT) {
                            "Unsupported WAV audio format $audioFormat in ${file.name} (expected PCM=1)"
                        }
                        require(parsedChannels == 1) {
                            "Unsupported WAV channel count $parsedChannels in ${file.name} (expected mono=1)"
                        }
                        require(parsedBitsPerSample == 16) {
                            "Unsupported WAV bit depth $parsedBitsPerSample in ${file.name} (expected 16-bit)"
                        }
                    }

                    "data" -> {
                        parsedDataSize = chunkSize
                    }

                    else -> {
                        skipExact(chunkSize.toLong())
                    }
                }

                // RIFF chunks are word-aligned (pad byte follows odd-sized chunks, except data handled on read).
                if (chunkId != "data" && (chunkSize and 1) == 1) {
                    skipExact(1L)
                }
            }

            require(parsedSampleRate > 0 && parsedChannels == 1 && parsedBitsPerSample == 16) {
                "Missing or invalid WAV fmt chunk in ${file.name}"
            }
            require(parsedDataSize >= 0) {
                "Missing WAV data chunk in ${file.name}"
            }

            sampleRate = parsedSampleRate
            channels = parsedChannels
            bitsPerSample = parsedBitsPerSample
            remainingDataBytes = parsedDataSize
        } catch (t: Throwable) {
            input.close()
            throw t
        }
    }

    override fun read(buffer: ShortArray): Int {
        if (closed || buffer.isEmpty() || remainingDataBytes < 2) {
            return -1
        }
        val maxSamplesByRemaining = remainingDataBytes / 2
        val targetBytes = minOf(buffer.size, maxSamplesByRemaining) * 2
        if (byteScratch.size < targetBytes) {
            byteScratch = ByteArray(targetBytes)
        }

        var offset = 0
        while (offset < targetBytes) {
            val n = input.read(byteScratch, offset, targetBytes - offset)
            if (n <= 0) break
            offset += n
        }

        val sampleCount = offset / 2
        if (sampleCount == 0) {
            remainingDataBytes = 0
            return -1
        }

        remainingDataBytes -= sampleCount * 2
        val bb = ByteBuffer.wrap(byteScratch, 0, sampleCount * 2).order(ByteOrder.LITTLE_ENDIAN)
        for (i in 0 until sampleCount) {
            buffer[i] = bb.short
        }
        return sampleCount
    }

    override fun close() {
        if (!closed) {
            closed = true
            input.close()
        }
    }

    private fun readExact(size: Int): ByteArray? {
        val out = ByteArray(size)
        var offset = 0
        while (offset < size) {
            val n = input.read(out, offset, size - offset)
            if (n < 0) return null
            offset += n
        }
        return out
    }

    private fun skipExact(count: Long) {
        var remaining = count
        while (remaining > 0L) {
            val skipped = input.skip(remaining)
            if (skipped > 0L) {
                remaining -= skipped
            } else {
                if (input.read() < 0) break
                remaining -= 1L
            }
        }
    }

    companion object {
        private const val PCM_AUDIO_FORMAT = 1
        private const val PCM_16BIT_MAX = 32_768.0

        /**
         * Computes normalized RMS audio level clamped to `[0f, 1f]`.
         */
        fun computeRmsLevel(samples: ShortArray, count: Int = samples.size): Float {
            val n = count.coerceIn(0, samples.size)
            if (n == 0) return 0f
            var sumSq = 0.0
            for (i in 0 until n) {
                val normalized = samples[i].toDouble() / PCM_16BIT_MAX
                sumSq += normalized * normalized
            }
            val rms = sqrt(sumSq / n)
            return if (rms.isNaN()) 0f else rms.toFloat().coerceIn(0f, 1f)
        }

        /**
         * Convenience helper that reads all samples from a [WavPcmFixtureSource] and returns RMS in `[0f, 1f]`.
         */
        fun computeRmsLevel(file: File): Float {
            WavPcmFixtureSource(file).use { source ->
                val chunk = ShortArray(4096)
                var totalSamples = 0L
                var sumSq = 0.0
                while (true) {
                    val read = source.read(chunk)
                    if (read <= 0) break
                    for (i in 0 until read) {
                        val normalized = chunk[i].toDouble() / PCM_16BIT_MAX
                        sumSq += normalized * normalized
                    }
                    totalSamples += read
                }
                if (totalSamples == 0L) return 0f
                val rms = sqrt(sumSq / totalSamples.toDouble())
                return if (rms.isNaN()) 0f else rms.toFloat().coerceIn(0f, 1f)
            }
        }
    }
}
