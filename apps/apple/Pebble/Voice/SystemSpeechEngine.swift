import AVFAudio
import Foundation
import Speech

protocol VoiceRecognitionEngine: AnyObject {
    var engineBadgeLabel: String { get }
    func start(
        language: VoiceLanguageOption,
        hotwords: [String],
        onPartial: @escaping @Sendable (String) -> Void,
        onLevel: @escaping @Sendable (Double) -> Void
    ) async throws
    func stopAndFinalize() async throws -> String
    func cancel() async
}

enum VoiceRecognitionError: LocalizedError, Sendable {
    case microphonePermissionDenied
    case speechPermissionDenied
    case recognizerUnavailable
    case audioEngineFailed(String)
    case modelUnavailable(String)
    case runtimeFailed(String)
    case noSpeechDetected

    var errorDescription: String? {
        switch self {
        case .microphonePermissionDenied:
            return "Microphone permission is required."
        case .speechPermissionDenied:
            return "Speech recognition permission is required."
        case .recognizerUnavailable:
            return "Speech recognizer is unavailable."
        case .audioEngineFailed(let msg):
            return msg
        case .modelUnavailable(let msg):
            return msg
        case .runtimeFailed(let msg):
            return msg
        case .noSpeechDetected:
            return "No speech detected."
        }
    }
}

enum VoiceAudioMeter {
    static func rmsLevel(from buffer: AVAudioPCMBuffer) -> Double {
        guard let channelData = buffer.floatChannelData?[0] else { return 0 }
        let frameCount = Int(buffer.frameLength)
        guard frameCount > 0 else { return 0 }
        var sum: Float = 0
        for i in 0..<frameCount {
            let s = channelData[i]
            sum += s * s
        }
        return rmsLevel(fromRMS: sqrt(sum / Float(frameCount)))
    }

    static func rmsLevel(from samples: [Float]) -> Double {
        guard !samples.isEmpty else { return 0 }
        var sum: Float = 0
        for s in samples {
            sum += s * s
        }
        return rmsLevel(fromRMS: sqrt(sum / Float(samples.count)))
    }

    private static func rmsLevel(fromRMS rms: Float) -> Double {
        // Convert to gentle 0...1 visual level
        let db = 20.0 * log10(max(rms, 1e-5))
        let normalized = (db + 52.0) / 46.0
        return Double(min(max(normalized, 0.0), 1.0))
    }
}

