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

            var outOffset = 44
            for i in 0..<sampleCount {
                let sample = samples[i]
                let clamped = sample < -1.0 ? -1.0 : (sample > 1.0 ? 1.0 : sample)
                let scaled = clamped < 0 ? clamped * 32768.0 : clamped * 32767.0
                let int16 = Int16(max(-32768.0, min(32767.0, scaled.rounded())))
                let bits = UInt16(bitPattern: int16)
                ptr[outOffset] = UInt8(bits & 0xFF)
                ptr[outOffset + 1] = UInt8((bits >> 8) & 0xFF)
                outOffset += 2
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

/// Records 16 kHz mono 16-bit PCM WAV audio via `AVAudioRecorder` (avoiding `AVAudioEngine`
/// tap/format lifecycle edge cases on iOS) and submits the completed recording to the Hub
/// `/api/voice/transcribe` proxy endpoint.
final class CustomAPISpeechEngine: VoiceRecognitionEngine, @unchecked Sendable {
    typealias TranscribeHandler = @Sendable (Data, String, String, String, [String]) async throws -> String

    let engineBadgeLabel: String
    private let transcribeHandler: TranscribeHandler
    private let captureSource: VoiceAudioCaptureSource?

    private var recorder: AVAudioRecorder?
    private var recordingURL: URL?
    private var meterTask: Task<Void, Never>?
    private var activeLanguage: VoiceLanguageOption = .auto
    private var activeHotwords: [String] = []
    private var isActive = false

    init(
        badgeLabel: String = "Custom API",
        captureSource: VoiceAudioCaptureSource? = nil,
        transcribeHandler: @escaping TranscribeHandler
    ) {
        self.engineBadgeLabel = badgeLabel
        self.captureSource = captureSource
        self.transcribeHandler = transcribeHandler
    }

    func start(
        language: VoiceLanguageOption,
        hotwords: [String],
        onPartial: @escaping @Sendable (String) -> Void,
        onLevel: @escaping @Sendable (Double) -> Void
    ) async throws {
        await cancel()
        activeLanguage = language
        activeHotwords = hotwords

        if let captureSource {
            try await captureSource.start(onSamples: { _ in }, onLevel: onLevel)
            isActive = true
            onPartial("")
            return
        }

        try platformActivateVoiceAudioSession()

        let tmpURL = FileManager.default.temporaryDirectory
            .appendingPathComponent("pebble-asr-\(UUID().uuidString).wav")
        let settings: [String: Any] = [
            AVFormatIDKey: Int(kAudioFormatLinearPCM),
            AVSampleRateKey: 16_000.0,
            AVNumberOfChannelsKey: 1,
            AVLinearPCMBitDepthKey: 16,
            AVLinearPCMIsFloatKey: false,
            AVLinearPCMIsBigEndianKey: false,
        ]

        let rec: AVAudioRecorder
        do {
            rec = try AVAudioRecorder(url: tmpURL, settings: settings)
        } catch {
            platformDeactivateVoiceAudioSession()
            throw VoiceRecognitionError.audioEngineFailed(error.localizedDescription)
        }
        rec.isMeteringEnabled = true
        guard rec.prepareToRecord(), rec.record() else {
            try? FileManager.default.removeItem(at: tmpURL)
            platformDeactivateVoiceAudioSession()
            throw VoiceRecognitionError.audioEngineFailed("Unable to start audio recorder.")
        }

        recorder = rec
        recordingURL = tmpURL
        isActive = true
        onPartial("")

        meterTask = Task.detached(priority: .utility) { [weak self] in
            while !Task.isCancelled {
                guard let self, let activeRec = self.recorder, self.isActive else { break }
                activeRec.updateMeters()
                let power = activeRec.averagePower(forChannel: 0)
                let normalized = Double(min(max((power + 52.0) / 46.0, 0.0), 1.0))
                onLevel(normalized)
                try? await Task.sleep(for: .milliseconds(60))
            }
        }
    }

    func stopAndFinalize() async throws -> String {
        guard isActive else { return "" }
        isActive = false
        meterTask?.cancel()
        meterTask = nil

        let wavData: Data
        if let captureSource {
            let samples = await captureSource.stop()
            guard samples.count > 1600 else {
                throw VoiceRecognitionError.noSpeechDetected
            }
            wavData = WavAudioEncoder.encodePCM16(samples: samples, sampleRate: 16_000)
        } else {
            recorder?.stop()
            recorder = nil
            platformDeactivateVoiceAudioSession()

            guard let url = recordingURL else {
                throw VoiceRecognitionError.noSpeechDetected
            }
            recordingURL = nil
            defer { try? FileManager.default.removeItem(at: url) }

            let fileData = (try? Data(contentsOf: url)) ?? Data()
            // 44-byte WAV header + >= 100 ms of 16 kHz mono 16-bit PCM (3200 bytes)
            guard fileData.count > 44 + 3200 else {
                throw VoiceRecognitionError.noSpeechDetected
            }
            wavData = fileData
        }

        let transcript = try await transcribeHandler(
            wavData,
            "dictation.wav",
            "audio/wav",
            activeLanguage.rawValue,
            activeHotwords
        )
        let cleaned = transcript.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleaned.isEmpty else {
            throw VoiceRecognitionError.noSpeechDetected
        }
        return cleaned
    }

    func cancel() async {
        isActive = false
        meterTask?.cancel()
        meterTask = nil
        if let captureSource {
            await captureSource.cancel()
        }
        if let rec = recorder {
            rec.stop()
            recorder = nil
            platformDeactivateVoiceAudioSession()
        }
        if let url = recordingURL {
            recordingURL = nil
            try? FileManager.default.removeItem(at: url)
        }
    }
}
