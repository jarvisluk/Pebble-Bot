import AVFAudio
import Foundation
#if os(macOS)
import AppKit; typealias PlatformImage = NSImage
#else
import UIKit; typealias PlatformImage = UIImage
#endif

// Compile & run standalone from worktree root:
//   swiftc -parse-as-library \
//     apps/apple/Tests/VoiceInputTests.swift \
//     apps/apple/Pebble/Models.swift \
//     apps/apple/Pebble/Voice/VoiceSettings.swift \
//     apps/apple/Pebble/Voice/VoiceModelCatalog.swift \
//     apps/apple/Pebble/Voice/VoiceModelManager.swift \
//     apps/apple/Pebble/Voice/VoiceAudioCaptureSource.swift \
//     apps/apple/Pebble/Voice/SystemSpeechEngine.swift \
//     apps/apple/Pebble/Voice/LocalQwenASREngine.swift \
//     apps/apple/Pebble/Voice/CustomAPISpeechEngine.swift \
//     apps/apple/Pebble/Voice/VoiceInputController.swift \
//     -o /tmp/voice_input_tests && /tmp/voice_input_tests

// Standalone test stubs matching helpers in Platform.swift
var platformIsMacOS: Bool {
    #if os(macOS)
    return true
    #else
    return false
    #endif
}
func platformIsModernAppleChip(physicalMemoryGB: Double) -> Bool {
    #if os(macOS) && arch(arm64)
    return true
    #else
    return physicalMemoryGB >= 7.2
    #endif
}
func platformPrewarmVoiceAudioSession() {}
func platformActivateVoiceAudioSession() throws {}
func platformDeactivateVoiceAudioSession() {}

private final class MockVoiceEngine: VoiceRecognitionEngine, @unchecked Sendable {
    let engineBadgeLabel: String
    var startError: Error?
    var stopError: Error?
    var finalText: String
    var partialToEmit: String?
    var capturedPCM: [Float]?
    var cancelled = false
    var started = false
    var lastHotwords: [String] = []

    init(
        badge: String,
        startError: Error? = nil,
        stopError: Error? = nil,
        finalText: String = "hello pebble",
        partialToEmit: String? = "partial",
        capturedPCM: [Float]? = nil
    ) {
        self.engineBadgeLabel = badge
        self.startError = startError
        self.stopError = stopError
        self.finalText = finalText
        self.partialToEmit = partialToEmit
        self.capturedPCM = capturedPCM
    }

    func takeCapturedAudioPCM16kHz() -> [Float]? {
        let out = capturedPCM
        capturedPCM = nil
        return out
    }

    func start(
        language: VoiceLanguageOption,
        hotwords: [String],
        onPartial: @escaping @Sendable (String) -> Void,
        onLevel: @escaping @Sendable (Double) -> Void
    ) async throws {
        if let startError { throw startError }
        started = true
        lastHotwords = hotwords
        onLevel(0.6)
        if let partialToEmit {
            onPartial(partialToEmit)
        }
    }

    func stopAndFinalize() async throws -> String {
        if let stopError { throw stopError }
        return finalText
    }

    func cancel() async {
        cancelled = true
    }
}

private struct VoicePolishGoldenFixture: Decodable {
    let schemaVersion: Int
    let configs: [String: VoicePolishModelConfig]
    let polishResults: [String: VoicePolishResult]
}

private func repoRootURL(filePath: String = #filePath) -> URL {
    // apps/apple/Tests/VoiceInputTests.swift -> repo root is 3 directories up from Tests/
    URL(fileURLWithPath: filePath)
        .deletingLastPathComponent() // Tests
        .deletingLastPathComponent() // apple
        .deletingLastPathComponent() // apps
        .deletingLastPathComponent() // repo root
}

private var passed = 0
private var failed = 0

private func check(_ condition: Bool, _ label: String, file: String = #file, line: Int = #line) {
    if condition {
        passed += 1
        print("  [PASS] \(label)")
    } else {
        failed += 1
        print("  [FAIL] \(label) (\(file):\(line))")
    }
}

