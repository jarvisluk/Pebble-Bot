import XCTest

/// Real iOS / iPadOS Simulator Animation Frame Rate & Hitch Performance Suite.
///
/// Captures true `CADisplayLink` vsync intervals from the running Pebble app via
/// `StreamTelemetryProbe` (`PEBBLE_STREAMLAB_TELEMETRY_FILE`) sliced precisely to each
/// user interaction window, computing FPS, worst 0.5s window FPS, P50/P95/P99/Max frame time,
/// dropped frame %, and Apple Hitch Time Ratio (ms/s).
///
/// Modes (`PEBBLE_PERF_ASSERT_MODE`):
/// - `baseline` (default): verifies functional completion + telemetry integrity and prints/attaches
///   baseline FPS/Hitch metrics for all 12 scenarios, flagging any scenario below threshold.
/// - `strict`: fails tests whenever any scenario violates FPS / P95 / Hitch ms/s thresholds.
final class PebbleAnimationHitchUITests: XCTestCase {
    private var stub: StubHubServer?
    private var launchedApp: XCUIApplication?
    private var telemetryPath: String = ""

    override func setUpWithError() throws {
        continueAfterFailure = false
    }

    override func tearDownWithError() throws {
        launchedApp?.terminate()
        launchedApp = nil
        stub?.stop()
        stub = nil
        if !telemetryPath.isEmpty {
            try? FileManager.default.removeItem(atPath: telemetryPath)
            telemetryPath = ""
        }
    }

    // MARK: - Launch & Measurement Helpers

    private func launchPerfApp(
        scenario: StubHubServer.Scenario,
        scenarioId: String,
        enableVoiceStub: Bool = false
    ) throws -> XCUIApplication {
        let server = StubHubServer(scenario: scenario)
        try server.start()
        self.stub = server

        let path = "/tmp/pebble-uitest-hitch-\(scenarioId)-\(UUID().uuidString).jsonl"
        try? FileManager.default.removeItem(atPath: path)
        self.telemetryPath = path

        let app = XCUIApplication()
        if app.state != .notRunning {
            app.terminate()
        }
        app.launchEnvironment["PEBBLE_REGRESSION_URL"] = server.baseURL
        app.launchEnvironment["PEBBLE_REGRESSION_TOKEN"] = server.token
        app.launchEnvironment["PEBBLE_REGRESSION_THEME"] = "dark"
        app.launchEnvironment["PEBBLE_REGRESSION_LANG"] = "en"
        app.launchEnvironment["PEBBLE_REGRESSION_ROUTE"] = "pebble://bot/\(scenario.botId)"
        app.launchEnvironment["PEBBLE_STREAMLAB_TELEMETRY_FILE"] = path
        app.launchEnvironment["PEBBLE_STREAMLAB_SCENARIO"] = scenarioId
        app.launchEnvironment["PEBBLE_STREAMLAB_RUN_ID"] = UUID().uuidString
        if enableVoiceStub {
            app.launchEnvironment["PEBBLE_UITEST_VOICE_STUB"] = "1"
        }
        app.launch()
        self.launchedApp = app
        return app
    }

    private func dismissSystemAlertsIfPresent() {
        let springboard = XCUIApplication(bundleIdentifier: "com.apple.springboard")
        let allowBtn = springboard.alerts.buttons["Allow"].firstMatch
        if allowBtn.exists && allowBtn.isHittable {
            allowBtn.tap()
            Thread.sleep(forTimeInterval: 0.3)
            return
        }
        let dontAllowBtn = springboard.alerts.buttons["Don’t Allow"].firstMatch
        if dontAllowBtn.exists && dontAllowBtn.isHittable {
            dontAllowBtn.tap()
            Thread.sleep(forTimeInterval: 0.3)
        }
    }

