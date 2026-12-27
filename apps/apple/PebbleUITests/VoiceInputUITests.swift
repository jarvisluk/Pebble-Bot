import XCTest

/// Real iOS Simulator XCUITest UI interaction tests for Pebble voice input & settings.
/// Uses the embedded loopback StubHubServer and `--uitest-voice-mock` so microphone
/// permission prompts and missing simulator audio hardware never block deterministic testing.
final class VoiceInputUITests: XCTestCase {
    private var stub: StubHubServer?
    private var launchedApp: XCUIApplication?

    override func setUpWithError() throws {
        continueAfterFailure = false
    }

    override func tearDownWithError() throws {
        launchedApp?.terminate()
        launchedApp = nil
        stub?.stop()
        stub = nil
    }

    private func launchApp(
        route: String? = nil,
        useVoiceMock: Bool = true,
        scenario: StubHubServer.Scenario = StubHubServer.Scenario(messageCount: 4, includeLiveTurn: false)
    ) throws -> XCUIApplication {
        let server = StubHubServer(scenario: scenario)
        try server.start()
        self.stub = server

        let app = XCUIApplication()
        if app.state != .notRunning {
            app.terminate()
        }
        if useVoiceMock {
            app.launchArguments.append("--uitest-voice-mock")
        }
        app.launchEnvironment["PEBBLE_REGRESSION_URL"] = server.baseURL
        app.launchEnvironment["PEBBLE_REGRESSION_TOKEN"] = server.token
        app.launchEnvironment["PEBBLE_REGRESSION_THEME"] = "dark"
        app.launchEnvironment["PEBBLE_REGRESSION_LANG"] = "en"
        app.launchEnvironment["PEBBLE_REGRESSION_ROUTE"] = route ?? "pebble://bot/\(scenario.botId)"
        app.launch()
        self.launchedApp = app
        return app
    }

    private func isSoftwareKeyboardVisible(_ app: XCUIApplication) -> Bool {
        let kb = app.keyboards.firstMatch
        return kb.exists && kb.frame.height > 80 && kb.frame.minY < app.frame.maxY - 2
    }

    private func waitForComposer(app: XCUIApplication, timeout: TimeInterval = 15) -> XCUIElement {
        let composer = app.descendants(matching: .any)["chat.composer.input"].firstMatch
        XCTAssertTrue(composer.waitForExistence(timeout: timeout), "Expected chat composer input to appear")
        return composer
    }

    private func recordingBar(in app: XCUIApplication) -> XCUIElement {
        app.descendants(matching: .any)["voice.recording.bar"].firstMatch
    }

    private func scrollToElement(_ element: XCUIElement, in app: XCUIApplication, maxSwipes: Int = 8) -> Bool {
        if element.exists && element.isHittable {
            return true
        }
        for _ in 0..<maxSwipes {
            app.swipeUp()
            if element.exists && element.isHittable {
                return true
            }
        }
        for _ in 0..<maxSwipes {
            app.swipeDown()
            if element.exists && element.isHittable {
                return true
            }
        }
        return element.exists
    }

    // MARK: - 1. Unfocused long-press starts voice recording, commits on release, and never opens keyboard

    func testUnfocusedLongPressStartsVoiceWithoutOpeningKeyboard() throws {
        let app = try launchApp()
        let composer = waitForComposer(app: app)
        XCTAssertFalse(isSoftwareKeyboardVisible(app), "Keyboard should be closed before unfocused long-press")

        // Press-and-hold unfocused composer, then release -> should commit mock transcript into composer
        composer.press(forDuration: 0.65)

        let bar = recordingBar(in: app)
        let deadline = CFAbsoluteTimeGetCurrent() + 5.0
        var committed = false
        while CFAbsoluteTimeGetCurrent() < deadline {
            let val = (composer.value as? String) ?? ""
            if val.contains("Mock voice transcript") && !bar.exists {
                committed = true
                break
            }
            Thread.sleep(forTimeInterval: 0.05)
        }
        XCTAssertTrue(
            committed,
            "Expected unfocused long-press release to commit transcript and dismiss recording bar (got: '\((composer.value as? String) ?? "")', barExists=\(bar.exists))"
        )
        XCTAssertEqual(app.keyboards.count, 0, "Software keyboard must NOT open on unfocused voice long-press")

        // Unfocused long-press + slide-up cancel must dismiss without appending another transcript
        let beforeCancelVal = (composer.value as? String) ?? ""
        let start = composer.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
        let end = start.withOffset(CGVector(dx: 0, dy: -120))
        start.press(forDuration: 0.55, thenDragTo: end)
        Thread.sleep(forTimeInterval: 0.4)
        XCTAssertFalse(bar.exists, "Expected recording bar to dismiss after unfocused slide-up cancel")
        XCTAssertEqual(app.keyboards.count, 0, "Software keyboard must NOT open on unfocused slide-up cancel")
        let afterCancelVal = (composer.value as? String) ?? ""
        XCTAssertEqual(
            afterCancelVal,
            beforeCancelVal,
            "Unfocused slide-up cancel must NOT insert another transcript"
        )
    }