@main
struct VoiceInputTestsRunner {
    @MainActor
    static func main() async {
        print("Running VoiceInputTests...")

        // 1. VoiceSettings persistence
        let suiteName = "pebble.voice.tests.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suiteName)!
        defer { defaults.removePersistentDomain(forName: suiteName) }

        let s1 = VoiceSettings(defaults: defaults)
        check(s1.engineMode == .system, "default engineMode is .system")
        check(s1.language == .auto, "default language is .auto")
        check(s1.autoFallbackToSystem == true, "default autoFallbackToSystem is true")
        check(s1.unfocusedLongPressEnabled == true, "default unfocusedLongPressEnabled is true")
        check(s1.autoSendAfterDictate == false, "default autoSendAfterDictate is false")
        check(s1.polishEnabled == false, "default polishEnabled is false")
        check(s1.customVocabularyRaw == "", "default customVocabularyRaw is empty")

        s1.engineMode = .local
        s1.selectedLocalModelId = VoiceModelCatalog.qwen06bCoreMLId
        s1.language = .zh
        s1.autoFallbackToSystem = false
        s1.unfocusedLongPressEnabled = false
        s1.autoSendAfterDictate = true
        s1.polishEnabled = true
        s1.customVocabularyRaw = "Pebble Hub, CoreML\nQwen3-ASR"

        let s2 = VoiceSettings(defaults: defaults)
        check(s2.engineMode == .local, "persisted engineMode is .local")
        check(s2.selectedLocalModelId == VoiceModelCatalog.qwen06bCoreMLId, "persisted selectedLocalModelId matches")
        check(s2.language == .zh, "persisted language is .zh")
        check(s2.autoFallbackToSystem == false, "persisted autoFallbackToSystem is false")
        check(s2.unfocusedLongPressEnabled == false, "persisted unfocusedLongPressEnabled is false")
        check(s2.autoSendAfterDictate == true, "persisted autoSendAfterDictate is true")
        check(s2.polishEnabled == true, "persisted polishEnabled is true")
        check(s2.customVocabularyRaw == "Pebble Hub, CoreML\nQwen3-ASR", "persisted customVocabularyRaw matches")
        check(s2.customVocabularyTerms == ["Pebble Hub", "CoreML", "Qwen3-ASR"], "computed customVocabularyTerms matches")

        // 2. VoiceModelCatalog device capability & disk gating
        let aneSpec = VoiceModelCatalog.spec(for: VoiceModelCatalog.qwen17bANEId)!
        let coreMLSpec = VoiceModelCatalog.spec(for: VoiceModelCatalog.qwen06bCoreMLId)!

        let mac27High = VoiceDeviceCapabilities(
            osMajorVersion: 27,
            osMinorVersion: 0,
            isAppleSiliconOrModernChip: true,
            physicalMemoryGB: 32,
            freeDiskGB: 50
        )
        check(
            VoiceModelCatalog.eligibility(for: aneSpec, capabilities: mac27High, isMacOS: true) == .supported(recommended: true),
            "macOS 27 Apple Silicon 50GB recommends 1.7B ANE"
        )
        check(
            VoiceModelCatalog.eligibility(for: coreMLSpec, capabilities: mac27High, isMacOS: true) == .supported(recommended: false),
            "macOS 27 Apple Silicon 50GB supports 0.6B CoreML (not primary recommended)"
        )

        let mac27LowDisk = VoiceDeviceCapabilities(
            osMajorVersion: 27,
            osMinorVersion: 0,
            isAppleSiliconOrModernChip: true,
            physicalMemoryGB: 16,
            freeDiskGB: 8
        )
        check(
            VoiceModelCatalog.eligibility(for: aneSpec, capabilities: mac27LowDisk, isMacOS: true) == .lowDisk(requiredGB: 15),
            "macOS 27 with 8GB free reports lowDisk(15) for 1.7B ANE"
        )
        check(
            VoiceModelCatalog.eligibility(for: coreMLSpec, capabilities: mac27LowDisk, isMacOS: true) == .supported(recommended: true),
            "macOS 27 with 8GB free recommends 0.6B CoreML"
        )

        let mac14 = VoiceDeviceCapabilities(
            osMajorVersion: 14,
            osMinorVersion: 5,
            isAppleSiliconOrModernChip: true,
            physicalMemoryGB: 16,
            freeDiskGB: 100
        )
        check(
            VoiceModelCatalog.eligibility(for: coreMLSpec, capabilities: mac14, isMacOS: true) == .unsupportedOSOrHardware,
            "macOS 14 marks 0.6B CoreML unsupported"
        )

        let ios18TinyDisk = VoiceDeviceCapabilities(
            osMajorVersion: 18,
            osMinorVersion: 0,
            isAppleSiliconOrModernChip: false,
            physicalMemoryGB: 6,
            freeDiskGB: 1.5
        )
        check(
            VoiceModelCatalog.eligibility(for: coreMLSpec, capabilities: ios18TinyDisk, isMacOS: false) == .lowDisk(requiredGB: 3),
            "iOS 18 with 1.5GB free reports lowDisk(3) for 0.6B CoreML"
        )

        // 3. VoiceInputController state transitions
        let ctrlSettings = VoiceSettings(defaults: defaults)
        ctrlSettings.engineMode = .system
        ctrlSettings.autoFallbackToSystem = true
        let sysMock = MockVoiceEngine(badge: "MockSys", finalText: "ship it")
        let ctrl = VoiceInputController(
            settings: ctrlSettings,
            systemEngineFactory: { sysMock },
            localEngineFactory: { _ in nil },
            permissionRequester: { .success(()) }
        )

        check(ctrl.state == .idle, "controller starts idle")
        await ctrl.start(hotwords: ["pebble"])
        check(ctrl.state == .listening, "controller transitions to listening")
        check(ctrl.activeEngineBadge == "MockSys", "controller exposes active engine badge")
        let committed = await ctrl.stopAndCommit()
        check(committed == "ship it", "stopAndCommit returns finalized transcript")
        check(ctrl.state == .idle, "controller returns to idle after commit")

        // Cancel flow
        await ctrl.start()
        check(ctrl.isRecording, "controller is recording before cancel")
        await ctrl.cancel()
        check(ctrl.state == .idle && sysMock.cancelled, "cancel resets state and cancels engine")

        // 4. Auto-fallback when local engine fails
        ctrlSettings.engineMode = .local
        ctrlSettings.selectedLocalModelId = VoiceModelCatalog.qwen06bCoreMLId
        ctrlSettings.autoFallbackToSystem = true
        let failingLocal = MockVoiceEngine(
            badge: "MockLocal",
            startError: VoiceRecognitionError.modelUnavailable("missing")
        )
        let fallbackSys = MockVoiceEngine(badge: "FallbackSys", finalText: "recovered")
        let fallbackCtrl = VoiceInputController(
            settings: ctrlSettings,
            systemEngineFactory: { fallbackSys },
            localEngineFactory: { _ in failingLocal },
            permissionRequester: { .success(()) }
        )
        await fallbackCtrl.start()
        check(fallbackCtrl.state == .listening, "auto-fallback keeps state listening")
        check(fallbackCtrl.fallbackNoticeVisible == true, "auto-fallback sets fallbackNoticeVisible")
        check(fallbackCtrl.activeEngineBadge == "FallbackSys", "auto-fallback switches badge to system engine")
        let recoveredText = await fallbackCtrl.stopAndCommit()
        check(recoveredText == "recovered", "auto-fallback commits transcript from system engine")

        // 5. No fallback when autoFallbackToSystem == false
        ctrlSettings.autoFallbackToSystem = false
        let noFallbackCtrl = VoiceInputController(
            settings: ctrlSettings,
            systemEngineFactory: { fallbackSys },
            localEngineFactory: { _ in failingLocal },
            permissionRequester: { .success(()) }
        )
        await noFallbackCtrl.start()
        if case .error = noFallbackCtrl.state {
            check(true, "disabling autoFallback surfaces error state")
        } else {
            check(false, "disabling autoFallback surfaces error state")
        }

        // 6. Permission error flags
        let deniedCtrl = VoiceInputController(
            settings: ctrlSettings,
            systemEngineFactory: { sysMock },
            localEngineFactory: { _ in nil },
            permissionRequester: { .failure(.microphonePermissionDenied) }
        )
        await deniedCtrl.start()
        check(deniedCtrl.lastPermissionErrorIsMic == true, "mic permission denial sets flag")
        deniedCtrl.dismissError()
        check(deniedCtrl.state == .idle && deniedCtrl.lastPermissionErrorIsMic == false, "dismissError clears state and flags")

        // 7. Voice polish state transition & success replacement
        let polishSettings = VoiceSettings(defaults: defaults)
        polishSettings.engineMode = .system
        polishSettings.language = .en
        polishSettings.polishEnabled = true
        let rawEngine = MockVoiceEngine(badge: "MockSys", finalText: "um hello pebble ship it")
        var observedPolishingState = false
        var observedHotwords: [String] = []
        var observedLang = ""
        var polishCtrlRef: VoiceInputController?
        let polishCtrl = VoiceInputController(
            settings: polishSettings,
            systemEngineFactory: { rawEngine },
            localEngineFactory: { _ in nil },
            permissionRequester: { .success(()) },
            polishHandler: { text, lang, hotwords in
                observedLang = lang
                observedHotwords = hotwords
                observedPolishingState = (polishCtrlRef?.state == .polishing)
                return "Hello Pebble, ship it."
            }
        )
        polishCtrlRef = polishCtrl
        await polishCtrl.start(hotwords: ["Pebble"])
        let polishedText = await polishCtrl.stopAndCommit()
        check(observedPolishingState == true, "polish transitions state to .polishing")
        check(observedLang == "en", "polish handler receives language")
        check(observedHotwords == ["Pebble"], "polish handler receives hotwords")
        check(polishedText == "Hello Pebble, ship it.", "polish replaces raw transcript on success")
        check(polishCtrl.polishFallbackNoticeVisible == false, "polish success keeps fallback notice hidden")
        check(polishCtrl.state == .idle, "polish returns controller to idle")

        // 8. Voice polish error gracefully falls back to raw transcript
        let fallbackPolishCtrl = VoiceInputController(
            settings: polishSettings,
            systemEngineFactory: { MockVoiceEngine(badge: "MockSys", finalText: "raw transcript kept") },
            localEngineFactory: { _ in nil },
            permissionRequester: { .success(()) },
            polishHandler: { _, _, _ in
                throw URLError(.timedOut)
            }
        )
        await fallbackPolishCtrl.start()
        let keptText = await fallbackPolishCtrl.stopAndCommit()
        check(keptText == "raw transcript kept", "polish error falls back to raw transcript")
        check(fallbackPolishCtrl.polishFallbackNoticeVisible == true, "polish error sets polishFallbackNoticeVisible")
        check(fallbackPolishCtrl.state == .idle, "polish error returns controller to idle")

        // 9. Mid-polish cancel() race: late polish response must be discarded
        let raceSettings = VoiceSettings(defaults: defaults)
        raceSettings.engineMode = .system
        raceSettings.polishEnabled = true
        var polishContinuation: CheckedContinuation<String, Error>?
        var polishStartedCont: CheckedContinuation<Void, Never>?
        let polishStarted = Task {
            await withCheckedContinuation { cont in
                polishStartedCont = cont
            }
        }
        let raceCtrl = VoiceInputController(
            settings: raceSettings,
            systemEngineFactory: { MockVoiceEngine(badge: "MockSys", finalText: "stale transcript") },
            localEngineFactory: { _ in nil },
            permissionRequester: { .success(()) },
            polishHandler: { _, _, _ in
                try await withCheckedThrowingContinuation { cont in
                    polishContinuation = cont
                    polishStartedCont?.resume()
                    polishStartedCont = nil
                }
            }
        )
        await raceCtrl.start()
        let commitTask = Task { await raceCtrl.stopAndCommit() }
        await polishStarted.value
        check(raceCtrl.state == .polishing, "race test reaches .polishing state")
        await raceCtrl.cancel()
        check(raceCtrl.state == .idle, "cancel during polish transitions immediately to .idle")
        polishContinuation?.resume(returning: "should be discarded")
        let racedResult = await commitTask.value
        check(racedResult == nil, "mid-polish cancel discards late response and returns nil")
        check(raceCtrl.state == .idle, "state remains .idle after late polish response")
        check(raceCtrl.polishFallbackNoticeVisible == false, "mid-polish cancel does not set fallback notice")

        // 10. partialText preservation when stopAndFinalize throws
        let partialSettings = VoiceSettings(defaults: defaults)
        partialSettings.engineMode = .system
        partialSettings.polishEnabled = true
        var partialPolishedInput = ""
        let throwingEngine = MockVoiceEngine(
            badge: "MockSys",
            stopError: VoiceRecognitionError.runtimeFailed("mic hiccup"),
            finalText: "",
            partialToEmit: "preserved partial"
        )
        let partialCtrl = VoiceInputController(
            settings: partialSettings,
            systemEngineFactory: { throwingEngine },
            localEngineFactory: { _ in nil },
            permissionRequester: { .success(()) },
            polishHandler: { text, _, _ in
                partialPolishedInput = text
                return "Polished: \(text)"
            }
        )
        await partialCtrl.start()
        // Allow onPartial Task to flush to MainActor
        await Task.yield()
        try? await Task.sleep(for: .milliseconds(20))
        let partialResult = await partialCtrl.stopAndCommit()
        check(partialPolishedInput == "preserved partial", "throwing stop preserves partialText into polish")
        check(partialResult == "Polished: preserved partial", "throwing stop commits polished partialText")

        // 11. Whitespace-only transcript returns nil and transitions to .idle
        let wsSettings = VoiceSettings(defaults: defaults)
        wsSettings.engineMode = .system
        wsSettings.polishEnabled = false
        let wsCtrl = VoiceInputController(
            settings: wsSettings,
            systemEngineFactory: { MockVoiceEngine(badge: "MockSys", finalText: "   \n\t  ", partialToEmit: "   ") },
            localEngineFactory: { _ in nil },
            permissionRequester: { .success(()) }
        )
        await wsCtrl.start()
        let wsResult = await wsCtrl.stopAndCommit()
        check(wsResult == nil, "whitespace-only transcript returns nil")
        check(wsCtrl.state == .idle, "whitespace-only transcript returns to .idle")

        // 12. Double start() isBusy guard
        var engineFactoryCalls = 0
        let guardSettings = VoiceSettings(defaults: defaults)
        guardSettings.engineMode = .system
        let guardCtrl = VoiceInputController(
            settings: guardSettings,
            systemEngineFactory: {
                engineFactoryCalls += 1
                return MockVoiceEngine(badge: "MockSys", finalText: "ok")
            },
            localEngineFactory: { _ in nil },
            permissionRequester: { .success(()) }
        )
        await guardCtrl.start()
        await guardCtrl.start()
        check(engineFactoryCalls == 1, "double start() ignores second call while busy")
        await guardCtrl.cancel()

        // 13. Missing local model + autoFallbackToSystem == false enters .error
        let missingLocalSettings = VoiceSettings(defaults: defaults)
        missingLocalSettings.engineMode = .local
        missingLocalSettings.selectedLocalModelId = "nonexistent-model"
        missingLocalSettings.autoFallbackToSystem = false
        let missingLocalCtrl = VoiceInputController(
            settings: missingLocalSettings,
            systemEngineFactory: { MockVoiceEngine(badge: "MockSys") },
            localEngineFactory: { _ in nil },
            permissionRequester: { .success(()) }
        )
        await missingLocalCtrl.start()
        if case .error = missingLocalCtrl.state {
            check(true, "missing local model without fallback enters .error")
        } else {
            check(false, "missing local model without fallback enters .error")
        }

        // 14. Golden JSON Contract (voice_polish_golden.json)
        let root = repoRootURL()
        let goldenURL = root.appendingPathComponent("testdata/voice/voice_polish_golden.json")
        do {
            let goldenData = try Data(contentsOf: goldenURL)
            let golden = try JSONDecoder().decode(VoicePolishGoldenFixture.self, from: goldenData)
            check(golden.schemaVersion == 1, "golden schemaVersion is 1")
            check(golden.configs.count == 5, "golden contains 5 config fixtures")
            check(golden.configs["unconfigured"]?.configured == false, "golden unconfigured.configured == false")
            check(golden.configs["inherited"]?.inheritsBackground == true, "golden inherited.inheritsBackground == true")
            check(golden.configs["dedicated_harness"]?.harness == "codex", "golden dedicated_harness.harness == codex")
            check(golden.configs["dedicated_openai"]?.baseUrl == "https://dashscope.aliyuncs.com/compatible-mode/v1", "golden dedicated_openai.baseUrl matches")
            check(golden.configs["dedicated_envref"]?.apiKeyEnvRef == "${VOICE_POLISH_KEY}", "golden dedicated_envref.apiKeyEnvRef matches")
            check(golden.polishResults.count == 2, "golden contains 2 polishResult fixtures")
            check(golden.polishResults["changed"]?.changed == true, "golden changed.changed == true")
            check(golden.polishResults["changed"]?.durationMs == 240, "golden changed.durationMs == 240")
            check(golden.polishResults["unchanged"]?.harness == "claude", "golden unchanged.harness == claude")
            check(golden.polishResults["unchanged"]?.durationMs == 185, "golden unchanged.durationMs == 185")
        } catch {
            check(false, "failed to decode voice_polish_golden.json: \(error)")
        }

        // 15. WAV Audio Fixture Replay + VoiceAudioMeter clamping + LocalQwenASREngine fallback contract
        let audioDir = root.appendingPathComponent("testdata/voice/audio", isDirectory: true)
        do {
            let silence = try WavFixtureReader.read(url: audioDir.appendingPathComponent("silence_500ms.wav"))
            let tone = try WavFixtureReader.read(url: audioDir.appendingPathComponent("tone_500ms.wav"))
            let noisy = try WavFixtureReader.read(url: audioDir.appendingPathComponent("noisy_500ms.wav"))

            let silenceLevel = VoiceAudioMeter.rmsLevel(from: silence.samples)
            let toneLevel = VoiceAudioMeter.rmsLevel(from: tone.samples)
            let noisyLevel = VoiceAudioMeter.rmsLevel(from: noisy.samples)

            check(silence.channels == 1 && silence.bitsPerSample == 16, "silence wav is 16-bit mono PCM")
            check(silenceLevel == 0.0, "silence wav RMS level is 0.0 (got \(silenceLevel))")
            check(toneLevel > 0.2 && toneLevel <= 1.0, "tone wav RMS level > 0.2 and clamped (got \(toneLevel))")
            check(noisyLevel > 0.0 && noisyLevel < 1.0, "noisy wav RMS level between 0 and 1 (got \(noisyLevel))")
            check(VoiceAudioMeter.rmsLevel(from: []) == 0.0, "empty samples RMS level is 0.0")
            check(VoiceAudioMeter.rmsLevel(from: [Float](repeating: 10.0, count: 16)) == 1.0, "high amplitude clamps to 1.0")
        } catch {
            check(false, "failed to replay WAV fixtures: \(error)")
        }

        let missingModelURL = FileManager.default.temporaryDirectory
            .appendingPathComponent("pebble-missing-model-\(UUID().uuidString)", isDirectory: true)
        let localFallbackEngine = LocalQwenASREngine(
            modelId: VoiceModelCatalog.qwen06bCoreMLId,
            modelURL: missingModelURL
        )
        do {
            try await localFallbackEngine.start(
                language: .auto,
                hotwords: [],
                onPartial: { _ in },
                onLevel: { _ in }
            )
            check(false, "LocalQwenASREngine missing dir throws modelUnavailable")
        } catch VoiceRecognitionError.modelUnavailable {
            check(true, "LocalQwenASREngine missing dir throws modelUnavailable")
        } catch {
            check(false, "LocalQwenASREngine threw unexpected error: \(error)")
        }

        let emptyModelDir = FileManager.default.temporaryDirectory
            .appendingPathComponent("pebble-empty-model-\(UUID().uuidString)", isDirectory: true)
        try? FileManager.default.createDirectory(at: emptyModelDir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: emptyModelDir) }
        let noCompiledEngine = LocalQwenASREngine(
            modelId: VoiceModelCatalog.qwen06bCoreMLId,
            modelURL: emptyModelDir
        )
        do {
            try await noCompiledEngine.start(
                language: .auto,
                hotwords: [],
                onPartial: { _ in },
                onLevel: { _ in }
            )
            check(false, "LocalQwenASREngine without .mlmodelc throws modelUnavailable")
        } catch VoiceRecognitionError.modelUnavailable {
            check(true, "LocalQwenASREngine without .mlmodelc throws modelUnavailable")
        } catch {
            check(false, "LocalQwenASREngine threw unexpected error: \(error)")
        }

