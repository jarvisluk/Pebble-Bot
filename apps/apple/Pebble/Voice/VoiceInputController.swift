import AVFAudio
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

/// Deterministic press-hold-drag-release state machine for `ComposerVoiceButton`.
/// Unifies short-tap toggle (<200ms) and press-and-hold dictation (>=200ms) with
/// slide-up cancel tracking so pressing and holding starts recording immediately at
/// the threshold without waiting for touch release or competing with `Button`/`LongPressGesture`.
struct VoiceHoldGestureStateMachine: Equatable, Sendable {
    enum Phase: Equatable, Sendable {
        case idle
        case pressing(pressId: UInt64, allowHold: Bool)
        case holding(pressId: UInt64, isCancelPending: Bool)
    }

    enum Action: Equatable, Sendable {
        case none
        case startHoldTimer(pressId: UInt64)
        case holdStarted(isCancelPending: Bool)
        case cancelPendingChanged(Bool)
        case tap
        case holdEnded(shouldCancel: Bool)
        case cancelled
    }

    static let defaultHoldDurationMs: Int = 200
    static let defaultCancelThresholdY: Double = -60.0
    static let defaultTapSlopDistance: Double = 24.0

    let cancelThresholdY: Double
    let tapSlopDistance: Double

    private(set) var phase: Phase = .idle
    private var nextPressId: UInt64 = 0
    private var latestTranslationX: Double = 0
    private var latestTranslationY: Double = 0
    private var maxDistanceFromStart: Double = 0

    init(
        cancelThresholdY: Double = defaultCancelThresholdY,
        tapSlopDistance: Double = defaultTapSlopDistance
    ) {
        self.cancelThresholdY = cancelThresholdY
        self.tapSlopDistance = tapSlopDistance
    }

    var isPressingOrHolding: Bool {
        if case .idle = phase { return false }
        return true
    }

    var isHolding: Bool {
        if case .holding = phase { return true }
        return false
    }

    mutating func handleDragChanged(
        translationX: Double,
        translationY: Double,
        canStartHold: Bool
    ) -> Action {
        latestTranslationX = translationX
        latestTranslationY = translationY
        let dist = hypot(translationX, translationY)
        if dist > maxDistanceFromStart {
            maxDistanceFromStart = dist
        }

        switch phase {
        case .idle:
            nextPressId &+= 1
            let pid = nextPressId
            maxDistanceFromStart = dist
            phase = .pressing(pressId: pid, allowHold: canStartHold)
            return canStartHold ? .startHoldTimer(pressId: pid) : .none

        case .pressing:
            return .none

        case .holding(let pid, let wasCancelPending):
            let nextCancel = translationY < cancelThresholdY
            if nextCancel != wasCancelPending {
                phase = .holding(pressId: pid, isCancelPending: nextCancel)
                return .cancelPendingChanged(nextCancel)
            }
            return .none
        }
    }

    mutating func handleHoldTimerFired(pressId: UInt64, canStartHold: Bool) -> Action {
        guard case .pressing(let activeId, let allowHold) = phase,
              activeId == pressId,
              allowHold else {
            return .none
        }
        guard canStartHold else {
            phase = .pressing(pressId: activeId, allowHold: false)
            return .none
        }
        let isCancel = latestTranslationY < cancelThresholdY
        phase = .holding(pressId: activeId, isCancelPending: isCancel)
        return .holdStarted(isCancelPending: isCancel)
    }

    mutating func handleDragEnded(translationX: Double, translationY: Double) -> Action {
        latestTranslationX = translationX
        latestTranslationY = translationY
        let dist = hypot(translationX, translationY)
        if dist > maxDistanceFromStart {
            maxDistanceFromStart = dist
        }

        let currentPhase = phase
        let movedDist = maxDistanceFromStart
        resetInternal()

        switch currentPhase {
        case .idle:
            return .none

        case .pressing:
            if movedDist <= tapSlopDistance {
                return .tap
            }
            return .cancelled

        case .holding:
            let shouldCancel = translationY < cancelThresholdY
            return .holdEnded(shouldCancel: shouldCancel)
        }
    }

    mutating func handleGestureInterrupted() -> Action {
        let currentPhase = phase
        resetInternal()
        switch currentPhase {
        case .idle:
            return .none
        case .pressing:
            return .cancelled
        case .holding:
            return .holdEnded(shouldCancel: true)
        }
    }

    private mutating func resetInternal() {
        phase = .idle
        latestTranslationX = 0
        latestTranslationY = 0
        maxDistanceFromStart = 0
    }
}

