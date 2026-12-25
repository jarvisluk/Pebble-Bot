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
    private enum ModernAssetCacheState {
        case installed
        case downloading
        case unsupported
    }

    private static let audioQueue = DispatchQueue(label: "ai.pebble.voice.audio", qos: .userInteractive)
    private static let cacheLock = NSLock()
    private static var cachedModernLocale: [String: Locale] = [:]
    private static var cachedModernAssetState: [String: ModernAssetCacheState] = [:]
    private static var cachedLegacyRecognizers: [String: SFSpeechRecognizer] = [:]

    private static func runOnAudioQueue<T: Sendable>(
        _ work: @escaping @Sendable () throws -> T
    ) async throws -> T {
        try await withCheckedThrowingContinuation { cont in
            audioQueue.async {
                do {
                    cont.resume(returning: try work())
                } catch {
                    cont.resume(throwing: error)
                }
            }
        }
    }

    private static func runOnAudioQueue(
        _ work: @escaping @Sendable () -> Void
    ) async {
        await withCheckedContinuation { cont in
            audioQueue.async {
                work()
                cont.resume()
            }
        }
    }

    private static func legacyRecognizer(for locale: Locale) -> SFSpeechRecognizer? {
        let key = locale.identifier
        cacheLock.lock()
        if let cached = cachedLegacyRecognizers[key] {
            cacheLock.unlock()
            return cached
        }
        cacheLock.unlock()

        guard let created = SFSpeechRecognizer(locale: locale) ?? SFSpeechRecognizer() else {
            return nil
        }
        cacheLock.lock()
        cachedLegacyRecognizers[key] = created
        cacheLock.unlock()
        return created
    }

    static func clearCachesForTesting() {
        cacheLock.lock()
        cachedModernLocale.removeAll()
        cachedModernAssetState.removeAll()
        cachedLegacyRecognizers.removeAll()
        cacheLock.unlock()
    }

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

    nonisolated static func convertOrCopyPCMBuffer(
        _ buffer: AVAudioPCMBuffer,
        converter: AVAudioConverter?,
        targetFormat: AVAudioFormat
    ) -> AVAudioPCMBuffer? {
        guard buffer.frameLength > 0 else { return nil }

        if let converter, buffer.format != targetFormat {
            let ratio = targetFormat.sampleRate / max(buffer.format.sampleRate, 1)
            let outCapacity = AVAudioFrameCount(max(1, Int(ceil(Double(buffer.frameLength) * ratio)) + 16))
            guard let converted = AVAudioPCMBuffer(pcmFormat: targetFormat, frameCapacity: outCapacity) else {
                return nil
            }
            var conversionError: NSError?
            var consumed = false
            let status = converter.convert(to: converted, error: &conversionError) { _, outStatus in
                if consumed {
                    outStatus.pointee = .noDataNow
                    return nil
                }
                consumed = true
                outStatus.pointee = .haveData
                return buffer
            }
            guard status != .error, conversionError == nil, converted.frameLength > 0 else {
                return nil
            }
            return converted
        }

        // Same format: deep-copy into a fresh owned buffer because AVAudioEngine reuses tap buffers.
        guard let copy = AVAudioPCMBuffer(pcmFormat: buffer.format, frameCapacity: buffer.frameLength) else {
            return nil
        }
        copy.frameLength = buffer.frameLength
        let srcList = UnsafeMutableAudioBufferListPointer(buffer.mutableAudioBufferList)
        let dstList = UnsafeMutableAudioBufferListPointer(copy.mutableAudioBufferList)
        let count = min(srcList.count, dstList.count)
        for i in 0..<count {
            let bytes = Int(srcList[i].mDataByteSize)
            if bytes > 0, let src = srcList[i].mData, let dst = dstList[i].mData {
                let copyBytes = min(bytes, Int(dstList[i].mDataByteSize))
                memcpy(dst, src, copyBytes)
                dstList[i].mDataByteSize = UInt32(copyBytes)
            }
        }
        return copy
    }

    nonisolated static func cachedPermissionsStatus() -> Result<Void, VoiceRecognitionError>? {
        let micPerm = AVAudioApplication.shared.recordPermission
        if micPerm == .denied {
            return .failure(.microphonePermissionDenied)
        }
        let speechStatus = SFSpeechRecognizer.authorizationStatus()
        if speechStatus == .denied || speechStatus == .restricted {
            return .failure(.speechPermissionDenied)
        }
        if micPerm == .granted && speechStatus == .authorized {
            return .success(())
        }
        return nil
    }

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
        try await startLegacyRecognizer(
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
        let cacheKey = locale.identifier
        let cachedLocale: Locale?
        let cachedState: ModernAssetCacheState?
        Self.cacheLock.lock()
        cachedLocale = Self.cachedModernLocale[cacheKey]
        cachedState = Self.cachedModernAssetState[cacheKey]
        Self.cacheLock.unlock()

        if let cachedState, cachedState != .installed {
            throw VoiceRecognitionError.recognizerUnavailable
        }

        let targetLocale: Locale
        if let cachedLocale {
            targetLocale = cachedLocale
        } else {
            targetLocale = (await SpeechTranscriber.supportedLocale(equivalentTo: locale)) ?? locale
            Self.cacheLock.lock()
            Self.cachedModernLocale[cacheKey] = targetLocale
            Self.cacheLock.unlock()
        }

        let transcriber = SpeechTranscriber(
            locale: targetLocale,
            preset: .progressiveTranscription
        )

        if cachedState != .installed {
            let status = await AssetInventory.status(forModules: [transcriber])
            if status == .unsupported {
                Self.cacheLock.lock()
                Self.cachedModernAssetState[cacheKey] = .unsupported
                Self.cacheLock.unlock()
                throw VoiceRecognitionError.recognizerUnavailable
            }
            if status != .installed {
                Self.cacheLock.lock()
                let shouldStartDownload = Self.cachedModernAssetState[cacheKey] != .downloading
                Self.cachedModernAssetState[cacheKey] = .downloading
                Self.cacheLock.unlock()

                if shouldStartDownload {
                    // Do not block live dictation on asset download; warm it once in background and fall back immediately.
                    Task.detached(priority: .background) {
                        if let installRequest = try? await AssetInventory.assetInstallationRequest(supporting: [transcriber]) {
                            try? await installRequest.downloadAndInstall()
                            let refreshed = await AssetInventory.status(forModules: [transcriber])
                            Self.cacheLock.lock()
                            if refreshed == .installed {
                                Self.cachedModernAssetState[cacheKey] = .installed
                            } else {
                                Self.cachedModernAssetState.removeValue(forKey: cacheKey)
                            }
                            Self.cacheLock.unlock()
                        } else {
                            Self.cacheLock.lock()
                            Self.cachedModernAssetState.removeValue(forKey: cacheKey)
                            Self.cacheLock.unlock()
                        }
                    }
                }
                throw VoiceRecognitionError.recognizerUnavailable
            }
            Self.cacheLock.lock()
            Self.cachedModernAssetState[cacheKey] = .installed
            Self.cacheLock.unlock()
        }

        // Activate AVAudioSession and inspect hardware format off @MainActor on dedicated serial audio queue.
        let (engine, inputFormat) = try await Self.runOnAudioQueue { () throws -> (AVAudioEngine, AVAudioFormat) in
            try platformActivateVoiceAudioSession()
            let engine = AVAudioEngine()
            let inputFormat = engine.inputNode.outputFormat(forBus: 0)
            guard inputFormat.sampleRate > 0, inputFormat.channelCount > 0 else {
                throw VoiceRecognitionError.audioEngineFailed("No microphone input available.")
            }
            return (engine, inputFormat)
        }

        let targetFormat = await SpeechAnalyzer.bestAvailableAudioFormat(compatibleWith: [transcriber]) ?? inputFormat
        let converter: AVAudioConverter? = (inputFormat != targetFormat)
            ? AVAudioConverter(from: inputFormat, to: targetFormat)
            : nil

        let (inputStream, continuation) = AsyncStream<AnalyzerInput>.makeStream()
        let analyzer = SpeechAnalyzer(modules: [transcriber])
        try await analyzer.prepareToAnalyze(in: targetFormat)

        self.audioEngine = engine
        self.modernInputContinuation = continuation
        self.modernAnalyzer = analyzer
        self.isActive = true

        do {
            try await Self.runOnAudioQueue {
                let inputNode = engine.inputNode
                inputNode.removeTap(onBus: 0)
                inputNode.installTap(onBus: 0, bufferSize: 1024, format: inputFormat) { buffer, _ in
                    let level = VoiceAudioMeter.rmsLevel(from: buffer)
                    onLevel(level)
                    if let safeBuffer = SystemSpeechEngine.convertOrCopyPCMBuffer(
                        buffer,
                        converter: converter,
                        targetFormat: targetFormat
                    ) {
                        continuation.yield(AnalyzerInput(buffer: safeBuffer))
                    }
                }
                engine.prepare()
                do {
                    try engine.start()
                } catch {
                    inputNode.removeTap(onBus: 0)
                    continuation.finish()
                    throw VoiceRecognitionError.audioEngineFailed(error.localizedDescription)
                }
            }
        } catch {
            self.isActive = false
            self.audioEngine = nil
            self.modernInputContinuation = nil
            self.modernAnalyzer = nil
            throw error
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
    ) async throws {
        guard let recognizer = Self.legacyRecognizer(for: locale) else {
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

        // Activate AVAudioSession, install tap, prepare and start AVAudioEngine off @MainActor.
        let engine = try await Self.runOnAudioQueue { () throws -> AVAudioEngine in
            try platformActivateVoiceAudioSession()
            let engine = AVAudioEngine()
            let inputNode = engine.inputNode
            let format = inputNode.outputFormat(forBus: 0)
            guard format.sampleRate > 0, format.channelCount > 0 else {
                throw VoiceRecognitionError.audioEngineFailed("No microphone input available.")
            }

            inputNode.removeTap(onBus: 0)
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
            return engine
        }

        self.audioEngine = engine
        self.legacyRequest = request
        self.isActive = true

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
        let engineToStop = audioEngine
        audioEngine = nil
        await Self.runOnAudioQueue {
            if let engineToStop {
                engineToStop.inputNode.removeTap(onBus: 0)
                engineToStop.stop()
            }
        }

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

        await Self.runOnAudioQueue {
            platformDeactivateVoiceAudioSession()
        }

        return latestTranscript.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    func cancel() async {
        isActive = false
        let engineToStop = audioEngine
        audioEngine = nil
        await Self.runOnAudioQueue {
            if let engineToStop {
                engineToStop.inputNode.removeTap(onBus: 0)
                engineToStop.stop()
            }
        }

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

        await Self.runOnAudioQueue {
            platformDeactivateVoiceAudioSession()
        }
    }
}
