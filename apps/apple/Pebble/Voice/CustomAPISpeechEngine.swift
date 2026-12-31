import Accelerate
import AVFAudio
import Foundation

/// Encodes mono Float32 PCM samples into a 16-bit little-endian RIFF/WAVE payload.
enum WavAudioEncoder {
    static func encodePCM16(samples: [Float], sampleRate: Int = 16_000) -> Data {
        let numChannels: UInt16 = 1
        let bitsPerSample: UInt16 = 16
        let sampleCount = samples.count
        let dataSize = UInt32(sampleCount * 2)
        let byteRate = UInt32(sampleRate) * UInt32(numChannels) * UInt32(bitsPerSample / 8)
        let blockAlign = numChannels * (bitsPerSample / 8)

        var data = Data(count: 44 + Int(dataSize))
        data.withUnsafeMutableBytes { rawBuf in
            guard let ptr = rawBuf.baseAddress?.assumingMemoryBound(to: UInt8.self) else { return }
            // "RIFF"
            ptr[0] = 0x52; ptr[1] = 0x49; ptr[2] = 0x46; ptr[3] = 0x46
            writeUInt32LE(ptr, at: 4, 36 + dataSize)
            // "WAVE"
            ptr[8] = 0x57; ptr[9] = 0x41; ptr[10] = 0x56; ptr[11] = 0x45
            // "fmt "
            ptr[12] = 0x66; ptr[13] = 0x6D; ptr[14] = 0x74; ptr[15] = 0x20
            writeUInt32LE(ptr, at: 16, 16)
            writeUInt16LE(ptr, at: 20, 1) // PCM
            writeUInt16LE(ptr, at: 22, numChannels)
            writeUInt32LE(ptr, at: 24, UInt32(sampleRate))
            writeUInt32LE(ptr, at: 28, byteRate)
            writeUInt16LE(ptr, at: 32, blockAlign)
            writeUInt16LE(ptr, at: 34, bitsPerSample)
            // "data"
            ptr[36] = 0x64; ptr[37] = 0x61; ptr[38] = 0x74; ptr[39] = 0x61
            writeUInt32LE(ptr, at: 40, dataSize)

            guard sampleCount > 0 else { return }
            let pcmPtr = UnsafeMutableRawPointer(ptr.advanced(by: 44)).assumingMemoryBound(to: Int16.self)
            samples.withUnsafeBufferPointer { srcBuf in
                guard let src = srcBuf.baseAddress else { return }
                var negOne: Float = -1.0
                var posOne: Float = 1.0
                var scalePos: Float = 32767.0
                // Use Accelerate vDSP for SIMD clamp + float->int16 conversion on contiguous buffers;
                // clamp/round semantics match: -1.0 -> -32768, 0.0 -> 0, +1.0 -> +32767.
                if sampleCount >= 64 {
                    let clamped = [Float](unsafeUninitializedCapacity: sampleCount) { dst, initialized in
                        vDSP_vclip(src, 1, &negOne, &posOne, dst.baseAddress!, 1, vDSP_Length(sampleCount))
                        vDSP_vsmul(dst.baseAddress!, 1, &scalePos, dst.baseAddress!, 1, vDSP_Length(sampleCount))
                        initialized = sampleCount
                    }
                    // Round to nearest int16 using vDSP_vfixr16 (banker's/nearest rounding matches .rounded() on audio range)
                    clamped.withUnsafeBufferPointer { scaledBuf in
                        vDSP_vfixr16(scaledBuf.baseAddress!, 1, pcmPtr, 1, vDSP_Length(sampleCount))
                    }
                    // Preserve exact -1.0 -> -32768 boundary (since -1.0 * 32767.0 == -32767)
                    for i in 0..<sampleCount where src[i] <= -1.0 {
                        pcmPtr[i] = Int16.min.littleEndian
                    }
                    #if _endian(big)
                    for i in 0..<sampleCount {
                        pcmPtr[i] = pcmPtr[i].littleEndian
                    }
                    #endif
                } else {
                    for i in 0..<sampleCount {
                        let sample = src[i]
                        let clamped = sample < -1.0 ? -1.0 : (sample > 1.0 ? 1.0 : sample)
                        let scaled = clamped < 0 ? clamped * 32768.0 : clamped * 32767.0
                        pcmPtr[i] = Int16(max(-32768.0, min(32767.0, scaled.rounded()))).littleEndian
                    }
                }
            }
        }
        return data
    }