@MainActor
@Observable
final class VoiceInputController {
    var state: VoiceInputState = .idle
    var audioLevel: Double = 0
    var partialText: String = ""
    var activeEngineBadge: String = "Speech"
    var fallbackNoticeVisible: Bool = false
    var fallbackNoticeKey: String = "voiceFallbackNotice"
    var polishFallbackNoticeVisible: Bool = false
    var isCancelPending: Bool = false
    var lastPermissionErrorIsMic: Bool = false
    var lastPermissionErrorIsSpeech: Bool = false

    @ObservationIgnored var polishHandler: ((String, String, [String]) async throws -> String)?
    @ObservationIgnored var customApiTranscribeHandler: CustomAPISpeechEngine.TranscribeHandler?
    @ObservationIgnored var isCustomApiConfigured: (() -> Bool)?

    @ObservationIgnored private let settings: VoiceSettings
    @ObservationIgnored private let systemEngineFactory: () -> any VoiceRecognitionEngine
    @ObservationIgnored private let localEngineFactory: @MainActor (String) -> (any VoiceRecognitionEngine)?
    @ObservationIgnored private let customApiEngineFactory: (@MainActor () -> (any VoiceRecognitionEngine)?)?
    @ObservationIgnored private let permissionStatusProvider: () -> Result<Void, VoiceRecognitionError>?
    @ObservationIgnored private let permissionRequester: () async -> Result<Void, VoiceRecognitionError>
    @ObservationIgnored private let micPermissionRequester: () async -> Result<Void, VoiceRecognitionError>

    @ObservationIgnored private var activeEngine: (any VoiceRecognitionEngine)?
    @ObservationIgnored private var usedFallbackThisSession = false
    @ObservationIgnored private var currentHotwords: [String] = []
    @ObservationIgnored private var activeSessionId: UInt64 = 0
    @ObservationIgnored private var startTask: Task<Void, Never>?
    @ObservationIgnored private var startTaskSessionId: UInt64 = 0
    @ObservationIgnored private var stopRequestedSessionId: UInt64 = 0
    @ObservationIgnored private var committingSessionId: UInt64 = 0
    @ObservationIgnored private var polishTask: Task<String, Error>?

    static var isUITestMockEnabled: Bool {
        ProcessInfo.processInfo.arguments.contains("--uitest-voice-mock")
    }

    static var isUITestStubEnabled: Bool {
        ProcessInfo.processInfo.environment["PEBBLE_UITEST_VOICE_STUB"] == "1"
    }

    init(
        settings: VoiceSettings? = nil,
        systemEngineFactory: (() -> any VoiceRecognitionEngine)? = nil,
        localEngineFactory: (@MainActor (String) -> (any VoiceRecognitionEngine)?)? = nil,
        customApiEngineFactory: (@MainActor () -> (any VoiceRecognitionEngine)?)? = nil,
        permissionStatusProvider: (() -> Result<Void, VoiceRecognitionError>?)? = nil,
        permissionRequester: (() async -> Result<Void, VoiceRecognitionError>)? = nil,
        micPermissionRequester: (() async -> Result<Void, VoiceRecognitionError>)? = nil,
        polishHandler: ((String, String, [String]) async throws -> String)? = nil
    ) {
        let useUITestMock = Self.isUITestMockEnabled
        let useUITestStub = Self.isUITestStubEnabled
        self.settings = settings ?? VoiceSettings.shared
        self.systemEngineFactory = systemEngineFactory ?? {
            if useUITestStub { return UITestStubVoiceEngine() }
            if useUITestMock { return UITestMockVoiceEngine() }
            return SystemSpeechEngine()
        }
        self.localEngineFactory = localEngineFactory ?? { modelId in
            if useUITestStub { return UITestStubVoiceEngine() }
            if useUITestMock { return UITestMockVoiceEngine() }
            guard let url = VoiceModelManager.shared.installedURL(for: modelId) else { return nil }
            return LocalQwenASREngine(modelId: modelId, modelURL: url)
        }
        self.customApiEngineFactory = customApiEngineFactory
        self.permissionStatusProvider = permissionStatusProvider ?? {
            if useUITestStub || useUITestMock { return .success(()) }
            if permissionRequester != nil { return nil }
            return SystemSpeechEngine.cachedPermissionsStatus()
        }
        self.permissionRequester = permissionRequester ?? {
            if useUITestStub || useUITestMock { return .success(()) }
            return await SystemSpeechEngine.requestPermissions()
        }
        self.micPermissionRequester = micPermissionRequester ?? {
            if useUITestStub || useUITestMock { return .success(()) }
            let granted: Bool = await withCheckedContinuation { cont in
                AVAudioApplication.requestRecordPermission { ok in
                    cont.resume(returning: ok)
                }
            }
            return granted ? .success(()) : .failure(.microphonePermissionDenied)
        }
        self.polishHandler = polishHandler
    }