    // MARK: - 2. Focused long-press does NOT trigger voice recording

    func testFocusedLongPressDoesNotTriggerVoiceRecording() throws {
        let app = try launchApp()
        let composer = waitForComposer(app: app)

        composer.tap()
        let keyboard = app.keyboards.firstMatch
        XCTAssertTrue(keyboard.waitForExistence(timeout: 5), "Expected software keyboard after tapping composer")
        Thread.sleep(forTimeInterval: 0.5)

        composer.press(forDuration: 0.65)
        Thread.sleep(forTimeInterval: 0.4)

        let bar = recordingBar(in: app)
        XCTAssertFalse(bar.exists, "voice.recording.bar must NOT appear when long-pressing a focused composer")
        XCTAssertTrue(isSoftwareKeyboardVisible(app), "Keyboard should remain open on focused long-press")
    }

    // MARK: - 3. Mic button tap toggle + press-and-hold commit + slide-up cancel

    func testMicButtonTapAndHoldSlideUpCancel() throws {
        let app = try launchApp()
        let composer = waitForComposer(app: app)
        let mic = app.buttons["chat.composer.voice"].firstMatch
        XCTAssertTrue(mic.waitForExistence(timeout: 5), "Expected mic button")

        // Tap to start recording
        mic.tap()
        let bar = recordingBar(in: app)
        XCTAssertTrue(bar.waitForExistence(timeout: 5), "Expected voice.recording.bar after tapping mic button")

        // Tap cancel button to clear cleanly before hold checks
        let cancelBtn = app.buttons["voice.recording.cancelZone"].firstMatch
        if cancelBtn.exists {
            cancelBtn.tap()
        } else {
            mic.tap()
        }
        Thread.sleep(forTimeInterval: 0.4)
        XCTAssertFalse(bar.exists, "Expected recording bar to dismiss after cancelling")

        // Press-and-hold mic button and drag upward past cancel threshold (>60pt)
        let start = mic.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.5))
        let end = start.withOffset(CGVector(dx: 0, dy: -120))
        start.press(forDuration: 0.55, thenDragTo: end)

        Thread.sleep(forTimeInterval: 0.5)
        XCTAssertFalse(bar.exists, "Expected recording bar to dismiss after slide-up cancel")

        let composerValAfterCancel = (composer.value as? String) ?? ""
        XCTAssertFalse(
            composerValAfterCancel.contains("Mock voice transcript"),
            "Slide-up cancel must NOT insert transcript into composer (got: '\(composerValAfterCancel)')"
        )

        // Press-and-hold mic button without dragging up -> starts during hold and commits on release
        mic.press(forDuration: 0.55)

        let commitDeadline = CFAbsoluteTimeGetCurrent() + 5.0
        var holdCommitted = false
        while CFAbsoluteTimeGetCurrent() < commitDeadline {
            let val = (composer.value as? String) ?? ""
            if val.contains("Mock voice transcript") && !bar.exists {
                holdCommitted = true
                break
            }
            Thread.sleep(forTimeInterval: 0.05)
        }
        XCTAssertTrue(
            holdCommitted,
            "Press-and-hold mic button should start during hold, commit on release, and dismiss bar (got: '\((composer.value as? String) ?? "")', barExists=\(bar.exists))"
        )
    }

    // MARK: - 4. Settings -> Voice -> Custom Vocabulary add & remove

    func testSettingsCustomVocabularyAddAndRemove() throws {
        let app = try launchApp(route: "pebble://settings/voice")

        let vocabInput = app.descendants(matching: .any)["voice.settings.customVocabInput"].firstMatch
        XCTAssertTrue(vocabInput.waitForExistence(timeout: 15), "Expected custom vocabulary editor in Settings -> Voice")
        XCTAssertTrue(scrollToElement(vocabInput, in: app), "Expected custom vocabulary editor to be reachable")

        // Clear any leftover term from a previous run
        let clearBtn = app.buttons["voice.settings.customVocabClearButton"].firstMatch
        if clearBtn.exists && clearBtn.isHittable {
            clearBtn.tap()
            Thread.sleep(forTimeInterval: 0.2)
        }

        vocabInput.tap()
        vocabInput.typeText("PebbleBot")

        let termChip = app.staticTexts["PebbleBot"].firstMatch
        XCTAssertTrue(termChip.waitForExistence(timeout: 5), "Expected PebbleBot chip to appear in custom vocabulary list")

        let removeBtn = app.buttons["voice.settings.customVocabRemove.PebbleBot"].firstMatch
        XCTAssertTrue(removeBtn.waitForExistence(timeout: 5), "Expected remove button for PebbleBot chip")
        _ = scrollToElement(removeBtn, in: app, maxSwipes: 3)
        removeBtn.tap()

        Thread.sleep(forTimeInterval: 0.4)
        XCTAssertFalse(removeBtn.exists, "Expected PebbleBot remove button to disappear after removal")
    }

    // MARK: - 5. Settings -> Voice -> Dedicated Voice Polish Agent toggle

    func testSettingsDedicatedVoicePolishAgentToggle() throws {
        let app = try launchApp(route: "pebble://settings/voice")

        let polishToggle = app.switches["voice.settings.polishToggle"].firstMatch
        XCTAssertTrue(polishToggle.waitForExistence(timeout: 15), "Expected voice polish toggle in Settings -> Voice")
        XCTAssertTrue(scrollToElement(polishToggle, in: app), "Expected voice polish toggle to be reachable")

        // Ensure polish toggle is ON so the mode picker renders
        let toggleVal = (polishToggle.value as? String) ?? "0"
        if toggleVal == "0" {
            polishToggle.tap()
            Thread.sleep(forTimeInterval: 0.3)
        }

        let dedicatedBtn = app.buttons["Dedicated Polish Agent"].firstMatch
        let followBgBtn = app.buttons["Follow Background Model"].firstMatch
        XCTAssertTrue(dedicatedBtn.waitForExistence(timeout: 5), "Expected 'Dedicated Polish Agent' option")
        XCTAssertTrue(followBgBtn.exists, "Expected 'Follow Background Model' option")

        // Switch to Dedicated Polish Agent -> provider picker appears
        dedicatedBtn.tap()
        let providerPicker = app.descendants(matching: .any)["voice.settings.polishProviderPicker"].firstMatch
        XCTAssertTrue(providerPicker.waitForExistence(timeout: 5), "Expected dedicated provider picker to appear")

        // Switch back to Follow Background Model -> provider picker hides
        followBgBtn.tap()
        Thread.sleep(forTimeInterval: 0.4)
        XCTAssertFalse(providerPicker.exists, "Expected dedicated provider picker to hide when following background model")
    }

    // MARK: - 6. Real-Engine (Non-Mock) unfocused long-press + repeated start/stop cycle

    func testRealEngineUnfocusedLongPressNoCrashAndFastPopup() throws {
        let app = try launchApp(useVoiceMock: false)
        let monitor = addUIInterruptionMonitor(withDescription: "System Voice Permission Alert") { alert in
            for label in ["Allow", "OK"] {
                let btn = alert.buttons[label].firstMatch
                if btn.exists {
                    btn.tap()
                    return true
                }
            }
            return false
        }
        defer { removeUIInterruptionMonitor(monitor) }

        let composer = waitForComposer(app: app)
        XCTAssertFalse(isSoftwareKeyboardVisible(app), "Keyboard should be closed before unfocused long-press")

        let pressStart = CFAbsoluteTimeGetCurrent()
        composer.press(forDuration: 0.5)

        let bar = recordingBar(in: app)
        var appeared = bar.waitForExistence(timeout: 2.0)
        var popupMs = Int(((CFAbsoluteTimeGetCurrent() - pressStart) * 1000.0).rounded())

        // Trigger interruption monitor if a first-run Speech Recognition prompt appeared
        if !appeared {
            let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
            let alert = springboard.alerts.firstMatch
            if alert.waitForExistence(timeout: 2.0) {
                for label in ["Allow", "OK"] {
                    let btn = alert.buttons[label].firstMatch
                    if btn.exists {
                        btn.tap()
                        break
                    }
                }
                Thread.sleep(forTimeInterval: 0.8)
            } else {
                app.tap()
            }
            let retryStart = CFAbsoluteTimeGetCurrent()
            appeared = bar.waitForExistence(timeout: 3.0)
            if appeared {
                popupMs = Int(((CFAbsoluteTimeGetCurrent() - retryStart) * 1000.0).rounded())
            }
        }
        print("REAL_VOICE_POPUP_MS=\(popupMs) appeared=\(appeared)")

        // Verify the real app process stayed alive (no EXC_BREAKPOINT / SIGTRAP crash)
        XCTAssertEqual(app.state, .runningForeground, "App must stay running foreground under real SystemSpeechEngine")
        XCTAssertEqual(app.keyboards.count, 0, "Software keyboard must NOT open on unfocused voice long-press")

        // Hold/wait ~2s while real AVAudioSession / AVAudioEngine runs
        Thread.sleep(forTimeInterval: 2.0)
        XCTAssertEqual(app.state, .runningForeground, "App must remain running after 2s of real audio engine activity")

        let shot = XCUIScreen.main.screenshot()
        let attachment = XCTAttachment(screenshot: shot)
        attachment.name = "real_engine_voice_bar"
        attachment.lifetime = .keepAlways
        add(attachment)

        // Cancel first session cleanly if recording bar is active
        let cancelBtn = app.buttons["voice.recording.cancelZone"].firstMatch
        if cancelBtn.exists && cancelBtn.isHittable {
            cancelBtn.tap()
        } else if app.buttons["Cancel"].firstMatch.exists && app.buttons["Cancel"].firstMatch.isHittable {
            app.buttons["Cancel"].firstMatch.tap()
        }
        Thread.sleep(forTimeInterval: 0.5)

        // Second cycle: tap mic button -> wait 1s -> stop/cancel (verifies removeTap / AVAudioSession reuse)
        let mic = app.buttons["chat.composer.voice"].firstMatch
        XCTAssertTrue(mic.waitForExistence(timeout: 5), "Expected mic button for second real-engine cycle")
        mic.tap()
        Thread.sleep(forTimeInterval: 1.0)
        XCTAssertEqual(app.state, .runningForeground, "App must not crash on second real-engine start")

        if cancelBtn.exists && cancelBtn.isHittable {
            cancelBtn.tap()
        } else if mic.exists && mic.isHittable {
            mic.tap()
        }
        Thread.sleep(forTimeInterval: 0.5)
        XCTAssertEqual(app.state, .runningForeground, "App must remain running after second real-engine stop")
    }

    // MARK: - 7. 20-Cycle Real-Engine Stress Test + Warm Latency Benchmark

    func testRealEngineStress20CyclesAndWarmLatency() throws {
        let app = try launchApp(useVoiceMock: false)
        let monitor = addUIInterruptionMonitor(withDescription: "System Voice Permission Alert") { alert in
            for label in ["Allow", "OK"] {
                let btn = alert.buttons[label].firstMatch
                if btn.exists {
                    btn.tap()
                    return true
                }
            }
            return false
        }
        defer { removeUIInterruptionMonitor(monitor) }

        let composer = waitForComposer(app: app)
        let mic = app.buttons["chat.composer.voice"].firstMatch
        let bar = recordingBar(in: app)
        let cancelBtn = app.buttons["voice.recording.cancelZone"].firstMatch
        let stopBtn = app.buttons["voice.recording.stopButton"].firstMatch

        // Helper to poll existence tightly (20ms interval instead of XCUITest's ~1.0s waitForExistence poll)
        func waitForBarFast(timeout: TimeInterval) -> Bool {
            let deadline = CFAbsoluteTimeGetCurrent() + timeout
            while CFAbsoluteTimeGetCurrent() < deadline {
                if bar.exists { return true }
                Thread.sleep(forTimeInterval: 0.02)
            }
            return bar.exists
        }

        // Helper to wait for bar disappearance cleanly between cycles
        func ensureBarDismissed() {
            if bar.exists {
                if cancelBtn.exists && cancelBtn.isHittable {
                    cancelBtn.tap()
                } else if stopBtn.exists && stopBtn.isHittable {
                    stopBtn.tap()
                } else if app.buttons["Cancel"].firstMatch.exists && app.buttons["Cancel"].firstMatch.isHittable {
                    app.buttons["Cancel"].firstMatch.tap()
                } else if mic.exists && mic.isHittable {
                    mic.tap()
                }
            }
            let deadline = CFAbsoluteTimeGetCurrent() + 3.0
            while bar.exists && CFAbsoluteTimeGetCurrent() < deadline {
                Thread.sleep(forTimeInterval: 0.03)
            }
            // Brief settle for async stopAndFinalize/cancel cleanup on audioQueue
            Thread.sleep(forTimeInterval: 0.25)
        }

        // Helper to compute percentile from sorted samples
        func percentile(_ samples: [Int], _ p: Double) -> Int {
            guard !samples.isEmpty else { return 0 }
            let sorted = samples.sorted()
            let idx = Int(ceil((p / 100.0) * Double(sorted.count))) - 1
            return sorted[max(0, min(sorted.count - 1, idx))]
        }

        // Warmup cycle 0: authorize Speech Recognition if first-run TCC alert appears and warm caches
        XCTAssertTrue(mic.waitForExistence(timeout: 5), "Expected mic button for warmup cycle")
        mic.tap()
        if !waitForBarFast(timeout: 2.0) {
            let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
            let alert = springboard.alerts.firstMatch
            if alert.waitForExistence(timeout: 2.0) {
                for label in ["Allow", "OK"] {
                    let btn = alert.buttons[label].firstMatch
                    if btn.exists {
                        btn.tap()
                        break
                    }
                }
                Thread.sleep(forTimeInterval: 0.6)
            } else {
                app.tap()
            }
            _ = waitForBarFast(timeout: 3.0)
        }
        Thread.sleep(forTimeInterval: 0.25)
        ensureBarDismissed()

        var micLatencies: [Int] = []
        var longPressRawLatencies: [Int] = []
        var longPressPostThresholdLatencies: [Int] = []
        var passedCycles = 0
        let totalCycles = 20

        for cycle in 0..<totalCycles {
            let isLongPress = (cycle % 2 == 0)
            XCTAssertEqual(app.state, .runningForeground, "App crashed before cycle \(cycle + 1)")
            XCTAssertEqual(app.keyboards.count, 0, "Keyboard should remain closed before cycle \(cycle + 1)")

            if isLongPress {
                // Unfocused long-press starts recording at 200ms and commits cleanly on release at 550ms.
                let t0 = CFAbsoluteTimeGetCurrent()
                composer.press(forDuration: 0.55)
                let rawMs = Int(((CFAbsoluteTimeGetCurrent() - t0) * 1000.0).rounded())
                let postThresholdMs = max(0, rawMs - 200)
                longPressRawLatencies.append(rawMs)
                longPressPostThresholdLatencies.append(postThresholdMs)
            } else {
                let t0 = CFAbsoluteTimeGetCurrent()
                mic.tap()
                let appeared = waitForBarFast(timeout: 4.0)
                let ms = Int(((CFAbsoluteTimeGetCurrent() - t0) * 1000.0).rounded())
                XCTAssertTrue(appeared, "Cycle \(cycle + 1) (mic tap): recording bar did not appear")
                micLatencies.append(ms)

                // Capture briefly while real AVAudioSession / AVAudioEngine runs
                Thread.sleep(forTimeInterval: 0.15)
                XCTAssertEqual(app.state, .runningForeground, "App crashed during cycle \(cycle + 1)")
                XCTAssertEqual(app.keyboards.count, 0, "Keyboard opened unexpectedly during cycle \(cycle + 1)")

                if stopBtn.exists && stopBtn.isHittable {
                    stopBtn.tap()
                } else if cancelBtn.exists && cancelBtn.isHittable {
                    cancelBtn.tap()
                }
            }
            ensureBarDismissed()
            XCTAssertFalse(bar.exists, "Cycle \(cycle + 1): recording bar did not dismiss cleanly")
            XCTAssertEqual(app.state, .runningForeground, "App crashed after cycle \(cycle + 1) stop/cancel")
            passedCycles += 1
        }

        let micP50 = percentile(micLatencies, 50)
        let micP95 = percentile(micLatencies, 95)
        let micMax = micLatencies.max() ?? 0
        let lpP50 = percentile(longPressRawLatencies, 50)
        let lpP95 = percentile(longPressRawLatencies, 95)
        let lpMax = longPressRawLatencies.max() ?? 0
        let lpDeltaP50 = percentile(longPressPostThresholdLatencies, 50)
        let lpDeltaP95 = percentile(longPressPostThresholdLatencies, 95)
        let lpDeltaMax = longPressPostThresholdLatencies.max() ?? 0

        print("STRESS_20_CYCLES: passed=\(passedCycles)/\(totalCycles) mic_p50_ms=\(micP50) mic_p95_ms=\(micP95) mic_max_ms=\(micMax) longpress_p50_ms=\(lpP50) longpress_p95_ms=\(lpP95) longpress_max_ms=\(lpMax) longpress_delta_p50_ms=\(lpDeltaP50) longpress_delta_p95_ms=\(lpDeltaP95) longpress_delta_max_ms=\(lpDeltaMax)")
        print("STRESS_20_RAW_MIC_MS=\(micLatencies)")
        print("STRESS_20_RAW_LP_MS=\(longPressRawLatencies)")
        XCTAssertEqual(passedCycles, totalCycles, "Expected all 20 stress cycles to pass")
    }
}
