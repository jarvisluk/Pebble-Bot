import Accelerate
import AVFAudio
import Foundation
import Speech

protocol VoiceRecognitionEngine: AnyObject, Sendable {
    var engineBadgeLabel: String { get }
    func prewarm(language: VoiceLanguageOption) async
    func start(
        language: VoiceLanguageOption,
        hotwords: [String],
        onPartial: @escaping @Sendable (String) -> Void,
        onLevel: @escaping @Sendable (Double) -> Void
    ) async throws
    func stopAndFinalize() async throws -> String
    func cancel() async
    func takeCapturedAudioPCM16kHz() -> [Float]?
}

extension VoiceRecognitionEngine {
    func prewarm(language: VoiceLanguageOption) async {}
    func takeCapturedAudioPCM16kHz() -> [Float]? { nil }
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
        var sumSq: Float = 0
        vDSP_svesq(channelData, 1, &sumSq, vDSP_Length(frameCount))
        return rmsLevel(fromRMS: sqrt(sumSq / Float(frameCount)))
    }

    static func rmsLevel(from samples: [Float]) -> Double {
        guard !samples.isEmpty else { return 0 }
        var sumSq: Float = 0
        samples.withUnsafeBufferPointer { buf in
            guard let base = buf.baseAddress else { return }
            vDSP_svesq(base, 1, &sumSq, vDSP_Length(buf.count))
        }
        return rmsLevel(fromRMS: sqrt(sumSq / Float(samples.count)))
    }

    private static func rmsLevel(fromRMS rms: Float) -> Double {
        // Convert to gentle 0...1 visual level
        let db = 20.0 * log10(max(rms, 1e-5))
        let normalized = (db + 52.0) / 46.0
        return Double(min(max(normalized, 0.0), 1.0))
    }
}

/// Thread-safe FIFO pre-roll buffer that captures early PCM audio frames while the
/// speech recognizer is initializing, then atomically drains every buffered frame
/// in order once the recognizer sink attaches so the opening syllable is never clipped.
final class VoiceAudioPreRollBuffer<Frame>: @unchecked Sendable {
    private let lock = NSLock()
    private let maxBufferedFrames: Int
    private var pending: [Frame] = []
    private var sink: ((Frame) -> Void)?
    private var isClosed = false

    init(maxBufferedFrames: Int = 256) {
        self.maxBufferedFrames = max(1, maxBufferedFrames)
    }

    func append(_ frame: Frame) {
        lock.lock()
        if isClosed {
            lock.unlock()
            return
        }
        if let activeSink = sink {
            lock.unlock()
            activeSink(frame)
            return
        }
        if pending.count >= maxBufferedFrames {
            pending.removeFirst(pending.count - maxBufferedFrames + 1)
        }
        pending.append(frame)
        lock.unlock()
    }

    func attachSink(_ newSink: @escaping (Frame) -> Void) {
        lock.lock()
        if isClosed {
            lock.unlock()
            return
        }
        let drained = pending
        pending.removeAll(keepingCapacity: false)
        sink = newSink
        lock.unlock()
        for frame in drained {
            newSink(frame)
        }
    }

    func close() {
        lock.lock()
        isClosed = true
        sink = nil
        pending.removeAll(keepingCapacity: false)
        lock.unlock()
    }
}

/// One-shot async signal used to wait for event-driven recognition finalization
/// without hardcoded blind sleeps that truncate short or slower utterances.
final class VoiceFinalizeSignal: @unchecked Sendable {
    private let lock = NSLock()
    private var resolved = false
    private var waiters: [CheckedContinuation<Void, Never>] = []

    func signal() {
        lock.lock()
        if resolved {
            lock.unlock()
            return
        }
        resolved = true
        let pending = waiters
        waiters.removeAll()
        lock.unlock()
        for cont in pending {
            cont.resume()
        }
    }

