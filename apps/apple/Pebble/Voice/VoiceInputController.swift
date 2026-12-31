import AVFAudio
import Foundation
import Observation

private final class UITestMockVoiceEngine: VoiceRecognitionEngine, @unchecked Sendable {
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

enum VoiceRecordingMode: Equatable, Sendable {
    /// Finger is held down: release immediately finishes & commits; slide up cancels.
    /// HUD hides ambiguous ×/✓ modal buttons so there is zero mental-model conflict.
    case holdToTalk
    /// Hands-free locked recording (entered via quick tap): HUD displays explicit × / ✓ buttons.
    case lockedTap
}

/// Pure, non-destructive helper for async background AI polish backfill.
/// Replaces the exact inserted raw transcript span ONLY if the user has not
/// manually edited, cleared, or sent the composer draft while polish was running.
struct VoiceDraftPolishAnchor: Equatable, Sendable {
    let insertionStartOffset: Int
    let rawText: String

    static func applyReplacement(
        draft: String,
        anchor: VoiceDraftPolishAnchor,
        polishedText: String
    ) -> String? {
        let cleaned = polishedText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleaned.isEmpty, cleaned != anchor.rawText else { return nil }
        let nsDraft = draft as NSString
        let rawLen = (anchor.rawText as NSString).length
        guard anchor.insertionStartOffset >= 0,
              anchor.insertionStartOffset + rawLen <= nsDraft.length else {
            return nil
        }
        let range = NSRange(location: anchor.insertionStartOffset, length: rawLen)
        guard nsDraft.substring(with: range) == anchor.rawText else {
            return nil
        }
        return nsDraft.replacingCharacters(in: range, with: cleaned)
    }
}

/// Deterministic zero-delay press-hold-drag-release state machine for `ComposerVoiceButton`.
/// Starts audio capture IMMEDIATELY on touch-down (0ms wait) so opening syllables are never
/// swallowed, while distinguishing quick tap (promotes already-active recording to hands-free
/// locked mode with explicit ×/✓ controls) from hold-to-talk (release immediately commits,
/// slide up cancels).
struct VoiceHoldGestureStateMachine: Equatable, Sendable {
    enum Phase: Equatable, Sendable {
        case idle
        case pressing(pressId: UInt64, startedCapture: Bool)
        case holding(pressId: UInt64, isCancelPending: Bool)
    }

    enum Action: Equatable, Sendable {
        case none
        /// Emitted immediately at touch-down (t=0ms) when idle so recording starts right away.
        case pressStarted(pressId: UInt64)
        /// Emitted when finger stays down past `defaultHoldDurationMs`, locking into hold-to-talk.
        case promotedToHold(isCancelPending: Bool)
        case cancelPendingChanged(Bool)
        /// Quick tap release (<200ms within tap slop) after starting capture: keep recording in locked mode.
        case tapLocked
        /// Quick tap release while controller was already busy: stop & commit current recording.
        case tapStop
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
            phase = .pressing(pressId: pid, startedCapture: canStartHold)
            return canStartHold ? .pressStarted(pressId: pid) : .none

        case .pressing(let pid, let startedCapture):
            if startedCapture && translationY < cancelThresholdY {
                phase = .holding(pressId: pid, isCancelPending: true)
                return .cancelPendingChanged(true)
            }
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
        guard case .pressing(let activeId, let startedCapture) = phase,
              activeId == pressId,
              startedCapture else {
            return .none
        }
        guard canStartHold else {
            phase = .pressing(pressId: activeId, startedCapture: false)
            return .none
        }
        let isCancel = latestTranslationY < cancelThresholdY
        phase = .holding(pressId: activeId, isCancelPending: isCancel)
        return .promotedToHold(isCancelPending: isCancel)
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