    private func waitForChatReady(
        app: XCUIApplication,
        botId: String = "ui-test-bot",
        tailMarker: String,
        timeout: TimeInterval = 22
    ) -> (composer: XCUIElement, tail: XCUIElement) {
        let composer = app.descendants(matching: .any)["chat.composer.input"].firstMatch
        func pollForComposer(limit: TimeInterval) -> Bool {
            let deadline = Date().addingTimeInterval(limit)
            while Date() < deadline && !composer.exists {
                dismissSystemAlertsIfPresent()
                let botRow = app.descendants(matching: .any)["bot.row.\(botId)"].firstMatch
                if botRow.exists && botRow.isHittable {
                    botRow.tap()
                    if composer.waitForExistence(timeout: 6) {
                        return true
                    }
                }
                if composer.waitForExistence(timeout: 1.5) {
                    return true
                }
            }
            return composer.exists
        }

        if !pollForComposer(limit: min(12, timeout)) {
            // Freshly booted Simulator first cold-launch can stall before loopback networking settles;
            // one clean relaunch recovers deterministically.
            app.terminate()
            Thread.sleep(forTimeInterval: 0.5)
            app.launch()
            _ = pollForComposer(limit: timeout)
        }
        XCTAssertTrue(composer.exists, "Expected chat composer input")
        let tail = app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", tailMarker)).firstMatch
        XCTAssertTrue(tail.waitForExistence(timeout: timeout), "Expected chat tail containing '\(tailMarker)'")
        Thread.sleep(forTimeInterval: 0.45)
        return (composer, tail)
    }

    private func composerTopY(app: XCUIApplication, fallback: XCUIElement) -> CGFloat {
        let composerBar = app.descendants(matching: .any)["chat.composer.bar"].firstMatch
        return (composerBar.exists ? composerBar.frame : fallback.frame).minY
    }

    private func waitForKeyboardOpen(app: XCUIApplication, timeout: TimeInterval = 5) {
        let kb = app.keyboards.firstMatch
        let ok = kb.waitForExistence(timeout: timeout)
        XCTAssertTrue(ok && kb.frame.height > 120, "Software keyboard did not appear (exists=\(ok), frame=\(kb.frame))")
    }