    func wait(timeoutMs: Int) async {
        let alreadyResolved: Bool = lock.withLock { resolved }
        if alreadyResolved { return }

        let timeoutTask = Task {
            try? await Task.sleep(for: .milliseconds(max(1, timeoutMs)))
            self.signal()
        }
        defer { timeoutTask.cancel() }

        await withCheckedContinuation { (cont: CheckedContinuation<Void, Never>) in
            lock.lock()
            if resolved {
                lock.unlock()
                cont.resume()
            } else {
                waiters.append(cont)
                lock.unlock()
            }
        }
    }
}

final class SystemSpeechEngine: VoiceRecognitionEngine, @unchecked Sendable {
    private enum ModernAssetCacheState {
        case installed
        case downloading
        case unsupported
    }

    static let defaultTailFlushMs: Int = 220
    static let defaultFinalizeTimeoutMs: Int = 2500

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

    private let tailFlushMs: Int
    private let finalizeTimeoutMs: Int

    private var audioEngine: AVAudioEngine?
    private var preRollBuffer: VoiceAudioPreRollBuffer<AVAudioPCMBuffer>?
    private var legacyRequest: SFSpeechAudioBufferRecognitionRequest?
    private var legacyTask: SFSpeechRecognitionTask?
    private var legacyFinalSignal: VoiceFinalizeSignal?
    private let transcriptLock = NSLock()
    private var latestTranscript: String = ""
    private let capturedAudioLock = NSLock()
    private var capturedSamples16kHz: [Float] = []
    private static let maxCapturedSamples16kHz = 16_000 * 300 // 5 minutes
    private var isActive = false
    private var activeRunGeneration: UInt64 = 0

    #if canImport(Speech)
    private var modernInputContinuation: Any?
    private var modernAnalyzer: Any?
    private var modernResultTask: Task<Void, Never>?
    private var modernFinalSignal: VoiceFinalizeSignal?
    #endif

    init(
        tailFlushMs: Int = SystemSpeechEngine.defaultTailFlushMs,
        finalizeTimeoutMs: Int = SystemSpeechEngine.defaultFinalizeTimeoutMs
    ) {
        self.tailFlushMs = max(0, tailFlushMs)
        self.finalizeTimeoutMs = max(100, finalizeTimeoutMs)
    }

    private func updateTranscript(_ text: String) {
        transcriptLock.lock()
        latestTranscript = text
        transcriptLock.unlock()
    }

    private func readTranscript() -> String {
        transcriptLock.lock()
        let copy = latestTranscript
        transcriptLock.unlock()
        return copy
    }

    private func appendCapturedPCM16kHz(_ samples: UnsafeBufferPointer<Float>) {
        guard !samples.isEmpty else { return }
        capturedAudioLock.lock()
        let remaining = Self.maxCapturedSamples16kHz - capturedSamples16kHz.count
        if remaining > 0 {
            let count = min(remaining, samples.count)
            capturedSamples16kHz.append(contentsOf: samples.prefix(count))
        }
        capturedAudioLock.unlock()
    }

    private func clearCapturedPCM16kHz() {
        capturedAudioLock.lock()
        capturedSamples16kHz.removeAll(keepingCapacity: false)
        capturedAudioLock.unlock()
    }

    func takeCapturedAudioPCM16kHz() -> [Float]? {
        capturedAudioLock.lock()
        let copy = capturedSamples16kHz
        capturedSamples16kHz.removeAll(keepingCapacity: false)
        capturedAudioLock.unlock()
        return copy.isEmpty ? nil : copy
    }

