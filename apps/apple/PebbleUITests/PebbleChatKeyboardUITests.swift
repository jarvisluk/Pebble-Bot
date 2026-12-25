import XCTest

/// Real iOS / iPadOS Simulator UI interaction tests for Pebble chat keyboard dismissal & bottom anchoring.
/// Verifies that after focusing the composer (raising the software keyboard), sending or scrolling while the
/// keyboard is open, and dismissing the keyboard (tap blank space or interactive scroll drag), the chat
/// message thread stays visible above the composer when the keyboard is open AND settles cleanly directly
/// above the composer when the keyboard closes (zero keyboard-height floating void).
final class PebbleChatKeyboardUITests: XCTestCase {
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

    private func launchChatApp(scenario: StubHubServer.Scenario) throws -> XCUIApplication {
        let server = StubHubServer(scenario: scenario)
        try server.start()
        self.stub = server

        let app = XCUIApplication()
        if app.state != .notRunning {
            app.terminate()
        }
        app.launchEnvironment["PEBBLE_REGRESSION_URL"] = server.baseURL
        app.launchEnvironment["PEBBLE_REGRESSION_TOKEN"] = server.token
        app.launchEnvironment["PEBBLE_REGRESSION_THEME"] = "dark"
        app.launchEnvironment["PEBBLE_REGRESSION_LANG"] = "en"
        app.launchEnvironment["PEBBLE_REGRESSION_ROUTE"] = "pebble://bot/\(scenario.botId)"
        app.launch()
        self.launchedApp = app
        return app
    }

    /// Locates the composer input element and the bottom-most rendered content element inside the thread.
    private func waitForChatReady(
        app: XCUIApplication,
        tailMarker: String,
        timeout: TimeInterval = 15
    ) -> (composer: XCUIElement, tail: XCUIElement) {
        let composer = app.descendants(matching: .any)["chat.composer.input"].firstMatch
        XCTAssertTrue(composer.waitForExistence(timeout: timeout), "Expected chat composer input to appear")

        let tail = app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", tailMarker)).firstMatch
        XCTAssertTrue(tail.waitForExistence(timeout: timeout), "Expected tail chat element containing '\(tailMarker)' to appear")
        return (composer, tail)
    }

    private func composerTopY(app: XCUIApplication, fallback: XCUIElement) -> CGFloat {
        let composerBar = app.descendants(matching: .any)["chat.composer.bar"].firstMatch
        return (composerBar.exists ? composerBar.frame : fallback.frame).minY
    }

    /// Raises the software keyboard by tapping the composer input and verifies the keyboard appears on screen.
    private func focusComposerAndVerifyKeyboard(app: XCUIApplication, composer: XCUIElement) -> CGFloat {
        composer.tap()
        let keyboard = app.keyboards.firstMatch
        let appeared = keyboard.waitForExistence(timeout: 5)
        XCTAssertTrue(
            appeared && keyboard.frame.height > 120,
            "Software keyboard must appear when tapping composer (got exists=\(appeared), frame=\(keyboard.frame)). Ensure Simulator 'Connect Hardware Keyboard' is OFF."
        )
        Thread.sleep(forTimeInterval: 0.7)
        return keyboard.frame.height
    }