    private func waitForKeyboardDismissed(app: XCUIApplication, timeout: TimeInterval = 5) {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            let kb = app.keyboards.firstMatch
            if !kb.exists || kb.frame.height < 1 || kb.frame.minY >= app.frame.maxY - 2 {
                break
            }
            Thread.sleep(forTimeInterval: 0.05)
        }
        let kb = app.keyboards.firstMatch
        let stillVisible = kb.exists && kb.frame.height >= 1 && kb.frame.minY < app.frame.maxY - 2
        XCTAssertFalse(stillVisible, "Expected keyboard dismissed, but frame=\(kb.frame)")
    }

    /// Measures real `CADisplayLink` frame deltas & hitches across `action` + `settleSec`.
    private func measureHitchWindow(
        scenarioId: String,
        title: String,
        thresholds: HitchGateThresholds = .standard,
        settleSec: TimeInterval = 0.65,
        action: () -> Void
    ) -> InteractionHitchReport {
        // Brief idle settle before window opens so prior setup work does not pollute the window
        Thread.sleep(forTimeInterval: 0.25)
        let startEpochMs = Date().timeIntervalSince1970 * 1000.0
        action()
        if settleSec > 0 {
            Thread.sleep(forTimeInterval: settleSec)
        }
        let endEpochMs = Date().timeIntervalSince1970 * 1000.0
        let report = FrameHitchAnalyzer.analyze(
            telemetryFilePath: telemetryPath,
            scenarioId: scenarioId,
            scenarioTitle: title,
            startEpochMs: startEpochMs,
            endEpochMs: endEpochMs,
            thresholds: thresholds
        )
        recordAndAssertHitchReport(report)
        return report
    }

    // MARK: - 1. Keyboard Raise Animation

    func test01_KeyboardRaiseHitch() throws {
        let scenario = StubHubServer.Scenario(
            messageCount: 20,
            includeLiveTurn: true,
            richMarkdown: true,
            tailUserText: "Perf check 01: keyboard raise smoothness."
        )
        let app = try launchPerfApp(scenario: scenario, scenarioId: "PERF-01")
        let (composer, _) = waitForChatReady(app: app, tailMarker: "Perf check 01")

        _ = measureHitchWindow(
            scenarioId: "PERF-01",
            title: "Keyboard Raise (Tap Composer)",
            settleSec: 0.75
        ) {
            composer.tap()
            waitForKeyboardOpen(app: app)
        }
    }

    // MARK: - 2. Keyboard Tap Blank Space Dismiss (User-Reported Bug!)

    func test02_KeyboardTapBlankDismissHitch() throws {
        let scenario = StubHubServer.Scenario(
            messageCount: 20,
            includeLiveTurn: true,
            richMarkdown: true,
            tailUserText: "Perf check 02: tap blank area to dismiss keyboard."
        )
        let app = try launchPerfApp(scenario: scenario, scenarioId: "PERF-02")
        let (composer, _) = waitForChatReady(app: app, tailMarker: "Perf check 02")

        // Open keyboard BEFORE measurement window so we isolate the dismiss animation itself
        composer.tap()
        waitForKeyboardOpen(app: app)
        Thread.sleep(forTimeInterval: 0.6)

        let kbOpenComposerTop = composerTopY(app: app, fallback: composer)
        let blankTapY = max(150, kbOpenComposerTop - 65)

        _ = measureHitchWindow(
            scenarioId: "PERF-02",
            title: "Keyboard Dismiss (Tap Blank Area During Live Turn)",
            settleSec: 0.80
        ) {
            app.coordinate(withNormalizedOffset: .zero)
                .withOffset(CGVector(dx: 24, dy: blankTapY))
                .tap()
            waitForKeyboardDismissed(app: app)
        }
    }

    // MARK: - 3. Keyboard Interactive Scroll Dismiss

    func test03_KeyboardInteractiveScrollDismissHitch() throws {
        let scenario = StubHubServer.Scenario(
            messageCount: 22,
            includeLiveTurn: true,
            richMarkdown: true,
            tailUserText: "Perf check 03: interactive scroll drag keyboard dismiss."
        )
        let app = try launchPerfApp(scenario: scenario, scenarioId: "PERF-03")
        let (composer, _) = waitForChatReady(app: app, tailMarker: "Perf check 03")

        composer.tap()
        waitForKeyboardOpen(app: app)
        Thread.sleep(forTimeInterval: 0.6)

        let win = app.windows.firstMatch.frame
        let start = app.coordinate(withNormalizedOffset: .zero)
            .withOffset(CGVector(dx: win.width * 0.5, dy: win.height * 0.28))
        let end = app.coordinate(withNormalizedOffset: .zero)
            .withOffset(CGVector(dx: win.width * 0.5, dy: win.height * 0.85))

        _ = measureHitchWindow(
            scenarioId: "PERF-03",
            title: "Keyboard Dismiss (Interactive Scroll Drag)",
            settleSec: 0.75
        ) {
            start.press(forDuration: 0.05, thenDragTo: end)
            waitForKeyboardDismissed(app: app)
        }
    }

    // MARK: - 4. Sub-Agent / Task Card Appear, High-Freq Progress & Expand/Collapse (User-Reported Bug!)

    func test04_SubAgentCardAppearProgressAndToggleHitch() throws {
        let scenario = StubHubServer.Scenario(
            messageCount: 16,
            includeLiveTurn: true,
            richMarkdown: true,
            tailUserText: "Perf check 04: sub-agent cards appearing and refreshing."
        )
        let app = try launchPerfApp(scenario: scenario, scenarioId: "PERF-04")
        _ = waitForChatReady(app: app, tailMarker: "Perf check 04")
        guard let server = stub else { XCTFail("Missing stub server"); return }

        _ = measureHitchWindow(
            scenarioId: "PERF-04",
            title: "Sub-Agent Cards Appear, High-Freq Progress & Live Toggle",
            settleSec: 0.60
        ) {
            server.injectSubAgentBurst(taskCount: 3, progressTicks: 24, tickIntervalMs: 35)

            let subBotCard = app.descendants(matching: .any)["chat.subBotCard.task"].firstMatch
            XCTAssertTrue(subBotCard.waitForExistence(timeout: 6), "Expected sub-agent task card to render")

            // Toggle live turn card expand/collapse if present
            let liveCard = app.descendants(matching: .any)["chat.liveTurn.card"].firstMatch
            if liveCard.exists && liveCard.isHittable {
                liveCard.tap()
                Thread.sleep(forTimeInterval: 0.35)
                liveCard.tap()
                Thread.sleep(forTimeInterval: 0.30)
            }
        }
    }

    // MARK: - 5. Long Rich Markdown Thread Fast Inertial Up/Down Scroll

    func test05_LongRichMarkdownInertialScrollHitch() throws {
        let scenario = StubHubServer.Scenario(
            messageCount: 44,
            includeLiveTurn: false,
            richMarkdown: true,
            tailUserText: "Perf check 05: long rich markdown inertial fling scroll."
        )
        let app = try launchPerfApp(scenario: scenario, scenarioId: "PERF-05")
        _ = waitForChatReady(app: app, tailMarker: "Perf check 05")

        let win = app.windows.firstMatch.frame
        let midX = win.width * 0.5
        let upper = app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: midX, dy: win.height * 0.25))
        let lower = app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: midX, dy: win.height * 0.75))

        _ = measureHitchWindow(
            scenarioId: "PERF-05",
            title: "Long Rich Markdown Thread Inertial Up/Down Scroll (44 msgs)",
            settleSec: 0.70
        ) {
            // Fast upward flings (scrolling toward older history)
            for _ in 0..<3 {
                upper.press(forDuration: 0.02, thenDragTo: lower, withVelocity: .fast, thenHoldForDuration: 0)
                Thread.sleep(forTimeInterval: 0.45)
            }
            // Fast downward flings (scrolling back toward latest)
            for _ in 0..<3 {
                lower.press(forDuration: 0.02, thenDragTo: upper, withVelocity: .fast, thenHoldForDuration: 0)
                Thread.sleep(forTimeInterval: 0.45)
            }
        }
    }

    // MARK: - 6. High-Frequency Streaming Token Output + Auto-Follow Scroll

    func test06_StreamingHighFreqTokenAutoScrollHitch() throws {
        let scenario = StubHubServer.Scenario(
            messageCount: 18,
            includeLiveTurn: false,
            richMarkdown: true,
            tailUserText: "Perf check 06: high-frequency SSE token streaming."
        )
        let app = try launchPerfApp(scenario: scenario, scenarioId: "PERF-06")
        _ = waitForChatReady(app: app, tailMarker: "Perf check 06")
        guard let server = stub else { XCTFail("Missing stub server"); return }

        _ = measureHitchWindow(
            scenarioId: "PERF-06",
            title: "High-Freq Token Streaming + Auto-Follow Scroll",
            settleSec: 0.65
        ) {
            server.injectHighFreqTokenStream(chunkCount: 55, intervalMs: 25)
            let doneMarker = app.staticTexts.containing(
                NSPredicate(format: "label CONTAINS %@", "Streaming completion verified")
            ).firstMatch
            _ = doneMarker.waitForExistence(timeout: 6)
        }
    }

    // MARK: - 7. Bot Session Switching (Heavy History -> Another Bot -> Back)

    func test07_BotSessionSwitchHitch() throws {
        let scenario = StubHubServer.Scenario(
            botId: "ui-test-bot",
            botName: "Forge",
            messageCount: 36,
            includeLiveTurn: false,
            richMarkdown: true,
            tailUserText: "Perf check 07: Forge heavy history tail.",
            extraBots: [
                StubHubServer.ExtraBot(
                    botId: "ui-test-bot-b",
                    botName: "Atlas",
                    color: "#10b981",
                    messageCount: 32,
                    richMarkdown: true
                ),
            ]
        )
        let app = try launchPerfApp(scenario: scenario, scenarioId: "PERF-07")
        _ = waitForChatReady(app: app, tailMarker: "Perf check 07")

        _ = measureHitchWindow(
            scenarioId: "PERF-07",
            title: "Switch Bot Session (Heavy History <-> Heavy History)",
            settleSec: 0.65
        ) {
            // Navigate back to BotList on compact iPhone (or tap sidebar row directly on iPad)
            let targetRow = app.descendants(matching: .any)["bot.row.ui-test-bot-b"].firstMatch
            if !targetRow.exists {
                let backBtn = app.navigationBars.buttons.element(boundBy: 0)
                if backBtn.waitForExistence(timeout: 4) {
                    backBtn.tap()
                }
            }
            XCTAssertTrue(targetRow.waitForExistence(timeout: 6), "Expected secondary bot row ui-test-bot-b")
            targetRow.tap()

            let atlasTail = app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "Atlas")).firstMatch
            XCTAssertTrue(atlasTail.waitForExistence(timeout: 8), "Expected Atlas chat to load")
            Thread.sleep(forTimeInterval: 0.35)

            // Switch back to primary bot Forge
            let primaryRow = app.descendants(matching: .any)["bot.row.ui-test-bot"].firstMatch
            if !primaryRow.exists {
                let backBtn = app.navigationBars.buttons.element(boundBy: 0)
                if backBtn.waitForExistence(timeout: 4) {
                    backBtn.tap()
                }
            }
            XCTAssertTrue(primaryRow.waitForExistence(timeout: 6), "Expected primary bot row ui-test-bot")
            primaryRow.tap()
            let forgeComposer = app.descendants(matching: .any)["chat.composer.input"].firstMatch
            XCTAssertTrue(forgeComposer.waitForExistence(timeout: 8), "Expected Forge chat composer after switch back")
        }
    }

    // MARK: - 8. Sidebar / BotList & Settings + Settings Tab Switching

    func test08_SidebarAndSettingsTabSwitchHitch() throws {
        let scenario = StubHubServer.Scenario(
            messageCount: 16,
            includeLiveTurn: false,
            richMarkdown: true,
            tailUserText: "Perf check 08: settings navigation and tab switches."
        )
        let app = try launchPerfApp(scenario: scenario, scenarioId: "PERF-08")
        _ = waitForChatReady(app: app, tailMarker: "Perf check 08")

        _ = measureHitchWindow(
            scenarioId: "PERF-08",
            title: "Open BotList/Settings & Switch Settings Tabs",
            settleSec: 0.65
        ) {
            // Open Settings (from BotList on compact iPhone or sidebar footer on iPad)
            var settingsBtn = app.descendants(matching: .any)["botlist.toolbar.settings"].firstMatch
            if !settingsBtn.exists {
                let sidebarBtn = app.descendants(matching: .any)["sidebar.footer.settings"].firstMatch
                if sidebarBtn.exists {
                    settingsBtn = sidebarBtn
                } else {
                    let backBtn = app.navigationBars.buttons.element(boundBy: 0)
                    if backBtn.waitForExistence(timeout: 4) {
                        backBtn.tap()
                    }
                    settingsBtn = app.descendants(matching: .any)["botlist.toolbar.settings"].firstMatch
                }
            }
            XCTAssertTrue(settingsBtn.waitForExistence(timeout: 6), "Expected Settings button")
            settingsBtn.tap()
            Thread.sleep(forTimeInterval: 0.35)

            // Walk through multiple Settings tabs (General, Models, Memory, Bots)
            for tabTitle in ["General", "Models", "Memory", "Bots"] {
                let btn = app.buttons[tabTitle].firstMatch
                if btn.waitForExistence(timeout: 3) && btn.isHittable {
                    btn.tap()
                    Thread.sleep(forTimeInterval: 0.35)
                    // On compact iPhone, Settings tabs push a detail page — pop back to Settings list
                    let navBack = app.navigationBars.buttons.element(boundBy: 0)
                    if navBack.exists && navBack.isHittable && !app.buttons["General"].exists {
                        navBack.tap()
                        Thread.sleep(forTimeInterval: 0.25)
                    }
                }
            }
        }
    }

    // MARK: - 9. Send Message + Image Bubble Insertion + Fullscreen Image Lightbox Open/Close

    func test09_SendMessageWithImageAndLightboxHitch() throws {
        let scenario = StubHubServer.Scenario(
            messageCount: 14,
            includeLiveTurn: false,
            richMarkdown: false,
            includeImageMessage: true,
            imageName: "perf-chart.png",
            tailUserText: "Perf check 09: image bubble and lightbox preview."
        )
        let app = try launchPerfApp(scenario: scenario, scenarioId: "PERF-09")
        let (composer, _) = waitForChatReady(app: app, tailMarker: "Perf check 09")
        guard let server = stub else { XCTFail("Missing stub server"); return }

        _ = measureHitchWindow(
            scenarioId: "PERF-09",
            title: "Send Message + Image Bubble + Fullscreen Lightbox Open/Close",
            settleSec: 0.65
        ) {
            // 1. Send a new message
            composer.tap()
            waitForKeyboardOpen(app: app)
            composer.typeText("Show latest benchmark chart")
            let sendBtn = app.buttons["chat.composer.send"].firstMatch
            XCTAssertTrue(sendBtn.waitForExistence(timeout: 3), "Expected send button")
            sendBtn.tap()
            Thread.sleep(forTimeInterval: 0.3)

            // 2. Dismiss keyboard and inject assistant image bubble
            let kbOpenComposerTop = composerTopY(app: app, fallback: composer)
            app.coordinate(withNormalizedOffset: .zero)
                .withOffset(CGVector(dx: 24, dy: max(150, kbOpenComposerTop - 65)))
                .tap()
            waitForKeyboardDismissed(app: app)

            server.injectImageMessage(text: "Attached benchmark chart:", imageName: "perf-result.png")

            // 3. Tap image thumbnail to present fullscreen MediaPreviewSheet lightbox
            let imgBtn = app.buttons["perf-result.png"].firstMatch
            let fallbackImgBtn = app.buttons["perf-chart.png"].firstMatch
            let targetImg = imgBtn.waitForExistence(timeout: 5) ? imgBtn : fallbackImgBtn
            XCTAssertTrue(targetImg.waitForExistence(timeout: 5), "Expected image attachment thumbnail button")
            targetImg.tap()
            Thread.sleep(forTimeInterval: 0.55)

            // 4. Dismiss lightbox sheet
            let closeBtn = app.buttons["Close"].firstMatch
            if closeBtn.waitForExistence(timeout: 3) && closeBtn.isHittable {
                closeBtn.tap()
            } else {
                // Swipe down to dismiss native sheet
                let win = app.windows.firstMatch.frame
                let top = app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: win.width * 0.5, dy: win.height * 0.22))
                let bot = app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: win.width * 0.5, dy: win.height * 0.85))
                top.press(forDuration: 0.03, thenDragTo: bot)
            }
            Thread.sleep(forTimeInterval: 0.45)
        }
    }

    // MARK: - 10. Bottom Sheets Presentation & Dismissal (Model/Runtime Sheet + Create Bot Sheet)

    func test10_BottomSheetsPresentationAndDismissHitch() throws {
        let scenario = StubHubServer.Scenario(
            messageCount: 16,
            includeLiveTurn: false,
            richMarkdown: true,
            tailUserText: "Perf check 10: bottom sheet presentation and dismissal."
        )
        let app = try launchPerfApp(scenario: scenario, scenarioId: "PERF-10")
        _ = waitForChatReady(app: app, tailMarker: "Perf check 10")

        _ = measureHitchWindow(
            scenarioId: "PERF-10",
            title: "Bottom Sheets Open/Close (Model Picker + New Bot Sheet)",
            settleSec: 0.65
        ) {
            // 1. Open ChatSettingsSheet (Model / Runtime Picker) from composer
            let modelTrigger = app.descendants(matching: .any)["chat.composer.modelTrigger"].firstMatch
            XCTAssertTrue(modelTrigger.waitForExistence(timeout: 6), "Expected composer model trigger")
            modelTrigger.tap()

            let doneBtn = app.descendants(matching: .any)["chatSettings.done"].firstMatch
            XCTAssertTrue(doneBtn.waitForExistence(timeout: 6), "Expected ChatSettingsSheet done button")
            Thread.sleep(forTimeInterval: 0.40)

            // Dismiss ChatSettingsSheet
            let closeBtn = app.buttons["Close"].firstMatch
            if closeBtn.exists && closeBtn.isHittable {
                closeBtn.tap()
            } else {
                doneBtn.tap()
            }
            Thread.sleep(forTimeInterval: 0.45)

            // 2. Navigate to BotList & open New Bot sheet
            var newBotBtn = app.descendants(matching: .any)["botlist.toolbar.newbot"].firstMatch
            if !newBotBtn.exists {
                let sideNew = app.descendants(matching: .any)["sidebar.toolbar.newbot"].firstMatch
                if sideNew.exists {
                    newBotBtn = sideNew
                } else {
                    let backBtn = app.navigationBars.buttons.element(boundBy: 0)
                    if backBtn.waitForExistence(timeout: 4) {
                        backBtn.tap()
                    }
                    newBotBtn = app.descendants(matching: .any)["botlist.toolbar.newbot"].firstMatch
                }
            }
            if newBotBtn.waitForExistence(timeout: 5) && newBotBtn.isHittable {
                newBotBtn.tap()
                Thread.sleep(forTimeInterval: 0.45)
                let cancelBtn = app.buttons["Cancel"].firstMatch
                if cancelBtn.exists && cancelBtn.isHittable {
                    cancelBtn.tap()
                } else if app.buttons["Close"].firstMatch.exists {
                    app.buttons["Close"].firstMatch.tap()
                }
                Thread.sleep(forTimeInterval: 0.40)
            }
        }
    }

    // MARK: - 11. Long-Press Voice Input Overlay Appear & Dismiss (Zero-Mic Testable Stub)

    func test11_VoiceInputOverlayLongPressHitch() throws {
        let scenario = StubHubServer.Scenario(
            messageCount: 16,
            includeLiveTurn: false,
            richMarkdown: true,
            tailUserText: "Perf check 11: voice input overlay animation."
        )
        let app = try launchPerfApp(
            scenario: scenario,
            scenarioId: "PERF-11",
            enableVoiceStub: true
        )
        _ = waitForChatReady(app: app, tailMarker: "Perf check 11")

        let voiceBtn = app.descendants(matching: .any)["chat.composer.voice"].firstMatch
        XCTAssertTrue(voiceBtn.waitForExistence(timeout: 6), "Expected composer voice button")

        _ = measureHitchWindow(
            scenarioId: "PERF-11",
            title: "Voice Input Overlay Appear, Waveform Animate & Dismiss (Stub)",
            settleSec: 0.65
        ) {
            // Long-press voice button (~1.0s) to trigger VoiceRecordingBarView + animated waveform + partial text,
            // then release to commit & dismiss overlay.
            voiceBtn.press(forDuration: 1.0)
            Thread.sleep(forTimeInterval: 0.35)

            // Also test tap-to-start + explicit cancel button dismissal
            voiceBtn.tap()
            let stubBadge = app.staticTexts["Stub"].firstMatch
            _ = stubBadge.waitForExistence(timeout: 3)
            Thread.sleep(forTimeInterval: 0.55)
            let cancelBtn = app.buttons["Cancel"].firstMatch
            if cancelBtn.exists && cancelBtn.isHittable {
                cancelBtn.tap()
            } else {
                voiceBtn.tap()
            }
            Thread.sleep(forTimeInterval: 0.35)
        }
    }

    // MARK: - 12. Chat Search Bar Toggle, Query Hit Jump & Jump-To-Latest Pill

    func test12_ChatSearchAndJumpToLatestHitch() throws {
        let scenario = StubHubServer.Scenario(
            messageCount: 38,
            includeLiveTurn: false,
            richMarkdown: true,
            tailUserText: "Perf check 12: chat search and jump to latest pill."
        )
        let app = try launchPerfApp(scenario: scenario, scenarioId: "PERF-12")
        _ = waitForChatReady(app: app, tailMarker: "Perf check 12")

        let win = app.windows.firstMatch.frame
        let midX = win.width * 0.5
        let upper = app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: midX, dy: win.height * 0.25))
        let lower = app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: midX, dy: win.height * 0.78))

        _ = measureHitchWindow(
            scenarioId: "PERF-12",
            title: "Scroll Away -> Jump-To-Latest Pill & Chat Search Bar Toggle",
            settleSec: 0.65
        ) {
            // Scroll away from bottom to reveal chat.jumpToLatest pill
            upper.press(forDuration: 0.02, thenDragTo: lower, withVelocity: .fast, thenHoldForDuration: 0)
            Thread.sleep(forTimeInterval: 0.45)
            upper.press(forDuration: 0.02, thenDragTo: lower, withVelocity: .fast, thenHoldForDuration: 0)
            Thread.sleep(forTimeInterval: 0.45)

            let jumpBtn = app.descendants(matching: .any)["chat.jumpToLatest"].firstMatch
            if jumpBtn.waitForExistence(timeout: 3) && jumpBtn.isHittable {
                jumpBtn.tap()
                Thread.sleep(forTimeInterval: 0.45)
            }

            // Open search bar (directly via toolbar search button or overflow menu on compact)
            let searchBtn = app.descendants(matching: .any)["chat.toolbar.search"].firstMatch
            if searchBtn.exists && searchBtn.isHittable {
                searchBtn.tap()
                let searchBar = app.descendants(matching: .any)["chat.search.bar"].firstMatch
                _ = searchBar.waitForExistence(timeout: 3)
                Thread.sleep(forTimeInterval: 0.35)
                let closeSearch = app.descendants(matching: .any)["chat.search.close"].firstMatch
                if closeSearch.exists && closeSearch.isHittable {
                    closeSearch.tap()
                }
            }
        }
    }
}