    /// Transcribes a saved local WAV/audio file using Apple's on-device / system
    /// `SFSpeechURLRecognitionRequest` so failed remote ASR recordings can seamlessly
    /// fall back to or switch into Apple Speech without requiring the user to re-speak.
    static func transcribeAudioFile(
        url: URL,
        language: VoiceLanguageOption,
        hotwords: [String],
        timeoutMs: Int = 20_000
    ) async throws -> String {
        guard FileManager.default.fileExists(atPath: url.path) else {
            throw VoiceRecognitionError.audioEngineFailed("Saved audio file is missing.")
        }
        let locale = language.resolvedLocale
        guard let recognizer = legacyRecognizer(for: locale), recognizer.isAvailable else {
            throw VoiceRecognitionError.recognizerUnavailable
        }

        let request = SFSpeechURLRecognitionRequest(url: url)
        request.shouldReportPartialResults = false
        if recognizer.supportsOnDeviceRecognition {
            request.requiresOnDeviceRecognition = true
        }
        if !hotwords.isEmpty {
            request.contextualStrings = Array(hotwords.prefix(32))
        }

        final class FileRecognitionState: @unchecked Sendable {
            private let lock = NSLock()
            private var resolved = false
            var task: SFSpeechRecognitionTask?
            func finish(_ cont: CheckedContinuation<String, Error>, with result: Result<String, Error>) {
                lock.lock()
                if resolved {
                    lock.unlock()
                    return
                }
                resolved = true
                let activeTask = task
                task = nil
                lock.unlock()
                activeTask?.cancel()
                cont.resume(with: result)
            }
        }

        let state = FileRecognitionState()
        return try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (cont: CheckedContinuation<String, Error>) in
                let timeoutTask = Task {
                    try? await Task.sleep(for: .milliseconds(max(500, timeoutMs)))
                    state.finish(cont, with: .failure(VoiceRecognitionError.runtimeFailed("Speech recognition timed out.")))
                }
                state.task = recognizer.recognitionTask(with: request) { result, error in
                    if let result, result.isFinal {
                        timeoutTask.cancel()
                        let text = result.bestTranscription.formattedString.trimmingCharacters(in: .whitespacesAndNewlines)
                        if text.isEmpty {
                            state.finish(cont, with: .failure(VoiceRecognitionError.noSpeechDetected))
                        } else {
                            state.finish(cont, with: .success(text))
                        }
                    } else if let error {
                        timeoutTask.cancel()
                        state.finish(cont, with: .failure(VoiceRecognitionError.runtimeFailed(error.localizedDescription)))
                    }
                }
            }
        } onCancel: {
            state.task?.cancel()
        }
    }

    func prewarm(language: VoiceLanguageOption) async {
        await Self.runOnAudioQueue {
            platformPrewarmVoiceAudioSession()
        }
        let locale = language.resolvedLocale
        _ = Self.legacyRecognizer(for: locale)
        if #available(iOS 26.0, macOS 26.0, *) {
            guard SpeechTranscriber.isAvailable else { return }
            let cacheKey = locale.identifier
            let alreadyCached: Bool = Self.cacheLock.withLock {
                Self.cachedModernAssetState[cacheKey] != nil
            }
            if alreadyCached { return }
            let targetLocale = (await SpeechTranscriber.supportedLocale(equivalentTo: locale)) ?? locale
            let transcriber = SpeechTranscriber(locale: targetLocale, preset: .progressiveTranscription)
            let status = await AssetInventory.status(forModules: [transcriber])
            Self.cacheLock.withLock {
                Self.cachedModernLocale[cacheKey] = targetLocale
                switch status {
                case .installed:
                    Self.cachedModernAssetState[cacheKey] = .installed
                case .unsupported:
                    Self.cachedModernAssetState[cacheKey] = .unsupported
                default:
                    break
                }
            }
        }
    }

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

    /// Starts AVAudioEngine immediately into a thread-safe pre-roll buffer so audio capture
    /// begins at t=0 before SpeechAnalyzer / SFSpeechRecognizer finish preparing.
    private func startAudioCaptureWithPreRoll(
        onLevel: @escaping @Sendable (Double) -> Void
    ) async throws -> (AVAudioEngine, AVAudioFormat, VoiceAudioPreRollBuffer<AVAudioPCMBuffer>) {
        clearCapturedPCM16kHz()
        let preRoll = VoiceAudioPreRollBuffer<AVAudioPCMBuffer>(maxBufferedFrames: 256)
        let (engine, inputFormat) = try await Self.runOnAudioQueue { [weak self] () throws -> (AVAudioEngine, AVAudioFormat) in
            try platformActivateVoiceAudioSession()
            let engine = AVAudioEngine()
            let inputNode = engine.inputNode
            let inputFormat = inputNode.outputFormat(forBus: 0)
            guard inputFormat.sampleRate > 0, inputFormat.channelCount > 0 else {
                throw VoiceRecognitionError.audioEngineFailed("No microphone input available.")
            }
            let backupFormat = AVAudioFormat(
                commonFormat: .pcmFormatFloat32,
                sampleRate: 16_000,
                channels: 1,
                interleaved: false
            )
            let backupConverter: AVAudioConverter? = {
                guard let backupFormat, inputFormat != backupFormat else { return nil }
                return AVAudioConverter(from: inputFormat, to: backupFormat)
            }()
            inputNode.removeTap(onBus: 0)
            inputNode.installTap(onBus: 0, bufferSize: 1024, format: inputFormat) { [weak self] buffer, _ in
                onLevel(VoiceAudioMeter.rmsLevel(from: buffer))
                if let copied = SystemSpeechEngine.convertOrCopyPCMBuffer(
                    buffer,
                    converter: nil,
                    targetFormat: inputFormat
                ) {
                    preRoll.append(copied)
                }
                if let backupFormat,
                   let backupPCM = SystemSpeechEngine.convertOrCopyPCMBuffer(
                       buffer,
                       converter: backupConverter,
                       targetFormat: backupFormat
                   ),
                   let ptr = backupPCM.floatChannelData?[0],
                   backupPCM.frameLength > 0 {
                    self?.appendCapturedPCM16kHz(UnsafeBufferPointer(start: ptr, count: Int(backupPCM.frameLength)))
                }
            }
            engine.prepare()
            do {
                try engine.start()
            } catch {
                inputNode.removeTap(onBus: 0)
                preRoll.close()
                throw VoiceRecognitionError.audioEngineFailed(error.localizedDescription)
            }
            return (engine, inputFormat)
        }
        return (engine, inputFormat, preRoll)
    }

    func start(
        language: VoiceLanguageOption,
        hotwords: [String],
        onPartial: @escaping @Sendable (String) -> Void,
        onLevel: @escaping @Sendable (Double) -> Void
    ) async throws {
        await cancel()
        activeRunGeneration &+= 1
        updateTranscript("")

        // Begin capturing live mic audio immediately into the pre-roll buffer so opening syllables
        // are preserved while the speech recognizer initializes.
        let (engine, inputFormat, preRoll) = try await startAudioCaptureWithPreRoll(onLevel: onLevel)
        self.audioEngine = engine
        self.preRollBuffer = preRoll
        self.isActive = true

        let locale = language.resolvedLocale
        if #available(iOS 26.0, macOS 26.0, *) {
            do {
                try await attachModernAnalyzer(
                    locale: locale,
                    inputFormat: inputFormat,
                    preRoll: preRoll,
                    onPartial: onPartial
                )
                return
            } catch {
                // Fall back seamlessly to SFSpeechRecognizer using the SAME live pre-roll buffer!
            }
        }
        do {
            try attachLegacyRecognizer(
                locale: locale,
                hotwords: hotwords,
                preRoll: preRoll,
                onPartial: onPartial
            )
        } catch {
            await cancel()
            throw error
        }
    }

    @available(iOS 26.0, macOS 26.0, *)
    private func attachModernAnalyzer(
        locale: Locale,
        inputFormat: AVAudioFormat,
        preRoll: VoiceAudioPreRollBuffer<AVAudioPCMBuffer>,
        onPartial: @escaping @Sendable (String) -> Void
    ) async throws {
        guard SpeechTranscriber.isAvailable else {
            throw VoiceRecognitionError.recognizerUnavailable
        }
        let cacheKey = locale.identifier
        let (cachedLocale, cachedState): (Locale?, ModernAssetCacheState?) = Self.cacheLock.withLock {
            (Self.cachedModernLocale[cacheKey], Self.cachedModernAssetState[cacheKey])
        }

        if let cachedState, cachedState != .installed {
            throw VoiceRecognitionError.recognizerUnavailable
        }

        let targetLocale: Locale
        if let cachedLocale {
            targetLocale = cachedLocale
        } else {
            targetLocale = (await SpeechTranscriber.supportedLocale(equivalentTo: locale)) ?? locale
            Self.cacheLock.withLock {
                Self.cachedModernLocale[cacheKey] = targetLocale
            }
        }

        let transcriber = SpeechTranscriber(
            locale: targetLocale,
            preset: .progressiveTranscription
        )

        if cachedState != .installed {
            let status = await AssetInventory.status(forModules: [transcriber])
            if status == .unsupported {
                Self.cacheLock.withLock {
                    Self.cachedModernAssetState[cacheKey] = .unsupported
                }
                throw VoiceRecognitionError.recognizerUnavailable
            }
            if status != .installed {
                let shouldStartDownload: Bool = Self.cacheLock.withLock {
                    let start = Self.cachedModernAssetState[cacheKey] != .downloading
                    Self.cachedModernAssetState[cacheKey] = .downloading
                    return start
                }

                if shouldStartDownload {
                    Task.detached(priority: .background) {
                        if let installRequest = try? await AssetInventory.assetInstallationRequest(supporting: [transcriber]) {
                            try? await installRequest.downloadAndInstall()
                            let refreshed = await AssetInventory.status(forModules: [transcriber])
                            Self.cacheLock.withLock {
                                if refreshed == .installed {
                                    Self.cachedModernAssetState[cacheKey] = .installed
                                } else {
                                    Self.cachedModernAssetState.removeValue(forKey: cacheKey)
                                }
                            }
                        } else {
                            Self.cacheLock.withLock {
                                Self.cachedModernAssetState.removeValue(forKey: cacheKey)
                            }
                        }
                    }
                }
                throw VoiceRecognitionError.recognizerUnavailable
            }
            Self.cacheLock.withLock {
                Self.cachedModernAssetState[cacheKey] = .installed
            }
        }

        let targetFormat = await SpeechAnalyzer.bestAvailableAudioFormat(compatibleWith: [transcriber]) ?? inputFormat
        let converter: AVAudioConverter? = (inputFormat != targetFormat)
            ? AVAudioConverter(from: inputFormat, to: targetFormat)
            : nil

        let (inputStream, continuation) = AsyncStream<AnalyzerInput>.makeStream()
        let analyzer = SpeechAnalyzer(modules: [transcriber])
        try await analyzer.prepareToAnalyze(in: targetFormat)

        let finalSignal = VoiceFinalizeSignal()
        self.modernInputContinuation = continuation
        self.modernAnalyzer = analyzer
        self.modernFinalSignal = finalSignal

        self.modernResultTask = Task { [weak self] in
            defer { finalSignal.signal() }
            var finalizedPrefix = ""
            do {
                for try await result in transcriber.results {
                    let chunk = String(result.text.characters)
                    if result.isFinal {
                        finalizedPrefix += chunk
                        let text = finalizedPrefix.trimmingCharacters(in: .whitespacesAndNewlines)
                        self?.updateTranscript(text)
                        onPartial(text)
                    } else {
                        let text = (finalizedPrefix + chunk).trimmingCharacters(in: .whitespacesAndNewlines)
                        self?.updateTranscript(text)
                        onPartial(text)
                    }
                }
            } catch {
                // Stream cancelled or completed
            }
        }

        // Drain all pre-rolled opening frames and stream subsequent live frames to SpeechAnalyzer.
        preRoll.attachSink { buffer in
            if let converted = SystemSpeechEngine.convertOrCopyPCMBuffer(
                buffer,
                converter: converter,
                targetFormat: targetFormat
            ) {
                continuation.yield(AnalyzerInput(buffer: converted))
            }
        }

        try await analyzer.start(inputSequence: inputStream)
    }

    private func attachLegacyRecognizer(
        locale: Locale,
        hotwords: [String],
        preRoll: VoiceAudioPreRollBuffer<AVAudioPCMBuffer>,
        onPartial: @escaping @Sendable (String) -> Void
    ) throws {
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

        let finalSignal = VoiceFinalizeSignal()
        self.legacyRequest = request
        self.legacyFinalSignal = finalSignal

        self.legacyTask = recognizer.recognitionTask(with: request) { [weak self] result, error in
            if let result {
                let text = result.bestTranscription.formattedString.trimmingCharacters(in: .whitespacesAndNewlines)
                if !text.isEmpty {
                    self?.updateTranscript(text)
                    onPartial(text)
                }
                if result.isFinal {
                    finalSignal.signal()
                }
            } else if error != nil {
                // Preserve any transcript already received; unblock finalize waiter immediately.
                finalSignal.signal()
            }
        }

        // Atomically drain all pre-rolled opening frames into SFSpeechAudioBufferRecognitionRequest
        // and switch to direct live passthrough.
        preRoll.attachSink { buffer in
            request.append(buffer)
        }
    }

    func stopAndFinalize() async throws -> String {
        guard isActive else { return readTranscript().trimmingCharacters(in: .whitespacesAndNewlines) }
        let runGen = activeRunGeneration

        // Keep microphone tap active briefly after finger release so the trailing syllable
        // and hardware audio buffers flush into the recognizer before endAudio().
        if tailFlushMs > 0 {
            try? await Task.sleep(for: .milliseconds(tailFlushMs))
        }
        guard isActive, activeRunGeneration == runGen else {
            return readTranscript().trimmingCharacters(in: .whitespacesAndNewlines)
        }

        isActive = false
        let engineToStop = audioEngine
        audioEngine = nil
        let preRollToClose = preRollBuffer
        preRollBuffer = nil
        await Self.runOnAudioQueue {
            if let engineToStop {
                engineToStop.inputNode.removeTap(onBus: 0)
                engineToStop.stop()
            }
            preRollToClose?.close()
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
            // Wait event-driven for SpeechTranscriber's results stream to drain completely,
            // bounded by finalizeTimeoutMs instead of blindly killing after 120ms.
            if let signal = modernFinalSignal {
                await signal.wait(timeoutMs: finalizeTimeoutMs)
            }
            modernFinalSignal = nil
            modernResultTask?.cancel()
            modernResultTask = nil
        }

        if legacyRequest != nil || legacyTask != nil {
            legacyRequest?.endAudio()
            if let signal = legacyFinalSignal {
                // Event-driven wait for result.isFinal == true (fast when recognizer finishes
                // in <100ms, never truncates short utterances at 150ms!).
                await signal.wait(timeoutMs: finalizeTimeoutMs)
            }
            legacyTask?.finish()
            legacyFinalSignal = nil
            legacyTask = nil
            legacyRequest = nil
        }

        await Self.runOnAudioQueue {
            platformDeactivateVoiceAudioSession()
        }

        return readTranscript().trimmingCharacters(in: .whitespacesAndNewlines)
    }

    func cancel() async {
        activeRunGeneration &+= 1
        isActive = false
        let engineToStop = audioEngine
        audioEngine = nil
        let preRollToClose = preRollBuffer
        preRollBuffer = nil
        await Self.runOnAudioQueue {
            if let engineToStop {
                engineToStop.inputNode.removeTap(onBus: 0)
                engineToStop.stop()
            }
            preRollToClose?.close()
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
            modernFinalSignal?.signal()
            modernFinalSignal = nil
            modernResultTask?.cancel()
            modernResultTask = nil
        }

        legacyRequest?.endAudio()
        legacyTask?.cancel()
        legacyFinalSignal?.signal()
        legacyFinalSignal = nil
        legacyTask = nil
        legacyRequest = nil
        updateTranscript("")
        clearCapturedPCM16kHz()

        await Self.runOnAudioQueue {
            platformDeactivateVoiceAudioSession()
        }
    }
}