    var isRecording: Bool {
        if case .listening = state { return true }
        return false
    }

    var isStarting: Bool {
        startTask != nil
    }

    var isBusy: Bool {
        if startTask != nil { return true }
        switch state {
        case .listening, .transcribing, .polishing:
            return true
        case .idle, .error:
            return false
        }
    }

    /// Synchronously claims a new voice session and schedules engine startup so immediate
    /// release (`stopAndCommit()` / `cancel()`) during cold start is serialized cleanly.
    @discardableResult
    func beginStart(hotwords: [String] = []) -> Task<Void, Never>? {
        guard !isBusy else { return nil }
        activeSessionId &+= 1
        let sessionId = activeSessionId
        stopRequestedSessionId = 0
        committingSessionId = 0
        polishTask?.cancel()
        polishTask = nil
        fallbackNoticeVisible = false
        fallbackNoticeKey = "voiceFallbackNotice"
        polishFallbackNoticeVisible = false
        usedFallbackThisSession = false
        isCancelPending = false
        partialText = ""
        audioLevel = 0
        lastPermissionErrorIsMic = false
        lastPermissionErrorIsSpeech = false
        currentHotwords = hotwords

        let task = Task { @MainActor [weak self] in
            guard let self else { return }
            await self.runStart(sessionId: sessionId, hotwords: hotwords)
            if self.startTaskSessionId == sessionId {
                self.startTask = nil
                self.startTaskSessionId = 0
            }
        }
        startTask = task
        startTaskSessionId = sessionId
        return task
    }

    func start(hotwords: [String] = []) async {
        guard let task = beginStart(hotwords: hotwords) else { return }
        await task.value
    }