    @inline(__always)
    private static func writeUInt16LE(_ ptr: UnsafeMutablePointer<UInt8>, at offset: Int, _ v: UInt16) {
        ptr[offset] = UInt8(v & 0xFF)
        ptr[offset + 1] = UInt8((v >> 8) & 0xFF)
    }

    @inline(__always)
    private static func writeUInt32LE(_ ptr: UnsafeMutablePointer<UInt8>, at offset: Int, _ v: UInt32) {
        ptr[offset] = UInt8(v & 0xFF)
        ptr[offset + 1] = UInt8((v >> 8) & 0xFF)
        ptr[offset + 2] = UInt8((v >> 16) & 0xFF)
        ptr[offset + 3] = UInt8((v >> 24) & 0xFF)
    }
}

/// Silence-boundary VAD chunker for 16 kHz mono Float32 PCM audio.
/// Splits long dictations on natural pauses so completed speech segments upload
/// and render incrementally while the user is still speaking (zero duplicate upload).
final class VoiceVadChunker: @unchecked Sendable {
    static let sampleRate: Int = 16_000
    static let defaultMinSpeechSamples: Int = 32_000   // 2.0 s before eligible to split
    static let defaultSilenceFlushSamples: Int = 8_800 // 0.55 s silence triggers chunk split
    static let defaultMinFinalSamples: Int = 1_600     // 0.10 s minimum segment length
    static let defaultSpeechRMSThreshold: Float = 0.015

    private let lock = NSLock()
    private let minSpeechSamples: Int
    private let silenceFlushSamples: Int
    private let minFinalSamples: Int
    private let speechRMSThreshold: Float

    private var buffer: [Float] = []
    private var speechSamplesInBuffer: Int = 0
    private var trailingSilenceSamples: Int = 0

    init(
        minSpeechSamples: Int = defaultMinSpeechSamples,
        silenceFlushSamples: Int = defaultSilenceFlushSamples,
        minFinalSamples: Int = defaultMinFinalSamples,
        speechRMSThreshold: Float = defaultSpeechRMSThreshold
    ) {
        self.minSpeechSamples = minSpeechSamples
        self.silenceFlushSamples = silenceFlushSamples
        self.minFinalSamples = minFinalSamples
        self.speechRMSThreshold = speechRMSThreshold
    }

    /// Appends samples and returns any completed speech segment ready for immediate transcription.
    func append(_ samples: [Float]) -> [Float]? {
        samples.withUnsafeBufferPointer { append($0) }
    }

    /// Zero-allocation tap-thread entry point: appends PCM samples directly from an audio buffer pointer.
    func append(_ samples: UnsafeBufferPointer<Float>) -> [Float]? {
        guard !samples.isEmpty else { return nil }
        let rms = Self.computeRMS(samples)
        let isSpeech = rms >= speechRMSThreshold

        lock.lock()
        defer { lock.unlock() }

        buffer.append(contentsOf: samples)
        if isSpeech {
            speechSamplesInBuffer += samples.count
            trailingSilenceSamples = 0
        } else if speechSamplesInBuffer > 0 {
            trailingSilenceSamples += samples.count
        }

        if speechSamplesInBuffer >= minSpeechSamples && trailingSilenceSamples >= silenceFlushSamples {
            let chunk = buffer
            buffer.removeAll(keepingCapacity: true)
            speechSamplesInBuffer = 0
            trailingSilenceSamples = 0
            return chunk
        }
        return nil
    }

