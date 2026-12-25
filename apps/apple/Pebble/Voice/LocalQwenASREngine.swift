import AVFAudio
import CoreML
import Foundation
#if canImport(CoreAI)
import CoreAI
#endif

final class LocalQwenASREngine: VoiceRecognitionEngine, @unchecked Sendable {
    let modelId: String
    let modelURL: URL
    private let fileManager: FileManager

    private var audioEngine: AVAudioEngine?
    private var capturedSamples: [Float] = []
    private let sampleLock = NSLock()
    private var activeHotwords: [String] = []
    private var activeLanguage: VoiceLanguageOption = .auto
    private var isActive = false
    private var loadedMLModel: MLModel?

    var engineBadgeLabel: String {
        if modelId == VoiceModelCatalog.qwen17bANEId {
            return "Qwen3 1.7B ANE"
        }
        return "Qwen3 0.6B CoreML"
    }

    init(
        modelId: String,
        modelURL: URL,
        fileManager: FileManager = .default
    ) {
        self.modelId = modelId
        self.modelURL = modelURL
        self.fileManager = fileManager
    }

    func start(
        language: VoiceLanguageOption,
        hotwords: [String],
        onPartial: @escaping @Sendable (String) -> Void,
        onLevel: @escaping @Sendable (Double) -> Void
    ) async throws {
        await cancel()

        guard fileManager.fileExists(atPath: modelURL.path) else {
            throw VoiceRecognitionError.modelUnavailable("Model directory missing at \(modelURL.lastPathComponent).")
        }

        // Probe for compiled CoreML package/modelc inside the downloaded model directory.
        let compiledURL = findCompiledModelURL(in: modelURL)
        guard let compiledURL else {
            throw VoiceRecognitionError.modelUnavailable(
                "Local Qwen3-ASR compiled model artifacts are not yet available in \(modelURL.lastPathComponent)."
            )
        }

        let config = MLModelConfiguration()
        config.computeUnits = .cpuAndNeuralEngine
        do {
            loadedMLModel = try await MLModel.load(contentsOf: compiledURL, configuration: config)
        } catch {
            throw VoiceRecognitionError.runtimeFailed("Failed to load CoreML model: \(error.localizedDescription)")
        }

        self.activeLanguage = language
        self.activeHotwords = hotwords
        sampleLock.withLock {
            capturedSamples.removeAll(keepingCapacity: true)
        }

        try platformActivateVoiceAudioSession()

        let engine = AVAudioEngine()
        let inputNode = engine.inputNode
        let inputFormat = inputNode.outputFormat(forBus: 0)
        guard inputFormat.sampleRate > 0, inputFormat.channelCount > 0 else {
            throw VoiceRecognitionError.audioEngineFailed("No microphone input available.")
        }

        guard let targetFormat = AVAudioFormat(
            commonFormat: .pcmFormatFloat32,
            sampleRate: 16_000,
            channels: 1,
            interleaved: false
        ),
        let converter = AVAudioConverter(from: inputFormat, to: targetFormat) else {
            throw VoiceRecognitionError.audioEngineFailed("Unable to initialize 16 kHz mono audio converter.")
        }

        self.audioEngine = engine
        self.isActive = true

        inputNode.removeTap(onBus: 0)
        inputNode.installTap(onBus: 0, bufferSize: 1024, format: inputFormat) { [weak self] buffer, _ in
            guard let self else { return }
            let level = VoiceAudioMeter.rmsLevel(from: buffer)
            onLevel(level)

            let ratio = targetFormat.sampleRate / inputFormat.sampleRate
            let outCapacity = AVAudioFrameCount(max(1, Int(ceil(Double(buffer.frameLength) * ratio))))
            guard let converted = AVAudioPCMBuffer(pcmFormat: targetFormat, frameCapacity: outCapacity) else { return }
            var err: NSError?
            var consumed = false
            converter.convert(to: converted, error: &err) { _, outStatus in
                if consumed {
                    outStatus.pointee = .noDataNow
                    return nil
                }
                consumed = true
                outStatus.pointee = .haveData
                return buffer
            }
            if err == nil, let ptr = converted.floatChannelData?[0], converted.frameLength > 0 {
                let slice = UnsafeBufferPointer(start: ptr, count: Int(converted.frameLength))
                self.sampleLock.lock()
                self.capturedSamples.append(contentsOf: slice)
                self.sampleLock.unlock()
            }
        }

        engine.prepare()
        do {
            try engine.start()
        } catch {
            inputNode.removeTap(onBus: 0)
            throw VoiceRecognitionError.audioEngineFailed(error.localizedDescription)
        }
        onPartial("")
    }

    func stopAndFinalize() async throws -> String {
        guard isActive else { return "" }
        isActive = false
        stopAudioTap()

        let samples = sampleLock.withLock {
            let copy = capturedSamples
            capturedSamples.removeAll()
            return copy
        }

        platformDeactivateVoiceAudioSession()

        guard samples.count > 1600 else {
            throw VoiceRecognitionError.noSpeechDetected
        }
        guard loadedMLModel != nil else {
            throw VoiceRecognitionError.modelUnavailable("Local ML model was not loaded.")
        }

        // Real Qwen3-ASR decoder wiring requires matching the exact mel-spectrogram + tokenizer I/O tensors
        // emitted by the upstream CoreAI/CoreML bundle. Surface a structured error so VoiceInputController
        // gracefully falls back to SystemSpeechEngine when autoFallbackToSystem is enabled.
        _ = activeLanguage
        _ = activeHotwords
        throw VoiceRecognitionError.runtimeFailed(
            "Local Qwen3-ASR inference runtime for \(modelId) requires tensor decoding."
        )
    }

    func cancel() async {
        isActive = false
        stopAudioTap()
        sampleLock.withLock {
            capturedSamples.removeAll()
        }
        loadedMLModel = nil
        platformDeactivateVoiceAudioSession()
    }

    private func stopAudioTap() {
        if let engine = audioEngine {
            engine.inputNode.removeTap(onBus: 0)
            engine.stop()
        }
        audioEngine = nil
    }

    private func findCompiledModelURL(in directory: URL) -> URL? {
        guard let enumerator = fileManager.enumerator(
            at: directory,
            includingPropertiesForKeys: [.isDirectoryKey],
            options: [.skipsHiddenFiles]
        ) else { return nil }
        for case let url as URL in enumerator {
            let ext = url.pathExtension.lowercased()
            if ext == "mlmodelc" || ext == "mlpackage" {
                return url
            }
        }
        return nil
    }
}