        // 16. Custom vocabulary parsing, deduplication, truncation, capping, merging, and dual-path forwarding
        let mixedRaw = "  Pebble Hub , coreml，Qwen3-ASR、VoicePolishModel;\npebble hub；\r\n  CoreML  ,   , Alpha\rBeta"
        let parsedMixed = VoiceSettings.parseVocabularyTerms(mixedRaw)
        check(
            parsedMixed == ["Pebble Hub", "coreml", "Qwen3-ASR", "VoicePolishModel", "Alpha", "Beta"],
            "parseVocabularyTerms splits all delimiters, trims, skips empty, dedups case-insensitively keeping first casing"
        )

        let overLongTerm = String(repeating: "a", count: 95)
        let parsedLong = VoiceSettings.parseVocabularyTerms(overLongTerm)
        check(parsedLong.count == 1 && parsedLong[0].count == 80, "parseVocabularyTerms truncates terms to 80 chars")

        let overCapRaw = (1...80).map { "Term\($0)" }.joined(separator: "\n")
        let parsedCap = VoiceSettings.parseVocabularyTerms(overCapRaw)
        check(parsedCap.count == 64 && parsedCap.first == "Term1" && parsedCap.last == "Term64", "parseVocabularyTerms caps at 64 terms")

        let merged = VoiceSettings.mergeHotwords(
            custom: ["Pebble Hub", "CoreML", "Qwen3-ASR"],
            contextual: ["coreml", "MyBot", "my-workspace", "PEBBLE HUB"]
        )
        check(
            merged == ["Pebble Hub", "CoreML", "Qwen3-ASR", "MyBot", "my-workspace"],
            "mergeHotwords places custom vocabulary first and deduplicates contextual case-insensitively"
        )