final class SystemSpeechEngine: VoiceRecognitionEngine, @unchecked Sendable {
    var engineBadgeLabel: String {
        if #available(iOS 26.0, macOS 26.0, *) {
            return "SpeechAnalyzer"
        }
        return "Speech"
    }

    private var audioEngine: AVAudioEngine?
    private var legacyRequest: SFSpeechAudioBufferRecognitionRequest?
    private var legacyTask: SFSpeechRecognitionTask?
    private var latestTranscript: String = ""
    private var isActive = false

    #if canImport(Speech)
    private var modernInputContinuation: Any?
    private var modernAnalyzer: Any?
    private var modernResultTask: Task<Void, Never>?
    #endif

    static func requestPermissions() async -> Result<Void, VoiceRecognitionError> {
        let micGranted: Bool = await withCheckedContinuation { cont in
            AVAudioApplication.requestRecordPermission { granted in
                cont.resume(returning: granted)
            }
        }
        guard micGranted else { return .failure(.microphonePermissionDenied) }

        let speechStatus: SFSpeechRecognizerAuthorizationStatus = await withCheckedContinuation { cont in
            SFSpeechRecognizer.requestAuthorization { status in
                cont.resume(returning: status)
            }
        }
        switch speechStatus {
        case .authorized:
            return .success(())
        default:
            return .failure(.speechPermissionDenied)
        }
    }

    func start(
        language: VoiceLanguageOption,
        hotwords: [String],
        onPartial: @escaping @Sendable (String) -> Void,
        onLevel: @escaping @Sendable (Double) -> Void
    ) async throws {
        await cancel()
        latestTranscript = ""

        let locale = language.resolvedLocale
        if #available(iOS 26.0, macOS 26.0, *) {
            do {
                try await startModernAnalyzer(
                    locale: locale,
                    onPartial: onPartial,
                    onLevel: onLevel
                )
                return
            } catch {
                // Fall back to SFSpeechRecognizer if SpeechAnalyzer asset isn't available yet.
            }
        }
        try startLegacyRecognizer(
            locale: locale,
            hotwords: hotwords,
            onPartial: onPartial,
            onLevel: onLevel
        )
    }

    @available(iOS 26.0, macOS 26.0, *)
    private func startModernAnalyzer(
        locale: Locale,
        onPartial: @escaping @Sendable (String) -> Void,
        onLevel: @escaping @Sendable (Double) -> Void
    ) async throws {
        guard SpeechTranscriber.isAvailable else {
            throw VoiceRecognitionError.recognizerUnavailable
        }
        let targetLocale = (await SpeechTranscriber.supportedLocale(equivalentTo: locale)) ?? locale
        let transcriber = SpeechTranscriber(
            locale: targetLocale,
            preset: .progressiveTranscription
        )
        let status = await AssetInventory.status(forModules: [transcriber])
        if status == .unsupported {
            throw VoiceRecognitionError.recognizerUnavailable
        }
        if status != .installed {
            if let installRequest = try? await AssetInventory.assetInstallationRequest(supporting: [transcriber]) {
                try? await installRequest.downloadAndInstall()
            }
        }
        let finalStatus = await AssetInventory.status(forModules: [transcriber])
        guard finalStatus == .installed else {
            throw VoiceRecognitionError.recognizerUnavailable
        }

        let engine = AVAudioEngine()
        let inputNode = engine.inputNode
        let inputFormat = inputNode.outputFormat(forBus: 0)
        guard inputFormat.sampleRate > 0, inputFormat.channelCount > 0 else {
            throw VoiceRecognitionError.audioEngineFailed("No microphone input available.")
        }

        let (inputStream, continuation) = AsyncStream<AnalyzerInput>.makeStream()
        let analyzer = SpeechAnalyzer(modules: [transcriber])
        try await analyzer.prepareToAnalyze(in: inputFormat)

        try platformActivateVoiceAudioSession()

        self.audioEngine = engine
        self.modernInputContinuation = continuation
        self.modernAnalyzer = analyzer
        self.isActive = true

        inputNode.installTap(onBus: 0, bufferSize: 1024, format: inputFormat) { buffer, _ in
            let level = VoiceAudioMeter.rmsLevel(from: buffer)
            onLevel(level)
            continuation.yield(AnalyzerInput(buffer: buffer))
        }

        engine.prepare()
        do {
            try engine.start()
        } catch {
            inputNode.removeTap(onBus: 0)
            continuation.finish()
            throw VoiceRecognitionError.audioEngineFailed(error.localizedDescription)
        }

        self.modernResultTask = Task { [weak self] in
            var finalizedPrefix = ""
            do {
                for try await result in transcriber.results {
                    let chunk = String(result.text.characters)
                    if result.isFinal {
                        finalizedPrefix += chunk
                        let text = finalizedPrefix.trimmingCharacters(in: .whitespacesAndNewlines)
                        self?.latestTranscript = text
                        onPartial(text)
                    } else {
                        let text = (finalizedPrefix + chunk).trimmingCharacters(in: .whitespacesAndNewlines)
                        self?.latestTranscript = text
                        onPartial(text)
                    }
                }
            } catch {
                // Stream cancelled or completed
            }
        }

        try await analyzer.start(inputSequence: inputStream)
    }

    private func startLegacyRecognizer(
        locale: Locale,
        hotwords: [String],
        onPartial: @escaping @Sendable (String) -> Void,
        onLevel: @escaping @Sendable (Double) -> Void
    ) throws {
        guard let recognizer = SFSpeechRecognizer(locale: locale) ?? SFSpeechRecognizer() else {
            throw VoiceRecognitionError.recognizerUnavailable
        }
        guard recognizer.isAvailable else {
            throw VoiceRecognitionError.recognizerUnavailable
        }

        let request = SFSpeechAudioBufferRecognitionRequest()
        request.shouldReportPartialResults = true
        if recognizer.supportsOnDeviceRecognition {
            request.requiresOnDeviceRecognition = true
        }
        if !hotwords.isEmpty {
            request.contextualStrings = Array(hotwords.prefix(32))
        }

        try platformActivateVoiceAudioSession()

        let engine = AVAudioEngine()
        let inputNode = engine.inputNode
        let format = inputNode.outputFormat(forBus: 0)
        guard format.sampleRate > 0, format.channelCount > 0 else {
            throw VoiceRecognitionError.audioEngineFailed("No microphone input available.")
        }

        self.audioEngine = engine
        self.legacyRequest = request
        self.isActive = true

        inputNode.installTap(onBus: 0, bufferSize: 1024, format: format) { buffer, _ in
            request.append(buffer)
            onLevel(VoiceAudioMeter.rmsLevel(from: buffer))
        }

        engine.prepare()
        do {
            try engine.start()
        } catch {
            inputNode.removeTap(onBus: 0)
            throw VoiceRecognitionError.audioEngineFailed(error.localizedDescription)
        }

        self.legacyTask = recognizer.recognitionTask(with: request) { [weak self] result, _ in
            guard let self, let result else { return }
            let text = result.bestTranscription.formattedString.trimmingCharacters(in: .whitespacesAndNewlines)
            self.latestTranscript = text
            onPartial(text)
        }
    }

    func stopAndFinalize() async throws -> String {
        guard isActive else { return latestTranscript }
        isActive = false
        stopAudioTap()

        if #available(iOS 26.0, macOS 26.0, *) {
            if let cont = modernInputContinuation as? AsyncStream<AnalyzerInput>.Continuation {
                cont.finish()
            }
            modernInputContinuation = nil
            if let analyzer = modernAnalyzer as? SpeechAnalyzer {
                try? await analyzer.finalizeAndFinishThroughEndOfInput()
            }
            modernAnalyzer = nil
            // Allow final result event to flush briefly
            try? await Task.sleep(for: .milliseconds(120))
            modernResultTask?.cancel()
            modernResultTask = nil
        }

        legacyRequest?.endAudio()
        if legacyTask != nil {
            try? await Task.sleep(for: .milliseconds(150))
            legacyTask?.finish()
        }
        legacyTask = nil
        legacyRequest = nil

        platformDeactivateVoiceAudioSession()

        return latestTranscript.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    func cancel() async {
        isActive = false
        stopAudioTap()

        if #available(iOS 26.0, macOS 26.0, *) {
            if let cont = modernInputContinuation as? AsyncStream<AnalyzerInput>.Continuation {
                cont.finish()
            }
            modernInputContinuation = nil
            if let analyzer = modernAnalyzer as? SpeechAnalyzer {
                await analyzer.cancelAndFinishNow()
            }
            modernAnalyzer = nil
            modernResultTask?.cancel()
            modernResultTask = nil
        }

        legacyRequest?.endAudio()
        legacyTask?.cancel()
        legacyTask = nil
        legacyRequest = nil
        latestTranscript = ""

        platformDeactivateVoiceAudioSession()
    }

    private func stopAudioTap() {
        if let engine = audioEngine {
            engine.inputNode.removeTap(onBus: 0)
            engine.stop()
        }
        audioEngine = nil
    }
}