    /// Flushes remaining buffered audio on stop. Returns nil if below minimum duration.
    func flushRemaining(requireSpeech: Bool) -> [Float]? {
        lock.lock()
        defer { lock.unlock() }
        let remaining = buffer
        let hadSpeech = speechSamplesInBuffer > 0
        buffer.removeAll(keepingCapacity: false)
        speechSamplesInBuffer = 0
        trailingSilenceSamples = 0
        guard remaining.count >= minFinalSamples else { return nil }
        if requireSpeech && !hadSpeech { return nil }
        return remaining
    }

    func reset() {
        lock.lock()
        buffer.removeAll(keepingCapacity: false)
        speechSamplesInBuffer = 0
        trailingSilenceSamples = 0
        lock.unlock()
    }

    private static func computeRMS(_ samples: UnsafeBufferPointer<Float>) -> Float {
        guard let base = samples.baseAddress, !samples.isEmpty else { return 0 }
        var sumSq: Float = 0
        vDSP_svesq(base, 1, &sumSq, vDSP_Length(samples.count))
        return sqrt(sumSq / Float(samples.count))
    }
}

/// Captures 16 kHz mono PCM audio in memory via `AVAudioEngine` (zero disk temp-file lag,
/// 220ms tail-buffer flush on release, and VAD silence-chunked progressive upload) and submits
/// segments to Hub's `/api/voice/transcribe` proxy endpoint.
final class CustomAPISpeechEngine: VoiceRecognitionEngine, @unchecked Sendable {
    typealias TranscribeHandler = @Sendable (Data, String, String, String, [String]) async throws -> String

    private static let audioQueue = DispatchQueue(label: "ai.pebble.voice.customapi.audio", qos: .userInteractive)

    let engineBadgeLabel: String
    private let transcribeHandler: TranscribeHandler
    private let captureSource: VoiceAudioCaptureSource?
    private let tailFlushMs: Int
    private let chunker: VoiceVadChunker

    private var audioEngine: AVAudioEngine?
    private var activeLanguage: VoiceLanguageOption = .auto
    private var activeHotwords: [String] = []
    private var onPartialCallback: (@Sendable (String) -> Void)?
    private var isActive = false
    private var runGeneration: UInt64 = 0

    private let segmentLock = NSLock()
    private var segmentTasks: [Task<String?, Never>] = []
    private var completedSegments: [String] = []

    init(
        badgeLabel: String = "Custom API",
        captureSource: VoiceAudioCaptureSource? = nil,
        tailFlushMs: Int = SystemSpeechEngine.defaultTailFlushMs,
        chunker: VoiceVadChunker = VoiceVadChunker(),
        transcribeHandler: @escaping TranscribeHandler
    ) {
        self.engineBadgeLabel = badgeLabel
        self.captureSource = captureSource
        self.tailFlushMs = max(0, tailFlushMs)
        self.chunker = chunker
        self.transcribeHandler = transcribeHandler
    }

    func prewarm(language: VoiceLanguageOption) async {
        await withCheckedContinuation { cont in
            Self.audioQueue.async {
                platformPrewarmVoiceAudioSession()
                cont.resume()
            }
        }
    }

    private func enqueueChunkForStreamingTranscription(_ chunk: [Float], generation: UInt64) {
        let (language, hotwords, sameGen) = segmentLock.withLock { () -> (String, [String], Bool) in
            (activeLanguage.rawValue, activeHotwords, runGeneration == generation)
        }
        guard sameGen else { return }
        let handler = transcribeHandler
        let wavData = WavAudioEncoder.encodePCM16(samples: chunk, sampleRate: VoiceVadChunker.sampleRate)

        let task = Task<String?, Never> { [weak self] in
            guard let self else { return nil }
            do {
                let text = try await handler(wavData, "dictation.wav", "audio/wav", language, hotwords)
                    .trimmingCharacters(in: .whitespacesAndNewlines)
                guard !Task.isCancelled, !text.isEmpty else { return nil }
                let (partialToEmit, onPartial): (String?, (@Sendable (String) -> Void)?) = self.segmentLock.withLock {
                    guard self.runGeneration == generation else { return (nil, nil) }
                    self.completedSegments.append(text)
                    return (Self.joinTranscriptSegments(self.completedSegments), self.onPartialCallback)
                }
                if let partialToEmit {
                    onPartial?(partialToEmit)
                }
                return text
            } catch {
                return nil
            }
        }

        segmentLock.lock()
        if runGeneration == generation {
            segmentTasks.append(task)
        } else {
            task.cancel()
        }
        segmentLock.unlock()
    }