        let mergedCap = VoiceSettings.mergeHotwords(
            custom: (1...60).map { "Custom\($0)" },
            contextual: (1...10).map { "Context\($0)" }
        )
        check(
            mergedCap.count == 64 && mergedCap.first == "Custom1" && mergedCap.last == "Context4",
            "mergeHotwords caps combined list at 64 terms"
        )

        let dualSettings = VoiceSettings(defaults: defaults)
        dualSettings.engineMode = .system
        dualSettings.language = .zh
        dualSettings.polishEnabled = true
        dualSettings.customVocabularyRaw = "Pebble Hub，Qwen3-ASR\nVoicePolishModel"
        let dualEngine = MockVoiceEngine(badge: "DualSys", finalText: "测试 pebble hub 润色")
        var dualPolishHotwords: [String] = []
        let dualCtrl = VoiceInputController(
            settings: dualSettings,
            systemEngineFactory: { dualEngine },
            localEngineFactory: { _ in nil },
            permissionRequester: { .success(()) },
            polishHandler: { text, _, hotwords in
                dualPolishHotwords = hotwords
                return text
            }
        )
        let dualMerged = VoiceSettings.mergeHotwords(
            custom: dualSettings.customVocabularyTerms,
            contextual: ["MyBot", "coreml", "qwen3-asr"]
        )
        await dualCtrl.start(hotwords: dualMerged)
        _ = await dualCtrl.stopAndCommit()
        let expectedDual = ["Pebble Hub", "Qwen3-ASR", "VoicePolishModel", "MyBot", "coreml"]
        check(dualEngine.lastHotwords == expectedDual, "dual-path forwards merged hotwords to ASR engine")
        check(dualPolishHotwords == expectedDual, "dual-path forwards merged hotwords to polishHandler")

        // 16. Custom ASR API engine mode, WAV encoding, transcription & fallback
        let asrSettings = VoiceSettings(defaults: defaults)
        asrSettings.engineMode = .customApi
        asrSettings.language = .zh
        asrSettings.polishEnabled = false
        let asrReloaded = VoiceSettings(defaults: defaults)
        check(asrReloaded.engineMode == .customApi, "persisted engineMode is .customApi")

        let encodedWav = WavAudioEncoder.encodePCM16(samples: Array(repeating: 0.25, count: 2000), sampleRate: 16_000)
        let decodedWav = try! WavFixtureReader.read(data: encodedWav)
        check(decodedWav.sampleRate == 16_000 && decodedWav.channels == 1 && decodedWav.bitsPerSample == 16 && decodedWav.samples.count == 2000, "WavAudioEncoder produces valid 16kHz mono PCM16 WAV")

        final class StaticCaptureSource: VoiceAudioCaptureSource, @unchecked Sendable {
            let samples: [Float]
            init(samples: [Float]) { self.samples = samples }
            func start(onSamples: @escaping @Sendable ([Float]) -> Void, onLevel: @escaping @Sendable (Double) -> Void) async throws {
                onLevel(0.4)
                onSamples(samples)
            }
            func stop() async -> [Float] { samples }
            func cancel() async {}
        }

        final class CaptureBox: @unchecked Sendable {
            var wavBytes = 0
            var lang = ""
            var hotwords: [String] = []
        }
        let box = CaptureBox()
        let customEngine = CustomAPISpeechEngine(
            captureSource: StaticCaptureSource(samples: Array(repeating: 0.1, count: 3200)),
            transcribeHandler: { data, _, _, lang, hw in
                box.wavBytes = data.count
                box.lang = lang
                box.hotwords = hw
                return "hello from custom api"
            }
        )
        let customCtrl = VoiceInputController(
            settings: asrSettings,
            systemEngineFactory: { MockVoiceEngine(badge: "Sys", finalText: "sys fallback") },
            localEngineFactory: { _ in nil },
            customApiEngineFactory: { customEngine },
            permissionRequester: { .failure(.speechPermissionDenied) },
            micPermissionRequester: { .success(()) }
        )
        await customCtrl.start(hotwords: ["Pebble Hub", "SenseVoice"])
        check(customCtrl.activeEngineBadge == "Custom API" && customCtrl.isRecording, "customApi mode starts without SFSpeechRecognizer permission")
        let customText = await customCtrl.stopAndCommit()
        check(customText == "hello from custom api", "customApi mode commits transcribed text")
        check(box.wavBytes == 44 + 3200 * 2 && box.lang == "zh" && box.hotwords == ["Pebble Hub", "SenseVoice"], "CustomAPISpeechEngine forwards WAV, language, and hotwords")

        // Unconfigured customApi falls back to system when autoFallbackToSystem is enabled
        asrSettings.autoFallbackToSystem = true
        let asrFallbackSys = MockVoiceEngine(badge: "SysFB", finalText: "system rescue")
        let fbCtrl = VoiceInputController(
            settings: asrSettings,
            systemEngineFactory: { asrFallbackSys },
            localEngineFactory: { _ in nil },
            permissionRequester: { .success(()) },
            micPermissionRequester: { .success(()) }
        )
        fbCtrl.isCustomApiConfigured = { false }
        await fbCtrl.start(hotwords: [])
        check(fbCtrl.fallbackNoticeVisible && fbCtrl.fallbackNoticeKey == "voiceAsrFallbackNotice" && fbCtrl.activeEngineBadge == "SysFB", "unconfigured customApi falls back to system with voiceAsrFallbackNotice")
        let fbText = await fbCtrl.stopAndCommit()
        check(fbText == "system rescue", "customApi fallback commits system transcript")

