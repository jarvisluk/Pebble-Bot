import AVFAudio
import Foundation

/// Encodes mono Float32 PCM samples into a 16-bit little-endian RIFF/WAVE payload.
enum WavAudioEncoder {
    static func encodePCM16(samples: [Float], sampleRate: Int = 16_000) -> Data {
        let numChannels: UInt16 = 1
        let bitsPerSample: UInt16 = 16
        let dataSize = UInt32(samples.count * 2)
        let byteRate = UInt32(sampleRate) * UInt32(numChannels) * UInt32(bitsPerSample / 8)
        let blockAlign = numChannels * (bitsPerSample / 8)

        var data = Data(capacity: 44 + Int(dataSize))
        data.append(contentsOf: "RIFF".utf8)
        appendUInt32LE(&data, 36 + dataSize)
        data.append(contentsOf: "WAVE".utf8)
        data.append(contentsOf: "fmt ".utf8)
        appendUInt32LE(&data, 16)
        appendUInt16LE(&data, 1) // PCM
        appendUInt16LE(&data, numChannels)
        appendUInt32LE(&data, UInt32(sampleRate))
        appendUInt32LE(&data, byteRate)
        appendUInt16LE(&data, blockAlign)
        appendUInt16LE(&data, bitsPerSample)
        data.append(contentsOf: "data".utf8)
        appendUInt32LE(&data, dataSize)

        for sample in samples {
            let clamped = max(-1.0, min(1.0, sample))
            let scaled = clamped < 0 ? clamped * 32768.0 : clamped * 32767.0
            let int16 = Int16(max(-32768.0, min(32767.0, scaled.rounded())))
            appendUInt16LE(&data, UInt16(bitPattern: int16))
        }
        return data
    }

    private static func appendUInt16LE(_ data: inout Data, _ v: UInt16) {
        data.append(UInt8(v & 0xFF))
        data.append(UInt8((v >> 8) & 0xFF))
    }

    private static func appendUInt32LE(_ data: inout Data, _ v: UInt32) {
        data.append(UInt8(v & 0xFF))
        data.append(UInt8((v >> 8) & 0xFF))
        data.append(UInt8((v >> 16) & 0xFF))
        data.append(UInt8((v >> 24) & 0xFF))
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