    static func joinTranscriptSegments(_ segments: [String]) -> String {
        var result = ""
        for raw in segments {
            let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !trimmed.isEmpty else { continue }
            if result.isEmpty {
                result = trimmed
            } else if Self.needsSpaceBetween(result, trimmed) {
                result += " " + trimmed
            } else {
                result += trimmed
            }
        }
        return result
    }

    private static func needsSpaceBetween(_ lhs: String, _ rhs: String) -> Bool {
        guard let last = lhs.unicodeScalars.last, let first = rhs.unicodeScalars.first else {
            return false
        }
        return last.isASCII && first.isASCII && !CharacterSet.whitespacesAndNewlines.contains(last)
    }

    func start(
        language: VoiceLanguageOption,
        hotwords: [String],
        onPartial: @escaping @Sendable (String) -> Void,
        onLevel: @escaping @Sendable (Double) -> Void
    ) async throws {
        await cancel()
        let generation = segmentLock.withLock { () -> UInt64 in
            runGeneration &+= 1
            segmentTasks.removeAll()
            completedSegments.removeAll()
            activeLanguage = language
            activeHotwords = hotwords
            onPartialCallback = onPartial
            return runGeneration
        }
        chunker.reset()

        if let captureSource {
            try await captureSource.start(
                onSamples: { [weak self] samples in
                    guard let self else { return }
                    if let chunk = self.chunker.append(samples) {
                        self.enqueueChunkForStreamingTranscription(chunk, generation: generation)
                    }
                },
                onLevel: onLevel
            )
            isActive = true
            onPartial("")
            return
        }

        let chunkerRef = chunker
        let engine = try await withCheckedThrowingContinuation { (cont: CheckedContinuation<AVAudioEngine, Error>) in
            Self.audioQueue.async { [weak self] in
                do {
                    try platformActivateVoiceAudioSession()
                    let engine = AVAudioEngine()
                    let inputNode = engine.inputNode
                    let inputFormat = inputNode.outputFormat(forBus: 0)
                    guard inputFormat.sampleRate > 0, inputFormat.channelCount > 0 else {
                        platformDeactivateVoiceAudioSession()
                        throw VoiceRecognitionError.audioEngineFailed("No microphone input available.")
                    }
                    guard let targetFormat = AVAudioFormat(
                        commonFormat: .pcmFormatFloat32,
                        sampleRate: Double(VoiceVadChunker.sampleRate),
                        channels: 1,
                        interleaved: false
                    ) else {
                        platformDeactivateVoiceAudioSession()
                        throw VoiceRecognitionError.audioEngineFailed("Unable to create 16 kHz mono audio format.")
                    }
                    let converter: AVAudioConverter? = (inputFormat != targetFormat)
                        ? AVAudioConverter(from: inputFormat, to: targetFormat)
                        : nil

                    inputNode.removeTap(onBus: 0)
                    inputNode.installTap(onBus: 0, bufferSize: 1024, format: inputFormat) { [weak self] buffer, _ in
                        onLevel(VoiceAudioMeter.rmsLevel(from: buffer))
                        guard let converted = SystemSpeechEngine.convertOrCopyPCMBuffer(
                            buffer,
                            converter: converter,
                            targetFormat: targetFormat
                        ),
                        let ptr = converted.floatChannelData?[0],
                        converted.frameLength > 0 else {
                            return
                        }
                        let samples = UnsafeBufferPointer(start: ptr, count: Int(converted.frameLength))
                        if let completedChunk = chunkerRef.append(samples) {
                            self?.enqueueChunkForStreamingTranscription(completedChunk, generation: generation)
                        }
                    }

                    engine.prepare()
                    try engine.start()
                    cont.resume(returning: engine)
                } catch {
                    platformDeactivateVoiceAudioSession()
                    cont.resume(throwing: VoiceRecognitionError.audioEngineFailed(error.localizedDescription))
                }
            }
        }

        audioEngine = engine
        isActive = true
        onPartial("")
    }

