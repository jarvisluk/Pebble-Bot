import Foundation
import Observation

private final class UITestMockVoiceEngine: VoiceRecognitionEngine {
    let engineBadgeLabel: String = "Mock"
    private let mockTranscript = "Mock voice transcript"

    func start(
        language: VoiceLanguageOption,
        hotwords: [String],
        onPartial: @escaping @Sendable (String) -> Void,
        onLevel: @escaping @Sendable (Double) -> Void
    ) async throws {
        onLevel(0.45)
        onPartial(mockTranscript)
    }

    func stopAndFinalize() async throws -> String {
        mockTranscript
    }

    func cancel() async {}
}

enum VoiceInputState: Equatable, Sendable {
    case idle
    case listening
    case transcribing
    case polishing
    case error(message: String)
}

@MainActor
@Observable
final class VoiceInputController {
    var state: VoiceInputState = .idle
    var audioLevel: Double = 0
    var partialText: String = ""
    var activeEngineBadge: String = "Speech"
    var fallbackNoticeVisible: Bool = false
    var polishFallbackNoticeVisible: Bool = false
    var isCancelPending: Bool = false
    var lastPermissionErrorIsMic: Bool = false
    var lastPermissionErrorIsSpeech: Bool = false

    var polishHandler: ((String, String, [String]) async throws -> String)?

    private let settings: VoiceSettings
    private let systemEngineFactory: () -> any VoiceRecognitionEngine
    private let localEngineFactory: @MainActor (String) -> (any VoiceRecognitionEngine)?
    private let permissionStatusProvider: () -> Result<Void, VoiceRecognitionError>?
    private let permissionRequester: () async -> Result<Void, VoiceRecognitionError>

    private var activeEngine: (any VoiceRecognitionEngine)?
    private var usedFallbackThisSession = false
    private var currentHotwords: [String] = []
    private var activeSessionId: UInt64 = 0
    private var polishTask: Task<String, Error>?

    static var isUITestMockEnabled: Bool {
        ProcessInfo.processInfo.arguments.contains("--uitest-voice-mock")
    }

    init(
        settings: VoiceSettings? = nil,
        systemEngineFactory: (() -> any VoiceRecognitionEngine)? = nil,
        localEngineFactory: (@MainActor (String) -> (any VoiceRecognitionEngine)?)? = nil,
        permissionStatusProvider: (() -> Result<Void, VoiceRecognitionError>?)? = nil,
        permissionRequester: (() async -> Result<Void, VoiceRecognitionError>)? = nil,
        polishHandler: ((String, String, [String]) async throws -> String)? = nil
    ) {
        let useUITestMock = Self.isUITestMockEnabled
        self.settings = settings ?? VoiceSettings.shared
        self.systemEngineFactory = systemEngineFactory ?? {
            if useUITestMock { return UITestMockVoiceEngine() }
            return SystemSpeechEngine()
        }
        self.localEngineFactory = localEngineFactory ?? { modelId in
            if useUITestMock { return UITestMockVoiceEngine() }
            guard let url = VoiceModelManager.shared.installedURL(for: modelId) else { return nil }
            return LocalQwenASREngine(modelId: modelId, modelURL: url)
        }
        self.permissionStatusProvider = permissionStatusProvider ?? {
            if useUITestMock { return .success(()) }
            if permissionRequester != nil { return nil }
            return SystemSpeechEngine.cachedPermissionsStatus()
        }
        self.permissionRequester = permissionRequester ?? {
            if useUITestMock { return .success(()) }
            return await SystemSpeechEngine.requestPermissions()
        }
        self.polishHandler = polishHandler
    }

    var isRecording: Bool {
        if case .listening = state { return true }
        return false
    }

    var isBusy: Bool {
        switch state {
        case .listening, .transcribing, .polishing:
            return true
        case .idle, .error:
            return false
        }
    }

