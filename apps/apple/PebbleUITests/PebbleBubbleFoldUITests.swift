import XCTest

/// Real iOS / iPadOS Simulator XCUITest verifying collapsible assistant bubble body taps:
/// 1. Tapping directly on prose text inside a collapsed bubble expands it cleanly.
/// 2. Tapping interactive child controls (CodeCard Copy button, Details disclosure button) does NOT collapse the bubble.
/// 3. Tapping body text in the expanded state collapses it back.
/// 4. Tapping the explicit Expand/Collapse button toggles once (never double-toggles).
final class PebbleBubbleFoldUITests: XCTestCase {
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

    private func launchCollapsibleBubbleChat() throws -> XCUIApplication {
        let longMarkdown = """
        FOLD_HEAD_MARKER: First paragraph inside collapsible assistant bubble for iOS tap regression.

        ```swift
        let foldedSample = 42
        ```

        <details>
        <summary>FOLD_DETAILS_SUMMARY</summary>
        FOLD_DETAILS_INNER_CONTENT
        </details>

        - Bullet 1: verifying foreground tap gesture on iOS and iPadOS
        - Bullet 2: verifying child interactive buttons win over body tap
        - Bullet 3: verifying expand and collapse button never double-toggles
        - Bullet 4: extra lines to ensure content exceeds 240pt collapsed height budget
        - Bullet 5: extra lines to ensure content exceeds 240pt collapsed height budget
        - Bullet 6: extra lines to ensure content exceeds 240pt collapsed height budget
        - Bullet 7: extra lines to ensure content exceeds 240pt collapsed height budget
        - Bullet 8: extra lines to ensure content exceeds 240pt collapsed height budget

        FOLD_TAIL_MARKER: Visible once expanded.
        """
        let scenario = StubHubServer.Scenario(
            messageCount: 4,
            includeLiveTurn: false,
            tailUserText: "Show me a long foldable assistant message.",
            tailAssistantText: longMarkdown
        )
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

    private func waitForToggleValue(_ toggle: XCUIElement, expected: String, timeout: TimeInterval = 4) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        while Date() < deadline {
            if (toggle.value as? String) == expected {
                return true
            }
            Thread.sleep(forTimeInterval: 0.1)
        }
        return (toggle.value as? String) == expected
    }