        case .pressing(_, let startedCapture):
            if startedCapture {
                if translationY < cancelThresholdY {
                    return .holdEnded(shouldCancel: true)
                }
                if movedDist <= tapSlopDistance {
                    return .tapLocked
                }
                // User dragged slightly past tap slop before 200ms without entering cancel zone:
                // commit cleanly instead of silently discarding captured speech.
                return .holdEnded(shouldCancel: false)
            } else {
                if movedDist <= tapSlopDistance {
                    return .tapStop
                }
                return .cancelled
            }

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
        case .pressing(_, let startedCapture):
            return startedCapture ? .holdEnded(shouldCancel: true) : .cancelled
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

/// Thread-safe synchronous gate that throttles high-frequency audio-level callbacks
/// (~47 Hz tap) and deduplicates repeated partial transcripts BEFORE spawning
/// `@MainActor` tasks or triggering `@Observable` SwiftUI invalidations.
final class VoiceCallbackGate: @unchecked Sendable {
    static let defaultLevelMinIntervalNs: UInt64 = 33_000_000 // ~30 Hz max
    static let defaultLevelMinDelta: Double = 0.015

    private let lock = NSLock()
    private let minIntervalNs: UInt64
    private let minDelta: Double
    private var lastLevelNs: UInt64 = 0
    private var lastLevel: Double = -1.0
    private var lastPartial: String?

    init(
        minIntervalNs: UInt64 = defaultLevelMinIntervalNs,
        minDelta: Double = defaultLevelMinDelta
    ) {
        self.minIntervalNs = minIntervalNs
        self.minDelta = minDelta
    }

    func shouldEmitLevel(_ level: Double, nowNs: UInt64 = VoiceCallbackGate.monotonicNowNs()) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        // Always let explicit drop to zero settle immediately when coming from a non-zero level.
        if level == 0 && lastLevel != 0 {
            lastLevel = 0
            lastLevelNs = nowNs
            return true
        }
        if lastLevel >= 0 {
            if abs(level - lastLevel) < minDelta {
                return false
            }
            if nowNs >= lastLevelNs && (nowNs - lastLevelNs) < minIntervalNs {
                return false
            }
        }
        lastLevel = level
        lastLevelNs = nowNs
        return true
    }

    func shouldEmitPartial(_ text: String) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        if lastPartial == text {
            return false
        }
        lastPartial = text
        return true
    }

    private static func monotonicNowNs() -> UInt64 {
        var ts = timespec()
        clock_gettime(CLOCK_MONOTONIC, &ts)
        return UInt64(ts.tv_sec) * 1_000_000_000 + UInt64(ts.tv_nsec)
    }
}

@MainActor
@Observable
final class VoiceInputController {
    static let autoSendPolishTimeoutMs: Int = 5_000
    static let backgroundPolishTimeoutMs: Int = 15_000

    var state: VoiceInputState = .idle
    var recordingMode: VoiceRecordingMode = .holdToTalk
    var audioLevel: Double = 0
    var partialText: String = ""
    var activeEngineBadge: String = "Speech"
    var fallbackNoticeVisible: Bool = false
    var fallbackNoticeKey: String = "voiceFallbackNotice"
    var backupHostNoticePeer: String? = nil
    var polishFallbackNoticeVisible: Bool = false
    var isPolishingInBackground: Bool = false
    var isCancelPending: Bool = false
    var lastPermissionErrorIsMic: Bool = false
    var lastPermissionErrorIsSpeech: Bool = false
    var lastErrorKind: VoiceASRErrorKind? = nil
    var pendingRecording: PendingVoiceRecording? = nil

    @ObservationIgnored var polishHandler: ((String, String, [String]) async throws -> String)?
    @ObservationIgnored var customApiTranscribeHandler: CustomAPISpeechEngine.TranscribeHandler?
    @ObservationIgnored var isCustomApiConfigured: (() -> Bool)?
    @ObservationIgnored var isCustomApiHostOffline: (() -> Bool)?
    @ObservationIgnored var isCustomApiConfiguredForSwitch: (() -> Bool)?
    @ObservationIgnored var systemFileTranscribeHandler: ((URL, VoiceLanguageOption, [String]) async throws -> String)?