    private func waitForKeyboardDismissed(app: XCUIApplication, timeout: TimeInterval = 5) {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            let kb = app.keyboards.firstMatch
            if !kb.exists || kb.frame.height < 1 || kb.frame.minY >= app.frame.maxY - 2 {
                break
            }
            Thread.sleep(forTimeInterval: 0.1)
        }
        Thread.sleep(forTimeInterval: 0.8)
        let kb = app.keyboards.firstMatch
        let stillVisible = kb.exists && kb.frame.height >= 1 && kb.frame.minY < app.frame.maxY - 2
        XCTAssertFalse(stillVisible, "Expected software keyboard to be dismissed, but keyboard frame is \(kb.frame)")
    }

    private func attachScreenshot(name: String) {
        let shot = XCUIScreen.main.screenshot()
        let attachment = XCTAttachment(screenshot: shot)
        attachment.name = name
        attachment.lifetime = .keepAlways
        add(attachment)
    }

    /// Exact reproduction of user-reported screenshot bug:
    /// 1. Open chat at bottom, focus composer -> software keyboard opens -> tail content stays visible above composer (not covered behind keyboard).
    /// 2. Type and send a message while keyboard is open -> bot enters live thinking state right above the raised composer.
    /// 3. Tap blank area in chat thread to dismiss keyboard -> composer drops back to bottom AND thread settles right above composer (no keyboard-height black void).
    func testSendMessageThenDismissKeyboardStaysAnchored() throws {
        let scenario = StubHubServer.Scenario(
            messageCount: 14,
            includeLiveTurn: false,
            liveThinkingText: "Initial performance testing missed cross-platform validation vectors, verifying keyboard dismissal.",
            tailUserText: "Previous turn before sending a new message."
        )
        let app = try launchChatApp(scenario: scenario)
        let (composer, _) = waitForChatReady(app: app, tailMarker: "Previous turn before sending")

        Thread.sleep(forTimeInterval: 0.5)
        let baselineComposerTop = composerTopY(app: app, fallback: composer)
        let kbHeight = focusComposerAndVerifyKeyboard(app: app, composer: composer)

        let sentMarker = "Keyboard send anchor check"
        composer.typeText(sentMarker)
        let sendBtn = app.buttons["chat.composer.send"].firstMatch
        XCTAssertTrue(sendBtn.waitForExistence(timeout: 3), "Expected send button")
        sendBtn.tap()

        let sentBubble = app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", sentMarker)).firstMatch
        XCTAssertTrue(sentBubble.waitForExistence(timeout: 8), "Expected sent message bubble to render")
        let liveThinking = app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "Initial performance testing")).firstMatch
        _ = liveThinking.waitForExistence(timeout: 4)
        Thread.sleep(forTimeInterval: 0.7)
        attachScreenshot(name: "07a_after_send_kb_open")

        let kbOpenComposerTop = composerTopY(app: app, fallback: composer)
        let blankTapY = max(150, kbOpenComposerTop - 70)
        app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: 24, dy: blankTapY)).tap()

        waitForKeyboardDismissed(app: app)
        attachScreenshot(name: "07b_send_then_dismiss")

        let afterComposerTop = composerTopY(app: app, fallback: composer)
        let tailBottom = max(sentBubble.frame.maxY, liveThinking.exists ? liveThinking.frame.maxY : 0)
        let afterGap = afterComposerTop - tailBottom

        XCTAssertLessThan(
            abs(afterComposerTop - baselineComposerTop),
            16,
            "Composer must return to bottom after keyboard dismiss (baseline=\(Int(baselineComposerTop)), after=\(Int(afterComposerTop)))"
        )
        XCTAssertLessThanOrEqual(
            afterGap,
            90,
            "Sent message / live turn floated above composer after keyboard dismiss! afterGap=\(Int(afterGap))pt, kbHeight=\(Int(kbHeight))pt, kbOpenComposerTop=\(Int(kbOpenComposerTop)), afterComposerTop=\(Int(afterComposerTop)), tailBottom=\(Int(tailBottom))"
        )
    }

    /// Long chat history + active streaming LiveTurnCard ("Thinking..."):
    /// 1. Focus composer -> software keyboard opens -> LiveTurnCard must rise above the raised composer (not covered).
    /// 2. Tap blank area in chat thread to dismiss keyboard -> LiveTurnCard settles right above the bottom composer (zero keyboard-height black gap).
    func testTapBlankSpaceDismissesKeyboardAndThreadSettlesDuringLiveTurn() throws {
        let scenario = StubHubServer.Scenario(
            messageCount: 14,
            includeLiveTurn: true,
            liveThinkingText: "Initial performance testing missed cross-platform validation vectors, verifying keyboard dismissal.",
            tailUserText: "Cross-platform stress test check before keyboard dismiss."
        )
        let app = try launchChatApp(scenario: scenario)
        let (composer, tail) = waitForChatReady(app: app, tailMarker: "Initial performance testing missed")

        Thread.sleep(forTimeInterval: 0.5)
        let baselineComposerTop = composerTopY(app: app, fallback: composer)
        let baselineGap = baselineComposerTop - tail.frame.maxY
        attachScreenshot(name: "01_live_initial")

        let kbHeight = focusComposerAndVerifyKeyboard(app: app, composer: composer)
        attachScreenshot(name: "02_live_keyboard_open")

        let kbOpenComposerTop = composerTopY(app: app, fallback: composer)
        XCTAssertLessThanOrEqual(
            tail.frame.maxY,
            kbOpenComposerTop + 24,
            "LiveTurnCard must stay visible above the raised composer when keyboard opens (tailBottom=\(Int(tail.frame.maxY)), kbOpenComposerTop=\(Int(kbOpenComposerTop)))"
        )

        let blankTapY = max(150, kbOpenComposerTop - 60)
        app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: 24, dy: blankTapY)).tap()

        waitForKeyboardDismissed(app: app)
        attachScreenshot(name: "03_live_after_tap_dismiss")

        let afterComposerTop = composerTopY(app: app, fallback: composer)
        let afterTailBottom = tail.frame.maxY
        let afterGap = afterComposerTop - afterTailBottom

        XCTAssertLessThan(
            abs(afterComposerTop - baselineComposerTop),
            12,
            "Composer should return to bottom after keyboard dismiss (baseline=\(baselineComposerTop), after=\(afterComposerTop))"
        )
        XCTAssertLessThanOrEqual(
            afterGap,
            max(baselineGap + 36, 90),
            "Chat thread must settle down to composer after keyboard dismiss — detected floating gap! baselineGap=\(Int(baselineGap))pt, afterGap=\(Int(afterGap))pt, kbHeight=\(Int(kbHeight))pt, tailBottom=\(Int(afterTailBottom)), composerTop=\(Int(afterComposerTop))"
        )
    }

    /// Long idle chat history (no LiveTurnCard): focus composer (tail rises above composer),
    /// then tap blank space to dismiss keyboard -> last message bubble settles directly above composer.
    func testTapBlankSpaceDismissesKeyboardInLongIdleChat() throws {
        let scenario = StubHubServer.Scenario(
            messageCount: 16,
            includeLiveTurn: false,
            tailUserText: "Idle long chat final message marker for keyboard dismiss verification."
        )
        let app = try launchChatApp(scenario: scenario)
        let (composer, tail) = waitForChatReady(app: app, tailMarker: "Idle long chat final message marker")

        Thread.sleep(forTimeInterval: 0.5)
        let baselineComposerTop = composerTopY(app: app, fallback: composer)
        let baselineGap = baselineComposerTop - tail.frame.maxY

        let kbHeight = focusComposerAndVerifyKeyboard(app: app, composer: composer)
        let kbOpenComposerTop = composerTopY(app: app, fallback: composer)
        XCTAssertLessThanOrEqual(
            tail.frame.maxY,
            kbOpenComposerTop + 24,
            "Last message must stay visible above raised composer when keyboard opens (tailBottom=\(Int(tail.frame.maxY)), kbOpenComposerTop=\(Int(kbOpenComposerTop)))"
        )

        let blankTapY = max(160, kbOpenComposerTop - 70)
        app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: 20, dy: blankTapY)).tap()

        waitForKeyboardDismissed(app: app)
        attachScreenshot(name: "04_idle_after_tap_dismiss")

        let afterComposerTop = composerTopY(app: app, fallback: composer)
        let afterGap = afterComposerTop - tail.frame.maxY

        XCTAssertLessThanOrEqual(
            afterGap,
            max(baselineGap + 36, 90),
            "Idle long chat thread floated above composer after keyboard dismiss: baselineGap=\(Int(baselineGap))pt, afterGap=\(Int(afterGap))pt, kbHeight=\(Int(kbHeight))pt"
        )
    }

    /// Interactive scroll-down drag dismissal (`scrollDismissesKeyboard(.interactively)`):
    /// verify thread settles cleanly without a keyboard-height void.
    func testInteractiveScrollDismissesKeyboardAndThreadSettles() throws {
        let scenario = StubHubServer.Scenario(
            messageCount: 14,
            includeLiveTurn: true,
            liveThinkingText: "Interactive drag dismiss check while streaming live turn.",
            tailUserText: "User prompt before interactive drag dismiss."
        )
        let app = try launchChatApp(scenario: scenario)
        let (composer, tail) = waitForChatReady(app: app, tailMarker: "Interactive drag dismiss check")

        Thread.sleep(forTimeInterval: 0.5)
        let baselineComposerTop = composerTopY(app: app, fallback: composer)
        let baselineGap = baselineComposerTop - tail.frame.maxY

        _ = focusComposerAndVerifyKeyboard(app: app, composer: composer)

        let win = app.windows.firstMatch.frame
        let start = app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: win.width * 0.5, dy: win.height * 0.28))
        let end = app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: win.width * 0.5, dy: win.height * 0.85))
        start.press(forDuration: 0.05, thenDragTo: end)

        waitForKeyboardDismissed(app: app)
        attachScreenshot(name: "05_interactive_drag_after_dismiss")

        let afterComposerTop = composerTopY(app: app, fallback: composer)
        let afterGap = afterComposerTop - tail.frame.maxY

        XCTAssertLessThanOrEqual(
            afterGap,
            max(baselineGap + 48, 100),
            "Interactive scroll dismiss left floating gap: baselineGap=\(Int(baselineGap))pt, afterGap=\(Int(afterGap))pt"
        )
    }

    /// Short chat (content fits inside full-screen viewport, but overflows keyboard-open viewport):
    /// dismissing keyboard must return messages cleanly to their natural position without leaving them off-top.
    func testShortChatReturnsToTopAfterKeyboardDismiss() throws {
        let scenario = StubHubServer.Scenario(
            messageCount: 2,
            includeLiveTurn: true,
            liveThinkingText: "Short chat thinking check after keyboard dismissal.",
            tailUserText: "Short chat user prompt."
        )
        let app = try launchChatApp(scenario: scenario)
        let (composer, tail) = waitForChatReady(app: app, tailMarker: "Short chat thinking check")

        Thread.sleep(forTimeInterval: 0.5)
        let baselineTailMinY = tail.frame.minY

        _ = focusComposerAndVerifyKeyboard(app: app, composer: composer)

        let kbOpenComposerTop = composerTopY(app: app, fallback: composer)
        let blankTapY = max(150, kbOpenComposerTop - 60)
        app.coordinate(withNormalizedOffset: .zero).withOffset(CGVector(dx: 24, dy: blankTapY)).tap()

        waitForKeyboardDismissed(app: app)
        attachScreenshot(name: "06_short_chat_after_dismiss")

        let afterTailMinY = tail.frame.minY
        XCTAssertLessThan(
            abs(afterTailMinY - baselineTailMinY),
            40,
            "Short chat content should return to its natural position after keyboard dismiss (baselineMinY=\(Int(baselineTailMinY)), afterMinY=\(Int(afterTailMinY)))"
        )
    }
}