        // 17. Regression: convertOrCopyPCMBuffer (48kHz Float32 -> 16kHz Int16/Float32 + same-format deep copy)
        if let srcFmt48 = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: 48_000, channels: 1, interleaved: false),
           let dstFmt16Int = AVAudioFormat(commonFormat: .pcmFormatInt16, sampleRate: 16_000, channels: 1, interleaved: true),
           let dstFmt16Float = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: 16_000, channels: 1, interleaved: false),
           let srcBuf = AVAudioPCMBuffer(pcmFormat: srcFmt48, frameCapacity: 1024) {
            srcBuf.frameLength = 1024
            if let ch = srcBuf.floatChannelData?[0] {
                for i in 0..<1024 {
                    ch[i] = sinf(Float(i) * 0.1) * 0.25
                }
            }

            let convInt = AVAudioConverter(from: srcFmt48, to: dstFmt16Int)
            let outInt = SystemSpeechEngine.convertOrCopyPCMBuffer(srcBuf, converter: convInt, targetFormat: dstFmt16Int)
            check(
                outInt != nil && outInt!.frameLength > 0 && outInt!.format == dstFmt16Int,
                "convertOrCopyPCMBuffer converts 48kHz Float32 -> 16kHz Int16 owned buffer"
            )

            let convFloat = AVAudioConverter(from: srcFmt48, to: dstFmt16Float)
            let outFloat = SystemSpeechEngine.convertOrCopyPCMBuffer(srcBuf, converter: convFloat, targetFormat: dstFmt16Float)
            check(
                outFloat != nil && outFloat!.frameLength > 0 && outFloat!.format == dstFmt16Float,
                "convertOrCopyPCMBuffer converts 48kHz Float32 -> 16kHz Float32 owned buffer"
            )

            let copied = SystemSpeechEngine.convertOrCopyPCMBuffer(srcBuf, converter: nil, targetFormat: srcFmt48)
            check(
                copied != nil && copied !== srcBuf && copied!.frameLength == srcBuf.frameLength,
                "convertOrCopyPCMBuffer deep-copies same-format buffer into distinct owned instance"
            )
            if let orig = srcBuf.floatChannelData?[0], let dup = copied?.floatChannelData?[0] {
                let firstMatch = orig[0] == dup[0] && orig[512] == dup[512]
                orig[0] = 0.99
                check(firstMatch && dup[0] != 0.99, "deep-copied buffer is isolated from source buffer reuse")
            }
        } else {
            check(false, "failed to construct AVAudioFormat fixtures for convertOrCopyPCMBuffer regression test")
        }

        // 18. Regression: optimistic .listening state before slow engine.start() + cancel mid-start
        final class SlowStartMockEngine: VoiceRecognitionEngine, @unchecked Sendable {
            let engineBadgeLabel = "SlowMock"
            var startGate: CheckedContinuation<Void, Never>?
            var startEntered = false
            var cancelled = false
            func start(
                language: VoiceLanguageOption,
                hotwords: [String],
                onPartial: @escaping @Sendable (String) -> Void,
                onLevel: @escaping @Sendable (Double) -> Void
            ) async throws {
                startEntered = true
                await withCheckedContinuation { cont in
                    startGate = cont
                }
            }
            func stopAndFinalize() async throws -> String { "" }
            func cancel() async {
                cancelled = true
                startGate?.resume()
                startGate = nil
            }
        }

        let slowSettings = VoiceSettings(defaults: defaults)
        slowSettings.engineMode = .system
        let slowEngine = SlowStartMockEngine()
        let slowCtrl = VoiceInputController(
            settings: slowSettings,
            systemEngineFactory: { slowEngine },
            localEngineFactory: { _ in nil },
            permissionStatusProvider: { .success(()) },
            permissionRequester: {
                check(false, "permissionRequester must NOT be called when cached permission is .success")
                return .success(())
            }
        )
        let startTask = Task { @MainActor in
            await slowCtrl.start()
        }
        try? await Task.sleep(for: .milliseconds(30))
        check(slowCtrl.state == .listening, "controller enters .listening immediately while engine.start() is suspended")
        check(slowEngine.startEntered, "slow engine.start() was entered asynchronously")

        await slowCtrl.cancel()
        await startTask.value
        check(slowCtrl.state == .idle && slowEngine.cancelled, "canceling during slow engine.start() resets state to .idle and cancels engine")

        // 19. Regression: VoiceHoldGestureStateMachine (0ms touch-down immediate capture, quick tap lock, hold commit, slide-up cancel, pullback, interruption)
        var gm = VoiceHoldGestureStateMachine()
        check(!gm.isPressingOrHolding && !gm.isHolding, "gesture machine starts idle")

        // Short tap (<200ms, minimal jitter): starts capture immediately on touch-down, promotes to locked tap on quick release
        let tapDown = gm.handleDragChanged(translationX: 0, translationY: 0, canStartHold: true)
        guard case .pressStarted(let tapPressId) = tapDown else {
            check(false, "initial drag down starts capture immediately at 0ms")
            fatalError("unreachable")
        }
        check(tapPressId == 1, "first press gets pressId 1")
        check(gm.handleDragChanged(translationX: 6, translationY: -8, canStartHold: true) == .none, "jitter during pressing stays pressing")
        check(gm.handleDragEnded(translationX: 6, translationY: -8) == .tapLocked, "releasing within tap slop before 200ms emits .tapLocked")
        check(!gm.isPressingOrHolding, "gesture machine resets to idle after tapLocked")
        check(gm.handleHoldTimerFired(pressId: tapPressId, canStartHold: true) == .none, "stale timer from finished tap is ignored")

        // Fast slide-up before 200ms cancels immediately instead of locking
        let fastCancelDown = gm.handleDragChanged(translationX: 0, translationY: 0, canStartHold: true)
        guard case .pressStarted(let fastCancelId) = fastCancelDown else {
            check(false, "fast slide-up down starts capture immediately")
            fatalError("unreachable")
        }
        check(gm.handleDragChanged(translationX: 0, translationY: -75, canStartHold: true) == .cancelPendingChanged(true), "sliding above -60pt before 200ms enters cancel pending immediately")
        check(gm.handleDragEnded(translationX: 0, translationY: -75) == .holdEnded(shouldCancel: true), "releasing above -60pt before 200ms cancels cleanly")
        check(gm.handleHoldTimerFired(pressId: fastCancelId, canStartHold: true) == .none, "stale timer after fast cancel is ignored")

        // Hold >=200ms promotes to hold-to-talk and commits on release without drag
        let holdDown = gm.handleDragChanged(translationX: 0, translationY: 0, canStartHold: true)
        guard case .pressStarted(let holdPressId) = holdDown else {
            check(false, "hold down starts capture immediately at 0ms")
            fatalError("unreachable")
        }
        check(
            gm.handleHoldTimerFired(pressId: holdPressId, canStartHold: true) == .promotedToHold(isCancelPending: false),
            "hold timer firing promotes active capture into hold-to-talk mode"
        )
        check(gm.isHolding, "gesture machine is in holding phase")
        check(gm.handleDragEnded(translationX: 2, translationY: -5) == .holdEnded(shouldCancel: false), "releasing hold without slide-up commits")

        // Hold + slide-up past -60 -> pullback -> slide-up again -> release cancels
        let cancelDown = gm.handleDragChanged(translationX: 0, translationY: 0, canStartHold: true)
        guard case .pressStarted(let cancelPressId) = cancelDown else {
            check(false, "cancel-hold down starts capture immediately")
            fatalError("unreachable")
        }
        check(gm.handleHoldTimerFired(pressId: cancelPressId, canStartHold: true) == .promotedToHold(isCancelPending: false), "hold promotes for slide-up test")
        check(gm.handleDragChanged(translationX: 0, translationY: -75, canStartHold: true) == .cancelPendingChanged(true), "sliding above -60pt enters cancel pending")
        check(gm.handleDragChanged(translationX: 0, translationY: -80, canStartHold: true) == .none, "staying above -60pt does not re-emit")
        check(gm.handleDragChanged(translationX: 0, translationY: -20, canStartHold: true) == .cancelPendingChanged(false), "pulling back below -60pt clears cancel pending")
        check(gm.handleDragChanged(translationX: 0, translationY: -90, canStartHold: true) == .cancelPendingChanged(true), "sliding above -60pt again re-enters cancel pending")
        check(gm.handleDragEnded(translationX: 0, translationY: -90) == .holdEnded(shouldCancel: true), "releasing above -60pt cancels")

        // Hold + slide-up + pullback + release commits
        if case .pressStarted(let pullbackId) = gm.handleDragChanged(translationX: 0, translationY: 0, canStartHold: true) {
            _ = gm.handleHoldTimerFired(pressId: pullbackId, canStartHold: true)
            _ = gm.handleDragChanged(translationX: 0, translationY: -85, canStartHold: true)
            _ = gm.handleDragChanged(translationX: 0, translationY: -15, canStartHold: true)
            check(gm.handleDragEnded(translationX: 0, translationY: -15) == .holdEnded(shouldCancel: false), "pulling back from cancel zone and releasing commits")
        }

        // System interruption while holding cancels cleanly
        if case .pressStarted(let interruptId) = gm.handleDragChanged(translationX: 0, translationY: 0, canStartHold: true) {
            _ = gm.handleHoldTimerFired(pressId: interruptId, canStartHold: true)
            check(gm.handleGestureInterrupted() == .holdEnded(shouldCancel: true), "system interruption while holding emits holdEnded(shouldCancel: true)")
            check(!gm.isPressingOrHolding, "interrupted gesture resets to idle")
        }

        // Press when already busy does not start a new capture; short release emits .tapStop to stop
        check(gm.handleDragChanged(translationX: 0, translationY: 0, canStartHold: false) == .none, "press while already busy does not start capture")
        check(gm.handleDragEnded(translationX: 0, translationY: 0) == .tapStop, "release while already busy acts as tapStop")

        // 20. Regression: stopAndCommit() during slow engine.start() waits for init and commits cleanly
        final class ColdStartCommitMockEngine: VoiceRecognitionEngine, @unchecked Sendable {
            let engineBadgeLabel = "ColdStartMock"
            var startGate: CheckedContinuation<Void, Never>?
            var startEntered = false
            var isActive = false
            var stopCalls = 0
            var cancelled = false
            func start(
                language: VoiceLanguageOption,
                hotwords: [String],
                onPartial: @escaping @Sendable (String) -> Void,
                onLevel: @escaping @Sendable (Double) -> Void
            ) async throws {
                startEntered = true
                await withCheckedContinuation { cont in
                    startGate = cont
                }
                isActive = true
                onPartial("cold start transcript")
            }
            func stopAndFinalize() async throws -> String {
                stopCalls += 1
                guard isActive else { return "" }
                isActive = false
                return "cold start transcript"
            }
            func cancel() async {
                cancelled = true
                isActive = false
                startGate?.resume()
                startGate = nil
            }
        }

        let coldSettings = VoiceSettings(defaults: defaults)
        coldSettings.engineMode = .system
        coldSettings.polishEnabled = false
        let coldEngine = ColdStartCommitMockEngine()
        let coldCtrl = VoiceInputController(
            settings: coldSettings,
            systemEngineFactory: { coldEngine },
            localEngineFactory: { _ in nil },
            permissionStatusProvider: { .success(()) }
        )
        coldCtrl.beginStart()
        try? await Task.sleep(for: .milliseconds(30))
        check(coldEngine.startEntered && coldCtrl.isStarting && coldCtrl.isBusy, "cold start enters engine.start() with isStarting/isBusy true")

        let coldCommitTask = Task { @MainActor in
            await coldCtrl.stopAndCommit()
        }
        try? await Task.sleep(for: .milliseconds(30))
        check(coldEngine.stopCalls == 0, "stopAndCommit() waits for in-flight engine.start() instead of calling stop prematurely")
        check(coldCtrl.state == .transcribing, "stopAndCommit() transitions UI to .transcribing while awaiting cold start")

        coldEngine.startGate?.resume()
        coldEngine.startGate = nil
        let coldCommitted = await coldCommitTask.value
        check(coldCommitted == "cold start transcript", "stopAndCommit() during cold start finalizes and returns transcript")
        check(coldEngine.stopCalls == 1 && !coldEngine.isActive, "cold start engine was finalized exactly once and deactivated")
        check(coldCtrl.state == .idle && !coldCtrl.isBusy && !coldCtrl.isStarting, "controller returns to idle cleanly after cold-start commit")

        // 21. Regression: stopAndCommit() while awaiting permissionRequester() aborts before opening engine
        var permGate: CheckedContinuation<Result<Void, VoiceRecognitionError>, Never>?
        var permEngineCreated = 0
        let permStopCtrl = VoiceInputController(
            settings: coldSettings,
            systemEngineFactory: {
                permEngineCreated += 1
                return MockVoiceEngine(badge: "NeverStarted")
            },
            localEngineFactory: { _ in nil },
            permissionRequester: {
                await withCheckedContinuation { cont in
                    permGate = cont
                }
            }
        )
        permStopCtrl.beginStart()
        try? await Task.sleep(for: .milliseconds(20))
        check(permStopCtrl.isBusy && permStopCtrl.isStarting, "controller reports busy/starting while awaiting permissions")
        let permCommitTask = Task { @MainActor in
            await permStopCtrl.stopAndCommit()
        }
        try? await Task.sleep(for: .milliseconds(20))
        permGate?.resume(returning: .success(()))
        permGate = nil
        let permCommitResult = await permCommitTask.value
        check(permCommitResult == nil, "releasing while permission prompt is pending returns nil")
        check(permEngineCreated == 0, "releasing during permission check never starts audio engine")
        check(permStopCtrl.state == .idle && !permStopCtrl.isBusy, "controller does not get stuck in .listening after permission-phase release")

        // 22. Regression: cancel() while awaiting permissionRequester() aborts cleanly
        var permCancelGate: CheckedContinuation<Result<Void, VoiceRecognitionError>, Never>?
        var permCancelEngineCreated = 0
        let permCancelCtrl = VoiceInputController(
            settings: coldSettings,
            systemEngineFactory: {
                permCancelEngineCreated += 1
                return MockVoiceEngine(badge: "NeverStartedCancel")
            },
            localEngineFactory: { _ in nil },
            permissionRequester: {
                await withCheckedContinuation { cont in
                    permCancelGate = cont
                }
            }
        )
        permCancelCtrl.beginStart()
        try? await Task.sleep(for: .milliseconds(20))
        await permCancelCtrl.cancel()
        check(permCancelCtrl.state == .idle && !permCancelCtrl.isBusy, "cancel during permission check resets state immediately")
        permCancelGate?.resume(returning: .success(()))
        permCancelGate = nil
        try? await Task.sleep(for: .milliseconds(20))
        check(permCancelEngineCreated == 0 && permCancelCtrl.state == .idle, "late permission grant after cancel never starts audio engine")

        // 23. Zero-swallow VoiceAudioPreRollBuffer FIFO drain & live passthrough
        let preRoll = VoiceAudioPreRollBuffer<Int>(maxBufferedFrames: 3)
        preRoll.append(1)
        preRoll.append(2)
        preRoll.append(3)
        preRoll.append(4) // Evicts oldest (1), keeps [2, 3, 4]
        var drainedFrames: [Int] = []
        preRoll.attachSink { frame in
            drainedFrames.append(frame)
        }
        preRoll.append(5)
        preRoll.close()
        preRoll.append(6)
        check(drainedFrames == [2, 3, 4, 5], "VoiceAudioPreRollBuffer drains bounded FIFO frames on attach and passes live frames through until closed")

        // 24. Event-driven VoiceFinalizeSignal wakes immediately without blind 150ms sleep
        let fastSignal = VoiceFinalizeSignal()
        let sigStart = CFAbsoluteTimeGetCurrent()
        Task {
            try? await Task.sleep(for: .milliseconds(25))
            fastSignal.signal()
        }
        await fastSignal.wait(timeoutMs: 2500)
        let sigElapsedMs = (CFAbsoluteTimeGetCurrent() - sigStart) * 1000.0
        check(sigElapsedMs < 500.0, "VoiceFinalizeSignal resolves immediately upon signal without waiting full 2500ms timeout (got \(Int(sigElapsedMs))ms)")

        // 25. VoiceVadChunker & CustomAPISpeechEngine progressive streaming on silence boundary
        let vadChunker = VoiceVadChunker(
            minSpeechSamples: 3200,
            silenceFlushSamples: 1600,
            minFinalSamples: 800,
            speechRMSThreshold: 0.02
        )
        let speechFrame = [Float](repeating: 0.25, count: 1600)
        let silenceFrame = [Float](repeating: 0.0, count: 1600)
        check(vadChunker.append(speechFrame) == nil, "first speech frame buffers without splitting")
        check(vadChunker.append(speechFrame) == nil, "speech without trailing silence keeps accumulating")
        let emittedChunk = vadChunker.append(silenceFrame)
        check(emittedChunk != nil && emittedChunk!.count == 4800, "silence after sufficient speech emits progressive chunk immediately")
        check(vadChunker.append(speechFrame) == nil, "second utterance starts fresh buffer")
        let tailChunk = vadChunker.flushRemaining(requireSpeech: true)
        check(tailChunk != nil && tailChunk!.count == 1600, "flushRemaining returns second utterance tail")

        final class StreamingCaptureSource: VoiceAudioCaptureSource, @unchecked Sendable {
            func start(onSamples: @escaping @Sendable ([Float]) -> Void, onLevel: @escaping @Sendable (Double) -> Void) async throws {
                onLevel(0.5)
                onSamples([Float](repeating: 0.25, count: 1600))
                onSamples([Float](repeating: 0.25, count: 1600))
                onSamples([Float](repeating: 0.0, count: 1600))
                onSamples([Float](repeating: 0.25, count: 1600))
            }
            func stop() async -> [Float] { [] }
            func cancel() async {}
        }

        final class StreamCaptureState: @unchecked Sendable {
            let lock = NSLock()
            var callCount = 0
            var partials: [String] = []
        }
        let streamState = StreamCaptureState()
        let streamingCustomEngine = CustomAPISpeechEngine(
            captureSource: StreamingCaptureSource(),
            tailFlushMs: 0,
            chunker: VoiceVadChunker(
                minSpeechSamples: 3200,
                silenceFlushSamples: 1600,
                minFinalSamples: 800,
                speechRMSThreshold: 0.02
            ),
            transcribeHandler: { _, _, _, _, _ in
                let idx: Int = streamState.lock.withLock {
                    streamState.callCount += 1
                    return streamState.callCount
                }
                return idx == 1 ? "first segment" : "second segment"
            }
        )
        try! await streamingCustomEngine.start(
            language: .en,
            hotwords: [],
            onPartial: { text in
                if !text.isEmpty {
                    streamState.lock.withLock { streamState.partials.append(text) }
                }
            },
            onLevel: { _ in }
        )
        try? await Task.sleep(for: .milliseconds(30))
        let partialsBeforeStop = streamState.lock.withLock { streamState.partials }
        check(partialsBeforeStop.contains("first segment"), "CustomAPISpeechEngine streams first VAD segment partial BEFORE stopAndFinalize()")
        let combinedStreamText = try! await streamingCustomEngine.stopAndFinalize()
        check(combinedStreamText == "first segment second segment", "CustomAPISpeechEngine joins streamed segments with tail cleanly (got '\(combinedStreamText)')")

        // 26. Non-blocking AI polish & VoiceDraftPolishAnchor safe backfill
        let nbSettings = VoiceSettings(defaults: defaults)
        nbSettings.engineMode = .system
        nbSettings.polishEnabled = true
        nbSettings.autoSendAfterDictate = false
        var nbPolishGate: CheckedContinuation<String, Error>?
        var nbPolishStartedCont: CheckedContinuation<Void, Never>?
        let nbPolishStarted = Task {
            await withCheckedContinuation { cont in
                nbPolishStartedCont = cont
            }
        }
        var nbPolishDoneCont: CheckedContinuation<Void, Never>?
        let nbPolishDone = Task {
            await withCheckedContinuation { cont in
                nbPolishDoneCont = cont
            }
        }
        var nbRawCommitted: String?
        var nbPolishedPair: (String, String)?
        let nbCtrl = VoiceInputController(
            settings: nbSettings,
            systemEngineFactory: { MockVoiceEngine(badge: "SysNB", finalText: "um check the logs") },
            localEngineFactory: { _ in nil },
            permissionStatusProvider: { .success(()) },
            polishHandler: { _, _, _ in
                try await withCheckedThrowingContinuation { cont in
                    nbPolishGate = cont
                    nbPolishStartedCont?.resume()
                    nbPolishStartedCont = nil
                }
            }
        )
        await nbCtrl.start(mode: .holdToTalk)
        check(nbCtrl.recordingMode == .holdToTalk, "controller tracks holdToTalk recordingMode")
        nbCtrl.promoteToLockedMode()
        check(nbCtrl.recordingMode == .lockedTap, "promoteToLockedMode switches to lockedTap")

        await nbCtrl.stopAndCommitStreaming(
            onRawReady: { raw in nbRawCommitted = raw },
            onPolished: { raw, polished in
                nbPolishedPair = (raw, polished)
                nbPolishDoneCont?.resume()
                nbPolishDoneCont = nil
            }
        )
        check(nbRawCommitted == "um check the logs", "non-blocking polish inserts raw transcript immediately at 0ms")
        check(nbCtrl.state == .idle && !nbCtrl.isBusy, "controller returns to .idle immediately while background polish runs")
        check(nbCtrl.isPolishingInBackground, "isPolishingInBackground is true while polish is in flight")

        await nbPolishStarted.value
        nbPolishGate?.resume(returning: "Check the logs.")
        nbPolishGate = nil
        await nbPolishDone.value
        await Task.yield()
        check(nbPolishedPair?.0 == "um check the logs" && nbPolishedPair?.1 == "Check the logs.", "background polish invokes onPolished when complete")
        check(!nbCtrl.isPolishingInBackground, "isPolishingInBackground clears after polish completes")

        let anchor = VoiceDraftPolishAnchor(insertionStartOffset: 6, rawText: "um check the logs")
        let replaced = VoiceDraftPolishAnchor.applyReplacement(
            draft: "Hello um check the logs",
            anchor: anchor,
            polishedText: "Check the logs."
        )
        check(replaced == "Hello Check the logs.", "VoiceDraftPolishAnchor safely replaces exact inserted span")
        let skippedAfterUserEdit = VoiceDraftPolishAnchor.applyReplacement(
            draft: "Hello um check the server logs",
            anchor: anchor,
            polishedText: "Check the logs."
        )
        check(skippedAfterUserEdit == nil, "VoiceDraftPolishAnchor discards late polish if user edited the span")
        let skippedAfterSend = VoiceDraftPolishAnchor.applyReplacement(
            draft: "",
            anchor: anchor,
            polishedText: "Check the logs."
        )
        check(skippedAfterSend == nil, "VoiceDraftPolishAnchor discards late polish if user already sent/cleared draft")

        // 27. Production controller without injected localEngineFactory silently migrates .local -> .system
        let prodSettings = VoiceSettings(defaults: defaults)
        prodSettings.engineMode = .local
        prodSettings.autoFallbackToSystem = false
        let prodSys = MockVoiceEngine(badge: "ProdSys", finalText: "migrated cleanly")
        let prodCtrl = VoiceInputController(
            settings: prodSettings,
            systemEngineFactory: { prodSys },
            permissionStatusProvider: { .success(()) }
        )
        await prodCtrl.start()
        check(prodCtrl.state == .listening && prodCtrl.activeEngineBadge == "ProdSys" && !prodCtrl.fallbackNoticeVisible, "production controller seamlessly routes legacy .local setting to system engine without error or warning")
        _ = await prodCtrl.stopAndCommit()

        // 28. Run 20261231e: VoiceCallbackGate throttling, dedup, and zero-copy chunker / SIMD WAV parity
        let gate = VoiceCallbackGate(minIntervalNs: 33_000_000, minDelta: 0.015)
        check(gate.shouldEmitLevel(0.20, nowNs: 1_000_000_000), "VoiceCallbackGate emits first level sample")
        check(!gate.shouldEmitLevel(0.80, nowNs: 1_010_000_000), "VoiceCallbackGate throttles level within 33ms")
        check(!gate.shouldEmitLevel(0.205, nowNs: 1_050_000_000), "VoiceCallbackGate suppresses level jitter below delta")
        check(gate.shouldEmitLevel(0.45, nowNs: 1_050_000_000), "VoiceCallbackGate emits level after interval and delta")
        check(gate.shouldEmitLevel(0.0, nowNs: 1_051_000_000), "VoiceCallbackGate passes immediate drop to zero")
        check(!gate.shouldEmitLevel(0.0, nowNs: 1_100_000_000), "VoiceCallbackGate suppresses duplicate zero level")
        check(gate.shouldEmitPartial("hello"), "VoiceCallbackGate emits first partial transcript")
        check(!gate.shouldEmitPartial("hello"), "VoiceCallbackGate suppresses duplicate partial transcript")
        check(gate.shouldEmitPartial("hello world"), "VoiceCallbackGate emits changed partial transcript")

        // SIMD WavAudioEncoder parity on large (>=64 samples) buffer including boundary clamping
        var waveSamples: [Float] = (0..<256).map { sin(Float($0) * 0.1) * 0.8 }
        waveSamples[0] = -1.5
        waveSamples[1] = -1.0
        waveSamples[2] = 0.0
        waveSamples[3] = 1.0
        waveSamples[4] = 1.5
        let simdWav = WavAudioEncoder.encodePCM16(samples: waveSamples, sampleRate: 16_000)
        let readSimdWav = try! WavFixtureReader.read(data: simdWav)
        let raw0 = simdWav.withUnsafeBytes { $0.loadUnaligned(fromByteOffset: 44, as: Int16.self).littleEndian }
        let raw1 = simdWav.withUnsafeBytes { $0.loadUnaligned(fromByteOffset: 46, as: Int16.self).littleEndian }
        let raw2 = simdWav.withUnsafeBytes { $0.loadUnaligned(fromByteOffset: 48, as: Int16.self).littleEndian }
        let raw3 = simdWav.withUnsafeBytes { $0.loadUnaligned(fromByteOffset: 50, as: Int16.self).littleEndian }
        let raw4 = simdWav.withUnsafeBytes { $0.loadUnaligned(fromByteOffset: 52, as: Int16.self).littleEndian }
        check(readSimdWav.samples.count == 256 && raw0 == -32768 && raw1 == -32768 && raw2 == 0 && raw3 == 32767 && raw4 == 32767, "SIMD WavAudioEncoder preserves exact clamping boundaries")

        // Zero-copy UnsafeBufferPointer overload matches [Float] overload
        let chunkerArr = VoiceVadChunker(minSpeechSamples: 1000, silenceFlushSamples: 500, minFinalSamples: 100)
        let chunkerPtr = VoiceVadChunker(minSpeechSamples: 1000, silenceFlushSamples: 500, minFinalSamples: 100)
        let loud = [Float](repeating: 0.25, count: 600)
        let quiet = [Float](repeating: 0.0005, count: 600)
        _ = chunkerArr.append(loud); _ = chunkerArr.append(loud)
        let outArr = chunkerArr.append(quiet)
        let outPtr: [Float]? = loud.withUnsafeBufferPointer { lp in
            quiet.withUnsafeBufferPointer { qp in
                _ = chunkerPtr.append(lp); _ = chunkerPtr.append(lp)
                return chunkerPtr.append(qp)
            }
        }
        check(outArr != nil && outArr == outPtr, "VoiceVadChunker UnsafeBufferPointer append matches Array append")

        // 29. Batch 2-2: ASR offline auto-fallback & preserved audio retry / switch / discard cleanup
        check(VoiceASRErrorClassifier.classify(VoiceASRTransportError(code: "voice_asr_host_offline", status: 503, message: "offline")) == .hostOffline, "classifies voice_asr_host_offline as .hostOffline")
        check(VoiceASRErrorClassifier.classify(VoiceASRTransportError(code: "voice_asr_timeout", status: 504, message: "timeout")) == .timeout, "classifies voice_asr_timeout as .timeout")
        check(VoiceASRErrorClassifier.classify(URLError(.timedOut)) == .timeout, "classifies URLError.timedOut as .timeout")
        check(VoiceASRErrorClassifier.formatDuration(4.2) == "4s" && VoiceASRErrorClassifier.formatDuration(65) == "1:05", "formats pending audio duration cleanly")

        let pendingTempDir = FileManager.default.temporaryDirectory.appendingPathComponent("pebble-voice-pending-test-\(UUID().uuidString)", isDirectory: true)
        defer { try? FileManager.default.removeItem(at: pendingTempDir) }
        let testPendingStore = PendingVoiceRecordingStore(directoryURL: pendingTempDir)
        let fakeSpeechPCM = [Float](repeating: 0.2, count: 16_000) // 1s

        // 29a. Auto-fallback when Mac mini ASR goes offline mid-dictation: transcribes preserved WAV via Apple Speech and deletes temp file
        let fbSettings = VoiceSettings(defaults: defaults)
        fbSettings.engineMode = .customApi
        fbSettings.autoFallbackToSystem = true
        let offlineEngine = MockVoiceEngine(
            badge: "Custom API",
            stopError: VoiceASRTransportError(code: "voice_asr_host_offline", status: 503, message: "host offline"),
            partialToEmit: nil,
            capturedPCM: fakeSpeechPCM
        )
        var systemFallbackFileExistedDuringCall = false
        var systemFallbackFileURL: URL?
        let offlineFbCtrl = VoiceInputController(
            settings: fbSettings,
            pendingStore: testPendingStore,
            systemEngineFactory: { MockVoiceEngine(badge: "Sys") },
            customApiEngineFactory: { offlineEngine },
            permissionStatusProvider: { .success(()) },
            micPermissionRequester: { .success(()) },
            systemFileTranscribeHandler: { url, _, _ in
                systemFallbackFileExistedDuringCall = FileManager.default.fileExists(atPath: url.path)
                systemFallbackFileURL = url
                return "recovered via apple speech"
            }
        )
        offlineFbCtrl.isCustomApiConfigured = { true }
        await offlineFbCtrl.start()
        var fbResult = ""
        await offlineFbCtrl.stopAndCommitStreaming(onRawReady: { fbResult = $0 }, onPolished: { _, _ in })
        check(fbResult == "recovered via apple speech", "offline Custom API auto-falls back to Apple Speech on preserved WAV")
        check(systemFallbackFileExistedDuringCall, "preserved WAV existed on disk while Apple Speech transcribed it")
        check(offlineFbCtrl.pendingRecording == nil && offlineFbCtrl.fallbackNoticeVisible && offlineFbCtrl.fallbackNoticeKey == "voiceAsrHostOfflineFallback", "sets offline fallback notice and clears pendingRecording on auto-recovery")
        if let url = systemFallbackFileURL {
            check(!FileManager.default.fileExists(atPath: url.path), "temp WAV file deleted immediately after auto-fallback success")
        }

        // 29b. Preserved WAV kept on failure when auto-fallback is off -> one-tap Retry succeeds and deletes temp file
        let retrySettings = VoiceSettings(defaults: defaults)
        retrySettings.engineMode = .customApi
        retrySettings.autoFallbackToSystem = false
        let failingEngine = MockVoiceEngine(
            badge: "Custom API",
            stopError: VoiceASRTransportError(code: "voice_asr_timeout", status: 504, message: "timed out"),
            partialToEmit: nil,
            capturedPCM: fakeSpeechPCM
        )
        let retryCtrl = VoiceInputController(
            settings: retrySettings,
            pendingStore: testPendingStore,
            systemEngineFactory: { MockVoiceEngine(badge: "Sys") },
            customApiEngineFactory: { failingEngine },
            permissionStatusProvider: { .success(()) },
            micPermissionRequester: { .success(()) }
        )
        retryCtrl.isCustomApiConfigured = { true }
        retryCtrl.customApiTranscribeHandler = { data, _, _, _, _ in
            return data.count > 44 ? "retried hub transcript" : ""
        }
        await retryCtrl.start()
        _ = await retryCtrl.stopAndCommit()
        let savedPending = retryCtrl.pendingRecording
        check(savedPending != nil && retryCtrl.lastErrorKind == .timeout, "preserves recording and classifies timeout on failure")
        if let savedPending {
            check(FileManager.default.fileExists(atPath: savedPending.fileURL.path), "persisted WAV file exists on disk during error state")
            var retriedText = ""
            await retryCtrl.retryPendingRecording(onRawReady: { retriedText = $0 }, onPolished: { _, _ in })
            check(retriedText == "retried hub transcript" && retryCtrl.pendingRecording == nil && retryCtrl.state == .idle, "retryPendingRecording succeeds on preserved WAV")
            check(!FileManager.default.fileExists(atPath: savedPending.fileURL.path), "temp WAV file deleted immediately after retry success")
        }

        // 29c. Switch engine on preserved WAV transcribes via alternate engine and deletes temp file
        let switchEngineMock = MockVoiceEngine(
            badge: "Custom API",
            stopError: VoiceASRTransportError(code: "voice_asr_host_offline", status: 503, message: "offline"),
            partialToEmit: nil,
            capturedPCM: fakeSpeechPCM
        )
        let switchCtrl = VoiceInputController(
            settings: retrySettings,
            pendingStore: testPendingStore,
            systemEngineFactory: { MockVoiceEngine(badge: "Sys") },
            customApiEngineFactory: { switchEngineMock },
            permissionStatusProvider: { .success(()) },
            micPermissionRequester: { .success(()) },
            systemFileTranscribeHandler: { _, _, _ in "switched to apple speech" }
        )
        switchCtrl.isCustomApiConfigured = { true }
        await switchCtrl.start()
        _ = await switchCtrl.stopAndCommit()
        let switchPending = switchCtrl.pendingRecording
        check(switchPending != nil && switchCtrl.canSwitchEngineForPending && switchCtrl.targetSwitchEngineForPending == .system, "offers switch to system speech for failed customApi recording")
        var switchedText = ""
        await switchCtrl.switchEngineAndRetryPending(onRawReady: { switchedText = $0 }, onPolished: { _, _ in })
        check(switchedText == "switched to apple speech" && retrySettings.engineMode == .system && switchCtrl.pendingRecording == nil, "switchEngineAndRetryPending switches mode, transcribes saved WAV, and clears pending state")
        if let switchPending {
            check(!FileManager.default.fileExists(atPath: switchPending.fileURL.path), "temp WAV file deleted after switch-engine success")
        }

        // 29d. Discard deletes temp WAV file immediately and resets to idle
        retrySettings.engineMode = .customApi
        let discardEngineMock = MockVoiceEngine(
            badge: "Custom API",
            stopError: VoiceASRTransportError(code: "voice_asr_host_offline", status: 503, message: "offline"),
            partialToEmit: nil,
            capturedPCM: fakeSpeechPCM
        )
        let discardCtrl = VoiceInputController(
            settings: retrySettings,
            pendingStore: testPendingStore,
            systemEngineFactory: { MockVoiceEngine(badge: "Sys") },
            customApiEngineFactory: { discardEngineMock },
            permissionStatusProvider: { .success(()) },
            micPermissionRequester: { .success(()) }
        )
        discardCtrl.isCustomApiConfigured = { true }
        await discardCtrl.start()
        _ = await discardCtrl.stopAndCommit()
        let discardPending = discardCtrl.pendingRecording
        check(discardPending != nil, "preserves recording prior to discard")
        discardCtrl.discardPendingRecording()
        check(discardCtrl.pendingRecording == nil && discardCtrl.state == .idle, "discardPendingRecording clears state")
        if let discardPending {
            check(!FileManager.default.fileExists(atPath: discardPending.fileURL.path), "discardPendingRecording removes temp WAV file from disk")
        }

        print("Results: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }
}