    @ObservationIgnored private let settings: VoiceSettings
    @ObservationIgnored private let pendingStore: PendingVoiceRecordingStore
    @ObservationIgnored private let systemEngineFactory: () -> any VoiceRecognitionEngine
    @ObservationIgnored private let localEngineFactory: @MainActor (String) -> (any VoiceRecognitionEngine)?
    @ObservationIgnored private let customApiEngineFactory: (@MainActor () -> (any VoiceRecognitionEngine)?)?
    @ObservationIgnored private let permissionStatusProvider: () -> Result<Void, VoiceRecognitionError>?
    @ObservationIgnored private let permissionRequester: () async -> Result<Void, VoiceRecognitionError>
    @ObservationIgnored private let micPermissionRequester: () async -> Result<Void, VoiceRecognitionError>
    @ObservationIgnored private let allowLegacyLocalEngine: Bool

    @ObservationIgnored private var activeEngine: (any VoiceRecognitionEngine)?
    @ObservationIgnored private var usedFallbackThisSession = false
    @ObservationIgnored private var currentHotwords: [String] = []
    @ObservationIgnored private var activeSessionId: UInt64 = 0
    @ObservationIgnored private var startTask: Task<Void, Never>?
    @ObservationIgnored private var startTaskSessionId: UInt64 = 0
    @ObservationIgnored private var stopRequestedSessionId: UInt64 = 0
    @ObservationIgnored private var awaitingPermissionSessionId: UInt64 = 0
    @ObservationIgnored private var committingSessionId: UInt64 = 0
    @ObservationIgnored private var polishTask: Task<String, Error>?
    @ObservationIgnored private var backgroundPolishTask: Task<Void, Never>?
    @ObservationIgnored private var backgroundPolishGeneration: UInt64 = 0
    @ObservationIgnored private var hasPrewarmed = false

    static var isUITestMockEnabled: Bool {
        ProcessInfo.processInfo.arguments.contains("--uitest-voice-mock")
    }

    static var isUITestStubEnabled: Bool {
        ProcessInfo.processInfo.environment["PEBBLE_UITEST_VOICE_STUB"] == "1"
    }