    func stopAndFinalize() async throws -> String {
        guard isActive else { return "" }
        let generation = segmentLock.withLock { runGeneration }

        let tailSamples: [Float]?
        if let captureSource {
            isActive = false
            let sourceSamples = await captureSource.stop()
            let remaining = chunker.flushRemaining(requireSpeech: false)
            let hadStreamed = segmentLock.withLock { !segmentTasks.isEmpty }
            if let remaining {
                tailSamples = remaining
            } else if !hadStreamed && sourceSamples.count > VoiceVadChunker.defaultMinFinalSamples {
                tailSamples = sourceSamples
            } else {
                tailSamples = nil
            }
        } else {
            // Brief tail flush so trailing syllables finish entering the tap before stopping.
            if tailFlushMs > 0 {
                try? await Task.sleep(for: .milliseconds(tailFlushMs))
            }
            let stillSameGen = segmentLock.withLock { runGeneration == generation }
            guard isActive, stillSameGen else { return "" }
            isActive = false

            let engineToStop = audioEngine
            audioEngine = nil
            await withCheckedContinuation { cont in
                Self.audioQueue.async {
                    if let engineToStop {
                        engineToStop.inputNode.removeTap(onBus: 0)
                        engineToStop.stop()
                    }
                    platformDeactivateVoiceAudioSession()
                    cont.resume()
                }
            }
            let hadStreamed = segmentLock.withLock { !segmentTasks.isEmpty }
            tailSamples = chunker.flushRemaining(requireSpeech: hadStreamed)
        }

        let inFlightTasks = segmentLock.withLock { segmentTasks }
        var orderedSegments: [String] = []
        for task in inFlightTasks {
            if let seg = await task.value, !seg.isEmpty {
                orderedSegments.append(seg)
            }
        }

        if let tailSamples, !tailSamples.isEmpty {
            let wavData = WavAudioEncoder.encodePCM16(samples: tailSamples, sampleRate: VoiceVadChunker.sampleRate)
            let transcript = try await transcribeHandler(
                wavData,
                "dictation.wav",
                "audio/wav",
                activeLanguage.rawValue,
                activeHotwords
            ).trimmingCharacters(in: .whitespacesAndNewlines)
            if !transcript.isEmpty {
                orderedSegments.append(transcript)
            }
        }

        let combined = Self.joinTranscriptSegments(orderedSegments)
        guard !combined.isEmpty else {
            throw VoiceRecognitionError.noSpeechDetected
        }
        return combined
    }

    func cancel() async {
        isActive = false
        let tasksToCancel: [Task<String?, Never>] = segmentLock.withLock {
            runGeneration &+= 1
            onPartialCallback = nil
            let copy = segmentTasks
            segmentTasks.removeAll()
            completedSegments.removeAll()
            return copy
        }
        for task in tasksToCancel {
            task.cancel()
        }
        chunker.reset()
        if let captureSource {
            await captureSource.cancel()
        }
        if let engineToStop = audioEngine {
            audioEngine = nil
            await withCheckedContinuation { cont in
                Self.audioQueue.async {
                    engineToStop.inputNode.removeTap(onBus: 0)
                    engineToStop.stop()
                    platformDeactivateVoiceAudioSession()
                    cont.resume()
                }
            }
        }
    }
}