    func start(hotwords: [String] = []) async {
        guard !isBusy else { return }
        activeSessionId &+= 1
        let sessionId = activeSessionId
        polishTask?.cancel()
        polishTask = nil
        fallbackNoticeVisible = false
        polishFallbackNoticeVisible = false
        usedFallbackThisSession = false
        isCancelPending = false
        partialText = ""
        audioLevel = 0
        lastPermissionErrorIsMic = false
        lastPermissionErrorIsSpeech = false
        currentHotwords = hotwords

        // Fast-path already-granted / already-denied permissions synchronously to avoid IPC lag.
        let cachedPerm = permissionStatusProvider()
        let permResult: Result<Void, VoiceRecognitionError>
        if let cachedPerm {
            permResult = cachedPerm
        } else {
            permResult = await permissionRequester()
        }

        switch permResult {
        case .success:
            break
        case .failure(let permErr):
            guard activeSessionId == sessionId else { return }
            if case .microphonePermissionDenied = permErr {
                lastPermissionErrorIsMic = true
            } else if case .speechPermissionDenied = permErr {
                lastPermissionErrorIsSpeech = true
            }
            state = .error(message: permErr.localizedDescription)
            return
        }

        guard activeSessionId == sessionId else { return }

        // Transition immediately to .listening so VoiceRecordingBarView mounts on the very next frame
        // before AVAudioSession.setActive(true) / AVAudioEngine.start() completes.
        state = .listening

        let language = settings.language
        let onPartial: @Sendable (String) -> Void = { [weak self] text in
            Task { @MainActor [weak self] in
                guard let self, self.activeSessionId == sessionId, self.isBusy else { return }
                self.partialText = text
            }
        }
        let onLevel: @Sendable (Double) -> Void = { [weak self] level in
            Task { @MainActor [weak self] in
                guard let self, self.activeSessionId == sessionId, self.isRecording else { return }
                self.audioLevel = level
            }
        }

        if settings.engineMode == .local,
           let modelId = settings.selectedLocalModelId,
           let localEngine = localEngineFactory(modelId) {
            activeEngine = localEngine
            activeEngineBadge = localEngine.engineBadgeLabel
            state = .listening
            do {
                try await localEngine.start(
                    language: language,
                    hotwords: hotwords,
                    onPartial: onPartial,
                    onLevel: onLevel
                )
                if activeSessionId != sessionId {
                    await localEngine.cancel()
                }
                return
            } catch {
                await localEngine.cancel()
                guard activeSessionId == sessionId else { return }
                if settings.autoFallbackToSystem {
                    await startSystemEngine(
                        language: language,
                        hotwords: hotwords,
                        isFallback: true,
                        onPartial: onPartial,
                        onLevel: onLevel
                    )
                    return
                } else {
                    activeEngine = nil
                    state = .error(message: error.localizedDescription)
                    return
                }
            }
        }

        let wantsLocalFallback = (settings.engineMode == .local)
        if wantsLocalFallback && !settings.autoFallbackToSystem {
            state = .error(message: VoiceModelError.modelNotInstalled(settings.selectedLocalModelId ?? "").localizedDescription)
            return
        }

        await startSystemEngine(
            language: language,
            hotwords: hotwords,
            isFallback: wantsLocalFallback,
            onPartial: onPartial,
            onLevel: onLevel
        )
    }

    private func startSystemEngine(
        language: VoiceLanguageOption,
        hotwords: [String],
        isFallback: Bool,
        onPartial: @escaping @Sendable (String) -> Void,
        onLevel: @escaping @Sendable (Double) -> Void
    ) async {
        let sessionId = activeSessionId
        let sys = systemEngineFactory()
        activeEngine = sys
        activeEngineBadge = sys.engineBadgeLabel
        usedFallbackThisSession = isFallback
        fallbackNoticeVisible = isFallback
        state = .listening
        do {
            try await sys.start(
                language: language,
                hotwords: hotwords,
                onPartial: onPartial,
                onLevel: onLevel
            )
            if activeSessionId != sessionId {
                await sys.cancel()
            }
        } catch {
            guard activeSessionId == sessionId else {
                await sys.cancel()
                return
            }
            activeEngine = nil
            state = .error(message: error.localizedDescription)
        }
    }

    func stopAndCommit() async -> String? {
        guard case .listening = state, let engine = activeEngine else { return nil }
        let sessionId = activeSessionId
        state = .transcribing
        audioLevel = 0
        do {
            let final = try await engine.stopAndFinalize().trimmingCharacters(in: .whitespacesAndNewlines)
            guard activeSessionId == sessionId else { return nil }
            activeEngine = nil
            let resolved = final.isEmpty ? partialText.trimmingCharacters(in: .whitespacesAndNewlines) : final
            partialText = ""
            isCancelPending = false
            guard !resolved.isEmpty else {
                state = .idle
                return nil
            }
            return await applyPolishIfEnabled(to: resolved, sessionId: sessionId)
        } catch {
            await engine.cancel()
            guard activeSessionId == sessionId else { return nil }
            activeEngine = nil
            let fallbackText = partialText.trimmingCharacters(in: .whitespacesAndNewlines)
            partialText = ""
            isCancelPending = false
            if !fallbackText.isEmpty {
                return await applyPolishIfEnabled(to: fallbackText, sessionId: sessionId)
            }
            state = .idle
            if settings.autoFallbackToSystem && !usedFallbackThisSession {
                fallbackNoticeVisible = true
            }
            state = .error(message: error.localizedDescription)
            return nil
        }
    }

    private func applyPolishIfEnabled(to rawText: String, sessionId: UInt64) async -> String? {
        guard activeSessionId == sessionId else { return nil }
        guard settings.polishEnabled, let polishHandler else {
            state = .idle
            return rawText
        }
        state = .polishing
        let language = settings.language.rawValue
        let hotwords = currentHotwords
        let task = Task<String, Error> {
            try await polishHandler(rawText, language, hotwords)
        }
        polishTask = task
        do {
            let polished = try await task.value
                .trimmingCharacters(in: .whitespacesAndNewlines)
            guard activeSessionId == sessionId else { return nil }
            polishTask = nil
            state = .idle
            return polished.isEmpty ? rawText : polished
        } catch {
            guard activeSessionId == sessionId else { return nil }
            polishTask = nil
            polishFallbackNoticeVisible = true
            state = .idle
            return rawText
        }
    }

    func cancel() async {
        activeSessionId &+= 1
        polishTask?.cancel()
        polishTask = nil
        let engine = activeEngine
        activeEngine = nil
        state = .idle
        audioLevel = 0
        partialText = ""
        isCancelPending = false
        polishFallbackNoticeVisible = false
        if let engine {
            await engine.cancel()
        }
    }

    func dismissError() {
        activeSessionId &+= 1
        polishTask?.cancel()
        polishTask = nil
        if case .error = state {
            state = .idle
        }
        lastPermissionErrorIsMic = false
        lastPermissionErrorIsSpeech = false
        polishFallbackNoticeVisible = false
    }
}