    private func runStart(sessionId: UInt64, hotwords: [String]) async {
        let permResult: Result<Void, VoiceRecognitionError>
        if settings.engineMode == .customApi {
            permResult = await micPermissionRequester()
        } else if let cachedPerm = permissionStatusProvider() {
            // Fast-path already-granted / already-denied permissions synchronously to avoid IPC lag.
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
        if stopRequestedSessionId == sessionId {
            state = .idle
            return
        }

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

        if settings.engineMode == .customApi {
            let configured = isCustomApiConfigured?() ?? (customApiEngineFactory != nil || customApiTranscribeHandler != nil)
            let customEngine: (any VoiceRecognitionEngine)? = {
                if let customApiEngineFactory {
                    return customApiEngineFactory()
                }
                guard configured, let handler = customApiTranscribeHandler else { return nil }
                return CustomAPISpeechEngine(transcribeHandler: handler)
            }()
            if configured, let customEngine {
                activeEngine = customEngine
                activeEngineBadge = customEngine.engineBadgeLabel
                if stopRequestedSessionId != sessionId {
                    state = .listening
                }
                do {
                    try await customEngine.start(
                        language: language,
                        hotwords: hotwords,
                        onPartial: onPartial,
                        onLevel: onLevel
                    )
                    if activeSessionId != sessionId {
                        await customEngine.cancel()
                    }
                    return
                } catch {
                    await customEngine.cancel()
                    guard activeSessionId == sessionId else { return }
                    if stopRequestedSessionId == sessionId {
                        activeEngine = nil
                        state = .idle
                        return
                    }
                    if settings.autoFallbackToSystem {
                        fallbackNoticeKey = "voiceAsrFallbackNotice"
                        if case .failure(let sysPermErr) = await permissionRequester() {
                            guard activeSessionId == sessionId else { return }
                            if case .speechPermissionDenied = sysPermErr {
                                lastPermissionErrorIsSpeech = true
                            }
                            activeEngine = nil
                            state = .error(message: sysPermErr.localizedDescription)
                            return
                        }
                        guard activeSessionId == sessionId else { return }
                        if stopRequestedSessionId == sessionId {
                            activeEngine = nil
                            state = .idle
                            return
                        }
                        await startSystemEngine(
                            sessionId: sessionId,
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
            if settings.autoFallbackToSystem {
                fallbackNoticeKey = "voiceAsrFallbackNotice"
                if case .failure(let sysPermErr) = await permissionRequester() {
                    guard activeSessionId == sessionId else { return }
                    if case .speechPermissionDenied = sysPermErr {
                        lastPermissionErrorIsSpeech = true
                    }
                    state = .error(message: sysPermErr.localizedDescription)
                    return
                }
                guard activeSessionId == sessionId else { return }
                if stopRequestedSessionId == sessionId {
                    state = .idle
                    return
                }
                await startSystemEngine(
                    sessionId: sessionId,
                    language: language,
                    hotwords: hotwords,
                    isFallback: true,
                    onPartial: onPartial,
                    onLevel: onLevel
                )
                return
            }
            state = .error(message: VoiceRecognitionError.modelUnavailable("Custom ASR API is not configured.").localizedDescription)
            return
        }

        if settings.engineMode == .local,
           let modelId = settings.selectedLocalModelId,
           let localEngine = localEngineFactory(modelId) {
            activeEngine = localEngine
            activeEngineBadge = localEngine.engineBadgeLabel
            if stopRequestedSessionId != sessionId {
                state = .listening
            }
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
                if stopRequestedSessionId == sessionId {
                    activeEngine = nil
                    state = .idle
                    return
                }
                if settings.autoFallbackToSystem {
                    await startSystemEngine(
                        sessionId: sessionId,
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
            sessionId: sessionId,
            language: language,
            hotwords: hotwords,
            isFallback: wantsLocalFallback,
            onPartial: onPartial,
            onLevel: onLevel
        )
    }

    private func startSystemEngine(
        sessionId: UInt64,
        language: VoiceLanguageOption,
        hotwords: [String],
        isFallback: Bool,
        onPartial: @escaping @Sendable (String) -> Void,
        onLevel: @escaping @Sendable (Double) -> Void
    ) async {
        guard activeSessionId == sessionId else { return }
        if stopRequestedSessionId == sessionId {
            activeEngine = nil
            state = .idle
            return
        }
        let sys = systemEngineFactory()
        activeEngine = sys
        activeEngineBadge = sys.engineBadgeLabel
        usedFallbackThisSession = isFallback
        fallbackNoticeVisible = isFallback
        if stopRequestedSessionId != sessionId {
            state = .listening
        }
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
        let sessionId = activeSessionId
        guard sessionId != 0, committingSessionId != sessionId else { return nil }
        let hasPendingStart = (startTask != nil && startTaskSessionId == sessionId)
        guard hasPendingStart || isRecording else { return nil }

        committingSessionId = sessionId
        stopRequestedSessionId = sessionId
        defer {
            if committingSessionId == sessionId {
                committingSessionId = 0
            }
            if stopRequestedSessionId == sessionId {
                stopRequestedSessionId = 0
            }
        }

        if let pendingStart = startTask, startTaskSessionId == sessionId {
            if case .listening = state {
                state = .transcribing
                audioLevel = 0
            }
            await pendingStart.value
            guard activeSessionId == sessionId else { return nil }
        }

        guard let engine = activeEngine else {
            if state == .listening || state == .transcribing {
                state = .idle
            }
            audioLevel = 0
            isCancelPending = false
            return nil
        }
        guard state == .listening || state == .transcribing else { return nil }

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
        stopRequestedSessionId = 0
        committingSessionId = 0
        let pendingStart = startTask
        startTask = nil
        startTaskSessionId = 0
        pendingStart?.cancel()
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
        stopRequestedSessionId = 0
        committingSessionId = 0
        startTask?.cancel()
        startTask = nil
        startTaskSessionId = 0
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

/// Deterministic zero-hardware voice recognition engine activated strictly when
/// `PEBBLE_UITEST_VOICE_STUB=1` is set in XCUITest launch environment.
/// Drives real `VoiceRecordingBarView` waveform & partial transcript animations
/// without requiring Simulator microphone permissions or audio hardware.
private final class UITestStubVoiceEngine: VoiceRecognitionEngine, @unchecked Sendable {
    var engineBadgeLabel: String { "Stub" }

    private var driveTask: Task<Void, Never>?
    private let phrases: [String] = [
        "Testing voice",
        "Testing voice overlay",
        "Testing voice overlay animation smoothness",
    ]

    func start(
        language: VoiceLanguageOption,
        hotwords: [String],
        onPartial: @escaping @Sendable (String) -> Void,
        onLevel: @escaping @Sendable (Double) -> Void
    ) async throws {
        driveTask?.cancel()
        let phrases = self.phrases
        driveTask = Task {
            var step = 0
            while !Task.isCancelled {
                let level = 0.25 + 0.65 * abs(sin(Double(step) * 0.45))
                onLevel(level)
                if step == 3 || step == 10 || step == 18 {
                    let idx = step == 3 ? 0 : (step == 10 ? 1 : 2)
                    onPartial(phrases[idx])
                }
                step += 1
                try? await Task.sleep(for: .milliseconds(33))
            }
        }
    }

    func stopAndFinalize() async throws -> String {
        driveTask?.cancel()
        driveTask = nil
        return phrases.last ?? "Testing voice overlay animation smoothness"
    }

    func cancel() async {
        driveTask?.cancel()
        driveTask = nil
    }
}