    init(
        settings: VoiceSettings? = nil,
        pendingStore: PendingVoiceRecordingStore? = nil,
        systemEngineFactory: (() -> any VoiceRecognitionEngine)? = nil,
        localEngineFactory: (@MainActor (String) -> (any VoiceRecognitionEngine)?)? = nil,
        customApiEngineFactory: (@MainActor () -> (any VoiceRecognitionEngine)?)? = nil,
        permissionStatusProvider: (() -> Result<Void, VoiceRecognitionError>?)? = nil,
        permissionRequester: (() async -> Result<Void, VoiceRecognitionError>)? = nil,
        micPermissionRequester: (() async -> Result<Void, VoiceRecognitionError>)? = nil,
        polishHandler: ((String, String, [String]) async throws -> String)? = nil,
        systemFileTranscribeHandler: ((URL, VoiceLanguageOption, [String]) async throws -> String)? = nil
    ) {
        let useUITestMock = Self.isUITestMockEnabled
        let useUITestStub = Self.isUITestStubEnabled
        self.settings = settings ?? VoiceSettings.shared
        self.pendingStore = pendingStore ?? PendingVoiceRecordingStore()
        self.systemFileTranscribeHandler = systemFileTranscribeHandler
        // Only enable legacy local engine dispatch when explicitly injected (e.g. unit tests);
        // in production, half-baked on-device models are disabled and migrate seamlessly to system.
        self.allowLegacyLocalEngine = (localEngineFactory != nil)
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

    /// Pre-warms audio session configuration and recognizer metadata off the main thread
    /// strictly when microphone & speech permissions are already granted (never shows prompts).
    func prewarmIfAuthorized() {
        guard !hasPrewarmed, !isBusy else { return }
        if case .success = permissionStatusProvider() {
            hasPrewarmed = true
            let engine = systemEngineFactory()
            let lang = settings.language
            Task.detached(priority: .utility) {
                await engine.prewarm(language: lang)
            }
        }
    }

    func promoteToLockedMode() {
        guard isRecording || isStarting else { return }
        recordingMode = .lockedTap
        isCancelPending = false
    }

    func promoteToHoldMode() {
        guard isRecording || isStarting else { return }
        recordingMode = .holdToTalk
    }

    var canSwitchEngineForPending: Bool {
        guard let pending = pendingRecording else { return false }
        if pending.engineMode == .customApi {
            return true
        }
        return (isCustomApiConfiguredForSwitch?() ?? isCustomApiConfigured?() ?? (customApiTranscribeHandler != nil))
    }

    var targetSwitchEngineForPending: VoiceEngineMode {
        guard let pending = pendingRecording else { return .system }
        return pending.engineMode == .customApi ? .system : .customApi
    }

    /// Synchronously claims a new voice session and schedules engine startup so immediate
    /// release (`stopAndCommit()` / `cancel()`) during cold start is serialized cleanly
    /// without silently evaporating captured speech.
    @discardableResult
    func beginStart(
        hotwords: [String] = [],
        mode: VoiceRecordingMode = .holdToTalk
    ) -> Task<Void, Never>? {
        guard !isBusy else { return nil }
        clearPendingRecordingFile()
        activeSessionId &+= 1
        let sessionId = activeSessionId
        stopRequestedSessionId = 0
        awaitingPermissionSessionId = 0
        committingSessionId = 0
        polishTask?.cancel()
        polishTask = nil
        recordingMode = mode
        fallbackNoticeVisible = false
        fallbackNoticeKey = "voiceFallbackNotice"
        backupHostNoticePeer = nil
        polishFallbackNoticeVisible = false
        usedFallbackThisSession = false
        isCancelPending = false
        partialText = ""
        audioLevel = 0
        lastPermissionErrorIsMic = false
        lastPermissionErrorIsSpeech = false
        lastErrorKind = nil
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

    func start(
        hotwords: [String] = [],
        mode: VoiceRecordingMode = .lockedTap
    ) async {
        guard let task = beginStart(hotwords: hotwords, mode: mode) else { return }
        await task.value
    }

    private func runStart(sessionId: UInt64, hotwords: [String]) async {
        let effectiveMode: VoiceEngineMode = {
            if settings.engineMode == .local && !allowLegacyLocalEngine {
                return .system
            }
            return settings.engineMode
        }()

        let permResult: Result<Void, VoiceRecognitionError>
        if effectiveMode == .customApi {
            awaitingPermissionSessionId = sessionId
            permResult = await micPermissionRequester()
            if awaitingPermissionSessionId == sessionId { awaitingPermissionSessionId = 0 }
        } else if let cachedPerm = permissionStatusProvider() {
            // Fast-path already-granted / already-denied permissions synchronously to avoid IPC lag.
            permResult = cachedPerm
        } else {
            awaitingPermissionSessionId = sessionId
            permResult = await permissionRequester()
            if awaitingPermissionSessionId == sessionId { awaitingPermissionSessionId = 0 }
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
        // Only abort before starting audio if user released during an OS permission dialog.
        // If permissions were already granted and user released quickly after a short word,
        // continue initializing & finalizing so speech is NEVER silently evaporated.
        if stopRequestedSessionId == sessionId && state == .idle {
            return
        }

        // Transition immediately to .listening so VoiceRecordingBarView mounts on the very next frame
        // before AVAudioSession.setActive(true) / AVAudioEngine.start() completes.
        if stopRequestedSessionId != sessionId {
            state = .listening
        }

        let language = settings.language
        let callbackGate = VoiceCallbackGate()
        let onPartial: @Sendable (String) -> Void = { [weak self] text in
            guard callbackGate.shouldEmitPartial(text) else { return }
            Task { @MainActor [weak self] in
                guard let self, self.activeSessionId == sessionId, self.isBusy else { return }
                if self.partialText != text {
                    self.partialText = text
                }
            }
        }
        let onLevel: @Sendable (Double) -> Void = { [weak self] level in
            guard callbackGate.shouldEmitLevel(level) else { return }
            Task { @MainActor [weak self] in
                guard let self, self.activeSessionId == sessionId, self.isRecording else { return }
                if self.audioLevel != level {
                    self.audioLevel = level
                }
            }
        }

        if effectiveMode == .customApi {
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
                    if settings.autoFallbackToSystem {
                        fallbackNoticeKey = (isCustomApiHostOffline?() == true)
                            ? "voiceAsrHostOfflineFallback"
                            : "voiceAsrFallbackNotice"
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
                fallbackNoticeKey = (isCustomApiHostOffline?() == true)
                    ? "voiceAsrHostOfflineFallback"
                    : "voiceAsrFallbackNotice"
                if case .failure(let sysPermErr) = await permissionRequester() {
                    guard activeSessionId == sessionId else { return }
                    if case .speechPermissionDenied = sysPermErr {
                        lastPermissionErrorIsSpeech = true
                    }
                    state = .error(message: sysPermErr.localizedDescription)
                    return
                }
                guard activeSessionId == sessionId else { return }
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

        if effectiveMode == .local,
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

        let wantsLocalFallback = (effectiveMode == .local)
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

    /// Stops recording, finalizes recognition, and commits immediately:
    /// - When `polishEnabled` is ON and `autoSendAfterDictate` is OFF, immediately invokes
    ///   `onRawReady(rawText)` (0ms composer latency!) and runs AI polish asynchronously in
    ///   the background, invoking `onPolished(rawText, polished)` if it improves the transcript.
    /// - When `autoSendAfterDictate` is ON, runs bounded polish before calling `onRawReady`.
    func stopAndCommitStreaming(
        onRawReady: @escaping @MainActor (String) -> Void,
        onPolished: @escaping @MainActor (_ raw: String, _ polished: String) -> Void
    ) async {
        let sessionId = activeSessionId
        guard let rawText = await finalizeRawTranscript(sessionId: sessionId) else { return }
        guard activeSessionId == sessionId else { return }

        guard settings.polishEnabled, let handler = polishHandler else {
            state = .idle
            onRawReady(rawText)
            return
        }

        if settings.autoSendAfterDictate {
            let final = await applyBlockingPolish(to: rawText, sessionId: sessionId, timeoutMs: Self.autoSendPolishTimeoutMs)
            if let final, !final.isEmpty {
                onRawReady(final)
            }
            return
        }

        // Non-blocking fast path: insert raw text into composer IMMEDIATELY, then polish in background.
        state = .idle
        onRawReady(rawText)

        let language = settings.language.rawValue
        let hotwords = currentHotwords
        backgroundPolishTask?.cancel()
        backgroundPolishGeneration &+= 1
        let polishGen = backgroundPolishGeneration
        isPolishingInBackground = true

        backgroundPolishTask = Task { @MainActor [weak self] in
            guard let self else { return }
            defer {
                if self.backgroundPolishGeneration == polishGen {
                    self.isPolishingInBackground = false
                    self.backgroundPolishTask = nil
                }
            }
            do {
                let polished = try await self.runPolishWithTimeout(
                    rawText: rawText,
                    language: language,
                    hotwords: hotwords,
                    timeoutMs: Self.backgroundPolishTimeoutMs,
                    handler: handler
                ).trimmingCharacters(in: .whitespacesAndNewlines)
                guard !Task.isCancelled, self.backgroundPolishGeneration == polishGen else { return }
                if !polished.isEmpty && polished != rawText {
                    onPolished(rawText, polished)
                }
            } catch {
                guard !Task.isCancelled, self.backgroundPolishGeneration == polishGen else { return }
                self.polishFallbackNoticeVisible = true
            }
        }
    }

    func stopAndCommit() async -> String? {
        let sessionId = activeSessionId
        guard let rawText = await finalizeRawTranscript(sessionId: sessionId) else { return nil }
        return await applyBlockingPolish(to: rawText, sessionId: sessionId, timeoutMs: Self.backgroundPolishTimeoutMs)
    }

    private func finalizeRawTranscript(sessionId: UInt64) async -> String? {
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
            // Only leave state .idle if we're waiting on an OS permission alert so runStart aborts
            // cleanly instead of opening the microphone after the user already gave up.
            if awaitingPermissionSessionId != sessionId {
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
            return resolved
        } catch {
            let capturedPCM = engine.takeCapturedAudioPCM16kHz()
            await engine.cancel()
            guard activeSessionId == sessionId else { return nil }
            activeEngine = nil
            let fallbackText = partialText.trimmingCharacters(in: .whitespacesAndNewlines)
            partialText = ""
            isCancelPending = false
            if !fallbackText.isEmpty {
                return fallbackText
            }

            let errKind = VoiceASRErrorClassifier.classify(error)
            let failedEngineMode: VoiceEngineMode = usedFallbackThisSession ? .system : settings.engineMode

            if let pcm = capturedPCM, pcm.count >= VoiceVadChunker.defaultMinFinalSamples {
                let wavData = WavAudioEncoder.encodePCM16(samples: pcm, sampleRate: VoiceVadChunker.sampleRate)
                let durationSec = Double(pcm.count) / Double(VoiceVadChunker.sampleRate)
                if let saved = pendingStore.save(
                    wavData: wavData,
                    durationSec: durationSec,
                    engineMode: failedEngineMode,
                    language: settings.language,
                    hotwords: currentHotwords
                ) {
                    // Seamless offline/timeout auto-fallback: when preferred ASR host (e.g. Mac mini)
                    // went offline or timed out mid-dictation, immediately transcribe the preserved WAV
                    // using Apple System Speech if already authorized (or test handler injected).
                    if failedEngineMode == .customApi && settings.autoFallbackToSystem && errKind.isOfflineOrTimeout && !usedFallbackThisSession {
                        let speechAlreadyAuthorized: Bool = {
                            if systemFileTranscribeHandler != nil { return true }
                            if case .success = permissionStatusProvider() { return true }
                            return false
                        }()
                        if speechAlreadyAuthorized {
                            if let recovered = try? await transcribeSavedFileWithSystem(saved), !recovered.isEmpty {
                                pendingStore.delete(saved)
                                pendingRecording = nil
                                lastErrorKind = nil
                                usedFallbackThisSession = true
                                fallbackNoticeKey = "voiceAsrHostOfflineFallback"
                                fallbackNoticeVisible = true
                                return recovered
                            }
                        }
                    }

                    pendingRecording = saved
                    lastErrorKind = errKind
                    state = .error(message: error.localizedDescription)
                    return nil
                }
            }

            lastErrorKind = errKind
            if errKind == .permissionMic {
                lastPermissionErrorIsMic = true
            } else if errKind == .permissionSpeech {
                lastPermissionErrorIsSpeech = true
            }
            if settings.autoFallbackToSystem && !usedFallbackThisSession && errKind.isOfflineOrTimeout {
                fallbackNoticeVisible = true
            }
            state = .error(message: error.localizedDescription)
            return nil
        }
    }

    private func transcribeSavedFileWithSystem(_ recording: PendingVoiceRecording) async throws -> String {
        if let injected = systemFileTranscribeHandler {
            return try await injected(recording.fileURL, recording.language, recording.hotwords)
                .trimmingCharacters(in: .whitespacesAndNewlines)
        }
        return try await SystemSpeechEngine.transcribeAudioFile(
            url: recording.fileURL,
            language: recording.language,
            hotwords: recording.hotwords
        ).trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// Retries transcribing the preserved local WAV recording using its current engine
    /// (re-checking Hub/Mesh failover routes on customApi). Deletes temp file on success.
    func retryPendingRecording(
        onRawReady: @escaping @MainActor (String) -> Void,
        onPolished: @escaping @MainActor (_ raw: String, _ polished: String) -> Void
    ) async {
        guard let recording = pendingRecording, !isBusy else { return }
        await transcribePendingRecording(
            recording,
            using: recording.engineMode,
            onRawReady: onRawReady,
            onPolished: onPolished
        )
    }

    /// Switches engine (Hub/Custom ASR <-> Apple System Speech) and immediately transcribes
    /// the preserved local WAV file without asking the user to speak again.
    func switchEngineAndRetryPending(
        onRawReady: @escaping @MainActor (String) -> Void,
        onPolished: @escaping @MainActor (_ raw: String, _ polished: String) -> Void
    ) async {
        guard let recording = pendingRecording, !isBusy else { return }
        let targetMode: VoiceEngineMode = (recording.engineMode == .customApi) ? .system : .customApi
        if targetMode == .system && systemFileTranscribeHandler == nil {
            if case .failure(let permErr) = await permissionRequester() {
                if case .speechPermissionDenied = permErr {
                    lastPermissionErrorIsSpeech = true
                }
                lastErrorKind = VoiceASRErrorClassifier.classify(permErr)
                state = .error(message: permErr.localizedDescription)
                return
            }
        }
        settings.engineMode = targetMode
        let updated = PendingVoiceRecording(
            id: recording.id,
            fileURL: recording.fileURL,
            durationSec: recording.durationSec,
            engineMode: targetMode,
            language: recording.language,
            hotwords: recording.hotwords,
            createdAt: recording.createdAt
        )
        pendingRecording = updated
        await transcribePendingRecording(
            updated,
            using: targetMode,
            onRawReady: onRawReady,
            onPolished: onPolished
        )
    }

    private func transcribePendingRecording(
        _ recording: PendingVoiceRecording,
        using mode: VoiceEngineMode,
        onRawReady: @escaping @MainActor (String) -> Void,
        onPolished: @escaping @MainActor (_ raw: String, _ polished: String) -> Void
    ) async {
        activeSessionId &+= 1
        let sessionId = activeSessionId
        state = .transcribing
        lastErrorKind = nil
        lastPermissionErrorIsMic = false
        lastPermissionErrorIsSpeech = false
        audioLevel = 0

        do {
            let text: String
            switch mode {
            case .customApi:
                guard let handler = customApiTranscribeHandler else {
                    throw VoiceRecognitionError.modelUnavailable("Custom ASR API is not configured.")
                }
                guard let wavData = pendingStore.readData(for: recording), !wavData.isEmpty else {
                    throw VoiceRecognitionError.audioEngineFailed("Saved audio file is missing.")
                }
                text = try await handler(
                    wavData,
                    "dictation.wav",
                    "audio/wav",
                    recording.language.rawValue,
                    recording.hotwords
                ).trimmingCharacters(in: .whitespacesAndNewlines)
            case .system, .local:
                text = try await transcribeSavedFileWithSystem(recording)
            }

            guard activeSessionId == sessionId else { return }
            guard !text.isEmpty else {
                lastErrorKind = .noSpeech
                state = .error(message: VoiceRecognitionError.noSpeechDetected.localizedDescription)
                return
            }

            // Success: immediately remove temp WAV file from disk to prevent storage leaks.
            clearPendingRecordingFile()
            currentHotwords = recording.hotwords
            if settings.polishEnabled, let handler = polishHandler {
                if settings.autoSendAfterDictate {
                    let final = await applyBlockingPolish(to: text, sessionId: sessionId, timeoutMs: Self.autoSendPolishTimeoutMs)
                    if let final, !final.isEmpty {
                        onRawReady(final)
                    }
                    return
                }
                state = .idle
                onRawReady(text)
                let language = recording.language.rawValue
                let hotwords = recording.hotwords
                backgroundPolishTask?.cancel()
                backgroundPolishGeneration &+= 1
                let polishGen = backgroundPolishGeneration
                isPolishingInBackground = true
                backgroundPolishTask = Task { @MainActor [weak self] in
                    guard let self else { return }
                    defer {
                        if self.backgroundPolishGeneration == polishGen {
                            self.isPolishingInBackground = false
                            self.backgroundPolishTask = nil
                        }
                    }
                    do {
                        let polished = try await self.runPolishWithTimeout(
                            rawText: text,
                            language: language,
                            hotwords: hotwords,
                            timeoutMs: Self.backgroundPolishTimeoutMs,
                            handler: handler
                        ).trimmingCharacters(in: .whitespacesAndNewlines)
                        guard !Task.isCancelled, self.backgroundPolishGeneration == polishGen else { return }
                        if !polished.isEmpty && polished != text {
                            onPolished(text, polished)
                        }
                    } catch {
                        guard !Task.isCancelled, self.backgroundPolishGeneration == polishGen else { return }
                        self.polishFallbackNoticeVisible = true
                    }
                }
            } else {
                state = .idle
                onRawReady(text)
            }
        } catch {
            guard activeSessionId == sessionId else { return }
            lastErrorKind = VoiceASRErrorClassifier.classify(error)
            state = .error(message: error.localizedDescription)
        }
    }

    private func clearPendingRecordingFile() {
        if let rec = pendingRecording {
            pendingStore.delete(rec)
            pendingRecording = nil
        }
    }

    func discardPendingRecording() {
        clearPendingRecordingFile()
        lastErrorKind = nil
        lastPermissionErrorIsMic = false
        lastPermissionErrorIsSpeech = false
        backupHostNoticePeer = nil
        if case .error = state {
            state = .idle
        }
    }

    private func applyBlockingPolish(to rawText: String, sessionId: UInt64, timeoutMs: Int) async -> String? {
        guard activeSessionId == sessionId else { return nil }
        guard settings.polishEnabled, let handler = polishHandler else {
            state = .idle
            return rawText
        }
        state = .polishing
        let language = settings.language.rawValue
        let hotwords = currentHotwords
        let task = Task<String, Error> { @MainActor in
            try await self.runPolishWithTimeout(
                rawText: rawText,
                language: language,
                hotwords: hotwords,
                timeoutMs: timeoutMs,
                handler: handler
            )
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

    private func runPolishWithTimeout(
        rawText: String,
        language: String,
        hotwords: [String],
        timeoutMs: Int,
        handler: @escaping (String, String, [String]) async throws -> String
    ) async throws -> String {
        let workTask = Task<String, Error> { @MainActor in
            try await handler(rawText, language, hotwords)
        }
        let timerTask = Task<Void, Never> {
            try? await Task.sleep(for: .milliseconds(max(1, timeoutMs)))
            workTask.cancel()
        }
        defer {
            timerTask.cancel()
            workTask.cancel()
        }
        return try await withTaskCancellationHandler {
            try await workTask.value
        } onCancel: {
            workTask.cancel()
            timerTask.cancel()
        }
    }

    func cancelBackgroundPolish() {
        backgroundPolishGeneration &+= 1
        backgroundPolishTask?.cancel()
        backgroundPolishTask = nil
        isPolishingInBackground = false
    }

    func cancel() async {
        activeSessionId &+= 1
        stopRequestedSessionId = 0
        awaitingPermissionSessionId = 0
        committingSessionId = 0
        let pendingStart = startTask
        startTask = nil
        startTaskSessionId = 0
        pendingStart?.cancel()
        polishTask?.cancel()
        polishTask = nil
        cancelBackgroundPolish()
        let engine = activeEngine
        activeEngine = nil
        state = .idle
        audioLevel = 0
        partialText = ""
        isCancelPending = false
        polishFallbackNoticeVisible = false
        backupHostNoticePeer = nil
        if let engine {
            await engine.cancel()
        }
    }

    func dismissError() {
        activeSessionId &+= 1
        stopRequestedSessionId = 0
        awaitingPermissionSessionId = 0
        committingSessionId = 0
        startTask?.cancel()
        startTask = nil
        startTaskSessionId = 0
        polishTask?.cancel()
        polishTask = nil
        clearPendingRecordingFile()
        if case .error = state {
            state = .idle
        }
        lastErrorKind = nil
        lastPermissionErrorIsMic = false
        lastPermissionErrorIsSpeech = false
        polishFallbackNoticeVisible = false
        backupHostNoticePeer = nil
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