    func testCollapsedAndExpandedBodyTapWithInteractiveChildrenOnIOS() throws {
        let app = try launchCollapsibleBubbleChat()

        let expandToggle = app.buttons["chat.bubble.expandToggle"].firstMatch
        XCTAssertTrue(expandToggle.waitForExistence(timeout: 15), "Expected collapsible bubble expand toggle to exist")
        XCTAssertTrue(
            waitForToggleValue(expandToggle, expected: "collapsed"),
            "Collapsible bubble must start in collapsed state (got \(String(describing: expandToggle.value)))"
        )

        let headText = app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "FOLD_HEAD_MARKER")).firstMatch
        XCTAssertTrue(headText.waitForExistence(timeout: 5), "Expected head text in collapsed bubble")

        // 1. Tap directly on the body prose text in collapsed state -> must expand.
        headText.coordinate(withNormalizedOffset: CGVector(dx: 0.3, dy: 0.5)).tap()
        XCTAssertTrue(
            waitForToggleValue(expandToggle, expected: "expanded"),
            "Tapping prose text inside collapsed bubble must expand it on iOS (got \(String(describing: expandToggle.value)))"
        )

        // 2. Tap CodeCard Copy button inside expanded bubble -> must NOT collapse bubble.
        let copyButton = app.buttons["Copy"].firstMatch
        XCTAssertTrue(copyButton.waitForExistence(timeout: 5), "Expected CodeCard Copy button inside expanded bubble")
        copyButton.tap()
        Thread.sleep(forTimeInterval: 0.35)
        XCTAssertEqual(
            expandToggle.value as? String,
            "expanded",
            "Tapping CodeCard Copy button must NOT collapse the assistant bubble"
        )

        // 3. Tap Details summary button inside expanded bubble -> must open details and NOT collapse bubble.
        let detailsButton = app.buttons.containing(NSPredicate(format: "label CONTAINS %@", "FOLD_DETAILS_SUMMARY")).firstMatch
        XCTAssertTrue(detailsButton.waitForExistence(timeout: 5), "Expected Details summary button inside expanded bubble")
        detailsButton.tap()
        let innerDetail = app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "FOLD_DETAILS_INNER_CONTENT")).firstMatch
        XCTAssertTrue(innerDetail.waitForExistence(timeout: 3), "Tapping Details button must reveal inner content")
        XCTAssertEqual(
            expandToggle.value as? String,
            "expanded",
            "Tapping Details button must NOT collapse the assistant bubble"
        )

        // 4. Tap directly on body prose text in expanded state -> must collapse back.
        headText.coordinate(withNormalizedOffset: CGVector(dx: 0.3, dy: 0.5)).tap()
        XCTAssertTrue(
            waitForToggleValue(expandToggle, expected: "collapsed"),
            "Tapping prose text inside expanded bubble must collapse it on iOS (got \(String(describing: expandToggle.value)))"
        )

        // 5. Tap explicit bottom-right Expand button -> must expand once (no double-toggle).
        expandToggle.tap()
        XCTAssertTrue(
            waitForToggleValue(expandToggle, expected: "expanded"),
            "Tapping explicit Expand button must expand once without double-toggling"
        )

        // 6. Tap explicit Collapse button -> must collapse once (no double-toggle).
        expandToggle.tap()
        XCTAssertTrue(
            waitForToggleValue(expandToggle, expected: "collapsed"),
            "Tapping explicit Collapse button must collapse once without double-toggling"
        )
    }

    private func saveOptionalScreenshot(named filename: String) {
        guard let dir = ProcessInfo.processInfo.environment["PEBBLE_UITEST_SCREENSHOT_DIR"], !dir.isEmpty else {
            return
        }
        let url = URL(fileURLWithPath: dir).appendingPathComponent(filename)
        try? FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true)
        try? XCUIScreen.main.screenshot().pngRepresentation.write(to: url)
    }

    func testCrossBotCollabUnifiedLightExpansionOnIOS() throws {
        let longReply = """
        Verified the iOS compact layout metrics and confirmed horizontal width recovery:
        1. Removed the outer 2pt grey vertical rail and 18pt left indent.
        2. Removed the inner 2.5pt colored vertical accent rail and nested card padding.
        3. Replaced multi-layer nesting with a single light rounded surface and 1px hairline dividers between turns.
        4. Confirmed long replies remain clamped with a smooth bottom fade matching the unified container surface.
        5. Verified Dark and Light mode legibility across iPhone, iPad, and macOS.
        6. Confirmed collapsed single-line pill keeps summary and status intact.
        """
        let scenario = StubHubServer.Scenario(
            botId: "ui-test-bot",
            botName: "Forge",
            messageCount: 2,
            includeLiveTurn: false,
            tailUserText: "Ask Pixel to audit the mobile card width and summarize the fix.",
            tailAssistantText: "Sure, I coordinated with Pixel to verify the updated single-layer layout across light and dark modes.",
            tailCollabMessages: [
                StubHubServer.CollabMessageSpec(
                    id: "collab-out-1",
                    role: "bot_out",
                    from: "bot:ui-test-bot",
                    to: "bot:pixel",
                    text: "Please audit the cross-bot expanded layout on compact iPhone width and confirm zero nested card borders.",
                    durationMs: 1200,
                    costUsd: 0.0024
                ),
                StubHubServer.CollabMessageSpec(
                    id: "collab-in-1",
                    role: "bot_in",
                    from: "bot:pixel",
                    to: "bot:ui-test-bot",
                    text: longReply,
                    durationMs: 4320,
                    costUsd: 0.0086
                ),
                StubHubServer.CollabMessageSpec(
                    id: "collab-out-2",
                    role: "bot_out",
                    from: "bot:ui-test-bot",
                    to: "bot:pixel",
                    text: "Looks great, ready to ship across iOS, iPadOS, and macOS.",
                    durationMs: 840
                ),
            ],
            extraBots: [
                StubHubServer.ExtraBot(botId: "pixel", botName: "Pixel", color: "#5b8bb5", messageCount: 2, richMarkdown: false)
            ]
        )
        let server = StubHubServer(scenario: scenario)
        try server.start()
        self.stub = server

        let lang = ProcessInfo.processInfo.environment["PEBBLE_UITEST_LANG"] ?? "zh-CN"
        for theme in ["light", "dark"] {
            let app = XCUIApplication()
            if app.state != .notRunning {
                app.terminate()
            }
            app.launchEnvironment["PEBBLE_REGRESSION_URL"] = server.baseURL
            app.launchEnvironment["PEBBLE_REGRESSION_TOKEN"] = server.token
            app.launchEnvironment["PEBBLE_REGRESSION_THEME"] = theme
            app.launchEnvironment["PEBBLE_REGRESSION_LANG"] = lang
            app.launchEnvironment["PEBBLE_REGRESSION_ROUTE"] = "pebble://bot/\(scenario.botId)"
            app.launch()
            self.launchedApp = app

            let foldButton = app.buttons["chat.collab.fold.pixel"].firstMatch
            XCTAssertTrue(foldButton.waitForExistence(timeout: 15), "Expected cross-bot collab fold pill in \(theme) mode")
            Thread.sleep(forTimeInterval: 0.5)
            saveOptionalScreenshot(named: "ios_collab_\(theme)_collapsed.png")

            // Tap pill to expand into unified light container.
            foldButton.tap()
            let expandedBody = app.staticTexts.containing(NSPredicate(format: "label CONTAINS %@", "Looks great, ready to ship")).firstMatch
            XCTAssertTrue(expandedBody.waitForExistence(timeout: 5), "Expected expanded cross-bot collab entries in \(theme) mode")
            // Verify expanded header shows count without repeating truncated summary.
            let expandedLabel = foldButton.label
            XCTAssertTrue(expandedLabel.contains("Forge ↔ Pixel"), "Expanded header must include participant pair (got \(expandedLabel))")
            XCTAssertFalse(expandedLabel.contains("Please audit"), "Expanded header must not repeat truncated summary (got \(expandedLabel))")
            Thread.sleep(forTimeInterval: 0.45)
            saveOptionalScreenshot(named: "ios_collab_\(theme)_expanded.png")

            // Tap header to collapse back.
            foldButton.tap()
            Thread.sleep(forTimeInterval: 0.35)
            XCTAssertFalse(expandedBody.exists, "Tapping expanded header must collapse cross-bot collab container in \(theme) mode")
            app.terminate()
        }
    }
}
