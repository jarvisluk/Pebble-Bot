import AppKit
import SwiftUI
import XCTest
@testable import Pebble

@MainActor
final class BubbleFoldLayoutXCTests: XCTestCase {
    private static let richTaskMarkdown = """
    ## Sub-bot Analysis Report

    Completed audit across Apple Markdown rendering and bubble folding:

    - Audited `CollapsibleAssistantBody` in `MessageBubble.swift` under both macOS and iOS layouts.
    - Confirmed `.frame(maxHeight: 240)` could not override child views with `fixedSize(horizontal: false, vertical: true)` or `HubMacSelectableTextView`.
    - Replaced elastic maxHeight frame with `CollapsedHeightClampLayout(maxHeight: 240)` so collapsed height is strictly clamped.
    - Verified `CollabEntryRow` reuses the same clamp layout at `148pt`.

    > Blockquote verification: long task-sourced assistant replies with nested Markdown structures must remain compact until expanded.

    ```swift
    func clampCollapsedHeight(natural: CGFloat, budget: CGFloat = 240) -> CGFloat {
        min(max(0, natural), max(0, budget))
    }

    let sample = [120, 240, 480, 960].map { clampCollapsedHeight(natural: CGFloat($0)) }
    print(sample)
    ```

    | Component | Layout Primitive | Max Collapsed | Result |
    | --- | --- | --- | --- |
    | Assistant Bubble | `CollapsedHeightClampLayout` | 240pt | PASS |
    | Task Receipt (`from: "task:..."`) | `CollapsedHeightClampLayout` | 240pt | PASS |
    | Collab Entry | `CollapsedHeightClampLayout` | 148pt | PASS |
    | Code Card | `CodeCard` (`fixedSize`) | Clamped | PASS |
    | Markdown Table | `TableBlockView` (`fixedSize`) | Clamped | PASS |

    Tail verification marker: XCTEST_BUBBLE_FOLD_TAIL
    """

    private func makeTaskAssistantMessage() -> ChatMessage {
        ChatMessage(
            id: "xctest-fold-task-1",
            botId: "alpha",
            sessionId: "ses-fold",
            turn: 2,
            role: "assistant",
            from: "task:tsk_fold_regression",
            to: nil,
            text: Self.richTaskMarkdown,
            media: nil,
            stage: nil,
            createdAt: "2026-12-25T10:15:00Z",
            tools: nil,
            durationMs: 1450,
            costUsd: nil,
            contextTokens: nil,
            cacheReadTokens: nil,
            cacheWriteTokens: nil,
            cacheHitRate: nil,
            rotation: nil
        )
    }

    func testMessageBubbleRichTaskMarkdownClampsCollapsedHeightAndExpands() {
        let msg = makeTaskAssistantMessage()
        XCTAssertTrue(ChatBubbleFold.shouldCollapse(role: msg.role, text: msg.body, isLive: false))

        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "dark", initialLangPref: "en")
        let router = Router(persistSelectedBot: false)
        let maxBody = CGFloat(ChatBubbleFold.collapsedMaxHeight)
        // Bubble chrome budget: vPad (20pt) + optional single-line metadata footer (~22pt + 6pt spacing)
        let maxBubbleHeight = maxBody + 56

        for (width, compact, label) in [(CGFloat(700), false, "desktop"), (CGFloat(375), true, "compact")] {
            let collapsedView = MessageBubble(
                msg: msg,
                soft: Palette.dark.s1,
                botId: "alpha",
                botName: "Alpha",
                isExpanded: false
            )
            .frame(width: width, alignment: .leading)
            .environment(hub)
            .environment(router)
            .environment(\.palette, Palette.dark)
            .environment(\.hubCompact, compact)

            let expandedView = MessageBubble(
                msg: msg,
                soft: Palette.dark.s1,
                botId: "alpha",
                botName: "Alpha",
                isExpanded: true
            )
            .frame(width: width, alignment: .leading)
            .environment(hub)
            .environment(router)
            .environment(\.palette, Palette.dark)
            .environment(\.hubCompact, compact)

            let collapsedHost = NSHostingView(rootView: collapsedView)
            collapsedHost.frame = NSRect(x: 0, y: 0, width: width, height: 1400)
            collapsedHost.layoutSubtreeIfNeeded()
            let collapsedH = collapsedHost.fittingSize.height

            let expandedHost = NSHostingView(rootView: expandedView)
            expandedHost.frame = NSRect(x: 0, y: 0, width: width, height: 1400)
            expandedHost.layoutSubtreeIfNeeded()
            let expandedH = expandedHost.fittingSize.height

            XCTAssertGreaterThanOrEqual(collapsedH, maxBody, "\(label): collapsed bubble height unexpectedly too small (\(collapsedH))")
            XCTAssertLessThanOrEqual(collapsedH, maxBubbleHeight, "\(label): collapsed bubble height exceeded 240pt body budget (\(collapsedH) > \(maxBubbleHeight))")
            XCTAssertGreaterThan(expandedH, collapsedH + 220, "\(label): expanded bubble height must grow significantly (\(collapsedH) -> \(expandedH))")
        }
    }

    func testCollapsedHeightClampLayoutHardClampsFixedSizeBlocksAndPreservesShortContent() {
        let maxBody = CGFloat(ChatBubbleFold.collapsedMaxHeight)
        let tallBlocks = VStack(alignment: .leading, spacing: 10) {
            ForEach(0..<12, id: \.self) { idx in
                Text("• Item \(idx + 1): multi-line fixedSize list block simulating iOS MarkdownText output.")
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            CodeCard(lang: "swift", code: (1...12).map { "let line\($0) = \($0)" }.joined(separator: "\n"))
            TableBlockView(
                headers: ["Col A", "Col B", "Col C"],
                aligns: [.left, .center, .right],
                rows: (1...6).map { ["Row \($0)", "Value \($0)", "OK"] },
                inlineBuilder: { text, _, _ in Text(text) }
            )
        }
        .environment(\.palette, Palette.dark)

        let clampedHost = NSHostingView(
            rootView: CollapsedHeightClampLayout(maxHeight: maxBody) { tallBlocks }
                .clipped()
                .frame(width: 340, alignment: .leading)
        )
        clampedHost.frame = NSRect(x: 0, y: 0, width: 340, height: 1400)
        clampedHost.layoutSubtreeIfNeeded()
        let clampedH = clampedHost.fittingSize.height

        let unclampedHost = NSHostingView(
            rootView: tallBlocks.frame(width: 340, alignment: .leading)
        )
        unclampedHost.frame = NSRect(x: 0, y: 0, width: 340, height: 1400)
        unclampedHost.layoutSubtreeIfNeeded()
        let unclampedH = unclampedHost.fittingSize.height

        XCTAssertLessThanOrEqual(clampedH, maxBody + 0.5, "clamped fixedSize blocks must not exceed 240pt (\(clampedH))")
        XCTAssertGreaterThanOrEqual(clampedH, maxBody - 1.0, "clamped fixedSize blocks should reach 240pt cap (\(clampedH))")
        XCTAssertGreaterThan(unclampedH, maxBody + 300, "unclamped natural height must exceed 540pt (\(unclampedH))")

        let shortHost = NSHostingView(
            rootView: CollapsedHeightClampLayout(maxHeight: maxBody) {
                Text("Two short lines\nunder cap").fixedSize(horizontal: false, vertical: true)
            }
            .frame(width: 340, alignment: .leading)
        )
        shortHost.frame = NSRect(x: 0, y: 0, width: 340, height: 400)
        shortHost.layoutSubtreeIfNeeded()
        let shortH = shortHost.fittingSize.height
        XCTAssertGreaterThan(shortH, 10)
        XCTAssertLessThan(shortH, 100, "short content must keep natural height instead of stretching to 240pt (\(shortH))")
    }

    func testPlainClickToggleGuardsAndLinkHitDetection() {
        XCTAssertTrue(
            ChatBubbleFold.shouldToggleOnPlainClick(
                clickCount: 1,
                hasModifier: false,
                hadSelectionBefore: false,
                hasSelectionAfter: false,
                clickedLink: false,
                dragDistance: 0
            )
        )
        XCTAssertFalse(
            ChatBubbleFold.shouldToggleOnPlainClick(
                clickCount: 1,
                hasModifier: false,
                hadSelectionBefore: false,
                hasSelectionAfter: true,
                clickedLink: false,
                dragDistance: 12
            )
        )
        XCTAssertFalse(
            ChatBubbleFold.shouldToggleOnPlainClick(
                clickCount: 1,
                hasModifier: false,
                hadSelectionBefore: true,
                hasSelectionAfter: false,
                clickedLink: false,
                dragDistance: 0
            )
        )
        XCTAssertFalse(
            ChatBubbleFold.shouldToggleOnPlainClick(
                clickCount: 1,
                hasModifier: false,
                hadSelectionBefore: false,
                hasSelectionAfter: false,
                clickedLink: true,
                dragDistance: 0
            )
        )
        XCTAssertFalse(
            ChatBubbleFold.shouldToggleOnPlainClick(
                clickCount: 2,
                hasModifier: false,
                hadSelectionBefore: false,
                hasSelectionAfter: false,
                clickedLink: false,
                dragDistance: 0
            )
        )
        XCTAssertFalse(
            ChatBubbleFold.shouldToggleOnPlainClick(
                clickCount: 1,
                hasModifier: true,
                hadSelectionBefore: false,
                hasSelectionAfter: false,
                clickedLink: false,
                dragDistance: 0
            )
        )

        let tv = HubSelectableNSTextView.makeTextKit1()
        let attr = NSMutableAttributedString(string: "Plain prefix and ")
        let linkStart = attr.length
        attr.append(NSAttributedString(string: "PebbleDocs", attributes: [
            .link: URL(string: "https://pebble.dev")!,
        ]))
        attr.append(NSAttributedString(string: " plain suffix"))
        attr.addAttribute(.font, value: NSFont.systemFont(ofSize: 13), range: NSRange(location: 0, length: attr.length))

        tv.frame = NSRect(x: 0, y: 0, width: 320, height: 60)
        tv.applyAttributedTextIfNeeded(attr, renderKey: MacSelectableRenderKey(id: "link-hit-test", textLength: attr.length), invalidateIntrinsic: false)
        tv.layoutSubtreeIfNeeded()
        guard let lm = tv.layoutManager, let tc = tv.textContainer else {
            XCTFail("Expected TextKit 1 layoutManager and textContainer")
            return
        }
        lm.ensureLayout(for: tc)
        let plainGlyph = lm.glyphRange(forCharacterRange: NSRange(location: 2, length: 1), actualCharacterRange: nil)
        let plainRect = lm.boundingRect(forGlyphRange: plainGlyph, in: tc)
        let plainCenter = NSPoint(x: plainRect.midX + tv.textContainerOrigin.x, y: plainRect.midY + tv.textContainerOrigin.y)
        XCTAssertFalse(tv.hasLink(at: plainCenter), "plain text point must not be classified as link")

        let linkGlyph = lm.glyphRange(forCharacterRange: NSRange(location: linkStart + 2, length: 1), actualCharacterRange: nil)
        let linkRect = lm.boundingRect(forGlyphRange: linkGlyph, in: tc)
        let linkCenter = NSPoint(x: linkRect.midX + tv.textContainerOrigin.x, y: linkRect.midY + tv.textContainerOrigin.y)
        XCTAssertTrue(tv.hasLink(at: linkCenter), "link text point must be classified as link")
    }

    // MARK: - Real macOS Click & Gesture Regression Tests

    private final class KeyableTestWindow: NSWindow {
        override var canBecomeKey: Bool { true }
        override var canBecomeMain: Bool { true }
        override var isKeyWindow: Bool { true }
    }

    private final class FirstMouseHostingView<Content: View>: NSHostingView<Content> {
        override func acceptsFirstMouse(for event: NSEvent?) -> Bool { true }
    }

    private static var nextSyntheticEventNumber = 100

    private static let syntheticMouseDrainMask: NSEvent.EventTypeMask = [
        .leftMouseDown,
        .leftMouseUp,
        .leftMouseDragged,
        .rightMouseDown,
        .rightMouseUp,
        .otherMouseDown,
        .otherMouseUp,
    ]

    private func drainSyntheticMouseEvents() {
        while NSApp.nextEvent(matching: Self.syntheticMouseDrainMask, until: nil, inMode: .default, dequeue: true) != nil {}
    }

    private func collectGestureRecognizers(in window: NSWindow) -> [NSGestureRecognizer] {
        guard let root = window.contentView else { return [] }
        var visitedObjects: Set<ObjectIdentifier> = []
        var visitedRecognizers: Set<ObjectIdentifier> = []
        var result: [NSGestureRecognizer] = []
        let childContainersSel = NSSelectorFromString("_childGestureRecognizerContainers")
        let recognizersSel = NSSelectorFromString("gestureRecognizers")

        func appendRecognizers(_ list: [NSGestureRecognizer]) {
            for gr in list {
                let id = ObjectIdentifier(gr)
                if visitedRecognizers.insert(id).inserted {
                    result.append(gr)
                }
            }
        }

        func walk(_ obj: AnyObject) {
            let oid = ObjectIdentifier(obj)
            guard visitedObjects.insert(oid).inserted else { return }
            if let view = obj as? NSView {
                appendRecognizers(view.gestureRecognizers)
                for subview in view.subviews {
                    walk(subview)
                }
            } else if let nsObj = obj as? NSObject,
                      nsObj.responds(to: recognizersSel),
                      let grs = nsObj.perform(recognizersSel)?.takeUnretainedValue() as? [NSGestureRecognizer] {
                appendRecognizers(grs)
            }
            if let nsObj = obj as? NSObject,
               nsObj.responds(to: childContainersSel),
               let children = nsObj.perform(childContainersSel)?.takeUnretainedValue() as? [AnyObject] {
                for child in children {
                    walk(child)
                }
            }
        }

        walk(root)
        return result
    }

    @discardableResult
    private func resetActiveGestureRecognizers(in window: NSWindow) -> Int {
        var resetCount = 0
        for gr in collectGestureRecognizers(in: window) where gr.state != .possible {
            resetCount += 1
            gr.state = .cancelled
            gr.reset()
            if gr.state != .possible {
                let wasEnabled = gr.isEnabled
                gr.isEnabled = false
                gr.reset()
                gr.isEnabled = wasEnabled
            }
        }
        if resetCount > 0 {
            RunLoop.main.run(until: Date().addingTimeInterval(0.01))
        }
        return resetCount
    }

    private func makeHostedWindow<V: View>(width: CGFloat = 460, height: CGFloat = 760, @ViewBuilder content: () -> V) -> (NSWindow, NSHostingView<V>) {
        drainSyntheticMouseEvents()
        let host = FirstMouseHostingView(rootView: content())
        host.frame = NSRect(x: 0, y: 0, width: width, height: height)
        let window = KeyableTestWindow(
            contentRect: NSRect(x: 0, y: 0, width: width, height: height),
            styleMask: [.titled, .closable],
            backing: .buffered,
            defer: false
        )
        window.isReleasedWhenClosed = false
        window.contentView = host
        window.makeKeyAndOrderFront(nil)
        host.layoutSubtreeIfNeeded()
        window.displayIfNeeded()
        RunLoop.main.run(until: Date().addingTimeInterval(0.08))
        host.layoutSubtreeIfNeeded()
        return (window, host)
    }

    private func tearDownHostedWindow(_ window: NSWindow) {
        drainSyntheticMouseEvents()
        resetActiveGestureRecognizers(in: window)
        window.makeFirstResponder(nil)
        window.orderOut(nil)
        window.close()
        window.contentView = nil
        drainSyntheticMouseEvents()
        RunLoop.main.run(until: Date().addingTimeInterval(0.02))
    }

    private func findSubviews<T: NSView>(ofType type: T.Type, in root: NSView) -> [T] {
        var result: [T] = []
        if let match = root as? T { result.append(match) }
        for child in root.subviews {
            result.append(contentsOf: findSubviews(ofType: type, in: child))
        }
        return result
    }

    private func dispatchLeftClick(in window: NSWindow, atWindowPoint point: NSPoint, clickCount: Int = 1, modifiers: NSEvent.ModifierFlags = []) {
        drainSyntheticMouseEvents()
        resetActiveGestureRecognizers(in: window)
        window.contentView?.layoutSubtreeIfNeeded()

        let downEventNumber = Self.nextSyntheticEventNumber
        let upEventNumber = Self.nextSyntheticEventNumber + 1
        Self.nextSyntheticEventNumber += 2
        let downTimestamp = ProcessInfo.processInfo.systemUptime
        guard let down = NSEvent.mouseEvent(
            with: .leftMouseDown,
            location: point,
            modifierFlags: modifiers,
            timestamp: downTimestamp,
            windowNumber: window.windowNumber,
            context: nil,
            eventNumber: downEventNumber,
            clickCount: clickCount,
            pressure: 1.0
        ) else {
            XCTFail("Failed to synthesize mouseDown event")
            return
        }

        let hitView = window.contentView?.hitTest(point)
        if hitView is HubSelectableNSTextView {
            // NSTextView.mouseDown runs an internal modal nextEvent(matching: .leftMouseUp) tracking loop.
            guard let up = NSEvent.mouseEvent(
                with: .leftMouseUp,
                location: point,
                modifierFlags: modifiers,
                timestamp: downTimestamp + 0.01,
                windowNumber: window.windowNumber,
                context: nil,
                eventNumber: upEventNumber,
                clickCount: clickCount,
                pressure: 0.0
            ) else {
                XCTFail("Failed to synthesize mouseUp event")
                return
            }
            window.postEvent(up, atStart: false)
            window.sendEvent(down)
            // Modal tracking consumes mouseUp directly from the queue without routing it through NSWindow gesture completion;
            // reset any ancestor/SwiftUI recognizers left active so subsequent clicks are never swallowed.
            drainSyntheticMouseEvents()
            resetActiveGestureRecognizers(in: window)
        } else {
            // Deliver mouseDown and mouseUp atomically in the same RunLoop turn so SwiftUI.AppKitGestureRecognizer
            // completes Possible -> Began -> Ended -> Possible without mid-press timers or IPC leaving it stuck in Began.
            window.sendEvent(down)
            let upTimestamp = max(downTimestamp + 0.01, ProcessInfo.processInfo.systemUptime)
            guard let up = NSEvent.mouseEvent(
                with: .leftMouseUp,
                location: point,
                modifierFlags: modifiers,
                timestamp: upTimestamp,
                windowNumber: window.windowNumber,
                context: nil,
                eventNumber: upEventNumber,
                clickCount: clickCount,
                pressure: 0.0
            ) else {
                XCTFail("Failed to synthesize mouseUp event")
                return
            }
            window.sendEvent(up)
            resetActiveGestureRecognizers(in: window)
        }

        drainSyntheticMouseEvents()
        RunLoop.main.run(until: Date().addingTimeInterval(0.08))
        resetActiveGestureRecognizers(in: window)
    }

    private func centerInWindow(of view: NSView) -> NSPoint {
        view.convert(NSPoint(x: view.bounds.midX, y: view.bounds.midY), to: nil)
    }

    func testCollapsibleAssistantBodyProseAndWhitespaceClicksToggleOnceWithoutDoubleTrigger() {
        final class ToggleTracker {
            var expanded = false
            var count = 0
        }
        let tracker = ToggleTracker()
        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "dark", initialLangPref: "en")

        struct Harness: View {
            @State var expanded = false
            let tracker: ToggleTracker
            let markdown: String
            var body: some View {
                VStack(alignment: .leading, spacing: 0) {
                    CollapsibleAssistantBody(isExpanded: expanded, onToggle: {
                        tracker.count += 1
                        expanded.toggle()
                        tracker.expanded = expanded
                    }) {
                        MarkdownText(text: markdown)
                    }
                    .frame(width: 420, alignment: .leading)
                    Spacer(minLength: 0)
                }
                .padding(16)
                .frame(width: 460, height: 700, alignment: .topLeading)
            }
        }

        // First line is intentionally short ("Short") so right-hand side inside 420pt is blank whitespace.
        let shortFirstLineMarkdown = "Short\n\n" + (1...16).map { "Line \($0): collapsible body text for real click regression." }.joined(separator: "\n")
        let (window, host) = makeHostedWindow(width: 460, height: 700) {
            Harness(tracker: tracker, markdown: shortFirstLineMarkdown)
                .environment(hub)
                .environment(\.palette, Palette.dark)
        }
        defer { tearDownHostedWindow(window) }

        let textViews = findSubviews(ofType: HubSelectableNSTextView.self, in: host)
        XCTAssertFalse(textViews.isEmpty, "Expected HubSelectableNSTextView inside CollapsibleAssistantBody")
        guard let proseTV = textViews.first else { return }

        // 1. Plain click on prose text in collapsed state -> toggles ONCE (no double toggle with background).
        let textPoint = proseTV.convert(NSPoint(x: 16, y: 12), to: nil)
        dispatchLeftClick(in: window, atWindowPoint: textPoint)
        XCTAssertEqual(tracker.count, 1, "Collapsed prose click must toggle exactly once")
        XCTAssertTrue(tracker.expanded, "Collapsed prose click must expand body")

        // 2. Plain click on prose text in expanded state -> toggles ONCE back to collapsed.
        host.layoutSubtreeIfNeeded()
        let expandedTV = findSubviews(ofType: HubSelectableNSTextView.self, in: host).first ?? proseTV
        let expandedPoint = expandedTV.convert(NSPoint(x: 16, y: 12), to: nil)
        dispatchLeftClick(in: window, atWindowPoint: expandedPoint)
        XCTAssertEqual(tracker.count, 2, "Expanded prose click must toggle exactly once")
        XCTAssertFalse(tracker.expanded, "Expanded prose click must collapse body")

        // 3. Click while selection is active in NSTextView -> clears selection without toggling.
        host.layoutSubtreeIfNeeded()
        let activeTV = findSubviews(ofType: HubSelectableNSTextView.self, in: host).first ?? proseTV
        activeTV.setSelectedRange(NSRange(location: 0, length: 5))
        let selPoint = activeTV.convert(NSPoint(x: 16, y: 12), to: nil)
        dispatchLeftClick(in: window, atWindowPoint: selPoint)
        XCTAssertEqual(tracker.count, 2, "Clicking with active text selection must not toggle bubble")
        XCTAssertFalse(tracker.expanded)
    }

    func testCollapsedWhitespaceFallsThroughToBackgroundWithoutForegroundContentShapeBlocker() {
        final class ToggleTracker {
            var count = 0
        }
        let tracker = ToggleTracker()
        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "dark", initialLangPref: "en")

        // Narrow text on the left leaves >250pt of empty whitespace on the right inside the 420pt clamped box.
        let (window, host) = makeHostedWindow(width: 460, height: 340) {
            VStack(alignment: .leading, spacing: 0) {
                CollapsibleAssistantBody(isExpanded: false, onToggle: {
                    tracker.count += 1
                }) {
                    VStack(alignment: .leading, spacing: 4) {
                        ForEach(0..<14, id: \.self) { idx in
                            Text("Row \(idx)")
                                .frame(width: 80, alignment: .leading)
                        }
                    }
                }
                .frame(width: 420, alignment: .leading)
                Spacer(minLength: 0)
            }
            .padding(16)
            .frame(width: 460, height: 340, alignment: .topLeading)
            .environment(hub)
            .environment(\.palette, Palette.dark)
        }
        defer { tearDownHostedWindow(window) }

        // Click in the blank right-hand area of the collapsed box (x=340, well clear of 80pt left column and bottom-right expand button).
        // Top of host in AppKit coordinates (origin bottom-left) is y = height - 16 - 40.
        let blankPoint = NSPoint(x: 340, y: 340 - 16 - 50)
        let hitBefore = window.contentView?.hitTest(blankPoint)
        dispatchLeftClick(in: window, atWindowPoint: blankPoint)
        XCTAssertEqual(
            tracker.count,
            1,
            "Blank whitespace inside collapsed box must fall through to background tap on macOS (hit=\(String(describing: hitBefore)), isKey=\(window.isKeyWindow), appActive=\(NSApp.isActive), hostFrame=\(host.frame))"
        )
    }

    func testMacNonProseMarkdownWidgetsToggleOnPlainClickAndButtonsDoNot() {
        final class ToggleTracker {
            var count = 0
        }
        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "dark", initialLangPref: "en")

        // 1. Horizontal rule (.rule) inside CollapsibleAssistantBody -> toggles once.
        do {
            let tracker = ToggleTracker()
            let (window, _) = makeHostedWindow(width: 460, height: 200) {
                VStack(alignment: .leading, spacing: 0) {
                    CollapsibleAssistantBody(isExpanded: true, onToggle: { tracker.count += 1 }) {
                        MarkdownText(text: "---")
                    }
                    .frame(width: 420, alignment: .leading)
                    Spacer(minLength: 0)
                }
                .padding(16)
                .frame(width: 460, height: 200, alignment: .topLeading)
                .environment(hub)
                .environment(\.palette, Palette.dark)
            }
            defer { tearDownHostedWindow(window) }
            let rulePt = NSPoint(x: 120, y: 200 - 16 - 4)
            dispatchLeftClick(in: window, atWindowPoint: rulePt)
            XCTAssertEqual(tracker.count, 1, ".rule plain click must toggle collapsible body once on macOS")
        }

        // 2. CodeCard header non-button area toggles once; Copy button does NOT toggle; Collapse button toggles once.
        do {
            let tracker = ToggleTracker()
            let (window, _) = makeHostedWindow(width: 460, height: 240) {
                VStack(alignment: .leading, spacing: 0) {
                    CollapsibleAssistantBody(isExpanded: true, onToggle: { tracker.count += 1 }) {
                        CodeCard(lang: "swift", code: "let x = 1")
                    }
                    .frame(width: 420, alignment: .leading)
                    Spacer(minLength: 0)
                }
                .padding(16)
                .frame(width: 460, height: 240, alignment: .topLeading)
                .environment(hub)
                .environment(\.palette, Palette.dark)
            }
            defer { tearDownHostedWindow(window) }
            // CodeCard header is at top of CollapsibleAssistantBody (y = 240 - 16 - 14).
            // Left side (x = 48) is language label / empty header bar; right side (x = 415) is Copy button.
            let headerNonButtonPt = NSPoint(x: 48, y: 240 - 16 - 14)
            dispatchLeftClick(in: window, atWindowPoint: headerNonButtonPt)
            XCTAssertEqual(tracker.count, 1, "CodeCard header non-button area must toggle collapsible body once on macOS")

            let copyBtnPt = NSPoint(x: 410, y: 240 - 16 - 14)
            dispatchLeftClick(in: window, atWindowPoint: copyBtnPt)
            XCTAssertEqual(tracker.count, 1, "CodeCard Copy button must NOT toggle collapsible body")
        }

        // 3. DetailsBlockView summary button does NOT toggle collapsible body.
        do {
            let tracker = ToggleTracker()
            let (window, _) = makeHostedWindow(width: 460, height: 200) {
                VStack(alignment: .leading, spacing: 0) {
                    CollapsibleAssistantBody(isExpanded: true, onToggle: { tracker.count += 1 }) {
                        DetailsBlockView(summary: "More details", initiallyOpen: false) {
                            Text("Hidden content")
                        }
                    }
                    .frame(width: 420, alignment: .leading)
                    Spacer(minLength: 0)
                }
                .padding(16)
                .frame(width: 460, height: 200, alignment: .topLeading)
                .environment(hub)
                .environment(\.palette, Palette.dark)
            }
            defer { tearDownHostedWindow(window) }
            let detailsHeaderPt = NSPoint(x: 100, y: 200 - 16 - 18)
            dispatchLeftClick(in: window, atWindowPoint: detailsHeaderPt)
            XCTAssertEqual(tracker.count, 0, "DetailsBlockView summary button must NOT toggle collapsible body")
        }

        // 4. TableBlockView plain click toggles once.
        do {
            let tracker = ToggleTracker()
            let (window, _) = makeHostedWindow(width: 460, height: 240) {
                VStack(alignment: .leading, spacing: 0) {
                    CollapsibleAssistantBody(isExpanded: true, onToggle: { tracker.count += 1 }) {
                        TableBlockView(
                            headers: ["ColA", "ColB"],
                            aligns: [.left, .left],
                            rows: [["Val1", "Val2"]],
                            inlineBuilder: { text, _, _ in Text(text) }
                        )
                    }
                    .frame(width: 420, alignment: .leading)
                    Spacer(minLength: 0)
                }
                .padding(16)
                .frame(width: 460, height: 240, alignment: .topLeading)
                .environment(hub)
                .environment(\.palette, Palette.dark)
            }
            defer { tearDownHostedWindow(window) }
            let tablePt = NSPoint(x: 60, y: 240 - 16 - 24)
            dispatchLeftClick(in: window, atWindowPoint: tablePt)
            XCTAssertEqual(tracker.count, 1, "TableBlockView plain click must toggle collapsible body once on macOS")
        }

        // 5. MathBlockView plain click toggles once.
        do {
            let tracker = ToggleTracker()
            let (window, _) = makeHostedWindow(width: 460, height: 200) {
                VStack(alignment: .leading, spacing: 0) {
                    CollapsibleAssistantBody(isExpanded: true, onToggle: { tracker.count += 1 }) {
                        MathBlockView(expr: "E = mc^2", color: Palette.dark.text)
                    }
                    .frame(width: 420, alignment: .leading)
                    Spacer(minLength: 0)
                }
                .padding(16)
                .frame(width: 460, height: 200, alignment: .topLeading)
                .environment(hub)
                .environment(\.palette, Palette.dark)
            }
            defer { tearDownHostedWindow(window) }
            let mathPt = NSPoint(x: 50, y: 200 - 16 - 20)
            dispatchLeftClick(in: window, atWindowPoint: mathPt)
            XCTAssertEqual(tracker.count, 1, "MathBlockView plain click must toggle collapsible body once on macOS")
        }

        // 6. Explicit Expand button in collapsed state toggles ONCE (never double-toggles).
        do {
            let tracker = ToggleTracker()
            let (window, _) = makeHostedWindow(width: 460, height: 320) {
                VStack(alignment: .leading, spacing: 0) {
                    CollapsibleAssistantBody(isExpanded: false, onToggle: { tracker.count += 1 }) {
                        VStack(alignment: .leading, spacing: 6) {
                            ForEach(0..<16, id: \.self) { idx in
                                Text("Collapsed line \(idx)")
                            }
                        }
                    }
                    .frame(width: 420, alignment: .leading)
                    Spacer(minLength: 0)
                }
                .padding(16)
                .frame(width: 460, height: 320, alignment: .topLeading)
                .environment(hub)
                .environment(\.palette, Palette.dark)
            }
            defer { tearDownHostedWindow(window) }
            // Bottom-right corner of 240pt clamped box: x = 16 + 420 - 16 = 420, y = 320 - 16 - 240 + 10 = 74
            let expandBtnPt = NSPoint(x: 420, y: 320 - 16 - 240 + 10)
            dispatchLeftClick(in: window, atWindowPoint: expandBtnPt)
            XCTAssertEqual(tracker.count, 1, "Expand overlay button must toggle exactly once (never double-toggle)")
        }
    }

    func testCollabEntryRowCollapsibleBodyTogglesOnProseClick() {
        final class ToggleTracker {
            var expanded = false
            var count = 0
        }
        let tracker = ToggleTracker()
        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "dark", initialLangPref: "en")
        let longCollabText = (1...12).map { "Collab detail line \($0): synchronizing analysis across peer bots." }.joined(separator: "\n")
        let msg = ChatMessage(
            id: "collab-fold-1",
            botId: "alpha",
            sessionId: "ses-1",
            turn: 1,
            role: "bot_out",
            from: "bot:alpha",
            to: "bot:beta",
            text: longCollabText,
            media: nil,
            stage: nil,
            createdAt: "2026-12-26T10:00:00Z",
            tools: nil,
            durationMs: nil,
            costUsd: nil,
            contextTokens: nil,
            cacheReadTokens: nil,
            cacheWriteTokens: nil,
            cacheHitRate: nil,
            rotation: nil
        )

        struct CollabHarness: View {
            @State var expanded = false
            let msg: ChatMessage
            let tracker: ToggleTracker
            var body: some View {
                VStack(alignment: .leading, spacing: 0) {
                    CollabEntryRow(
                        msg: msg,
                        isOut: true,
                        senderId: "alpha",
                        senderIdx: 0,
                        senderObj: nil,
                        senderName: "Alpha",
                        targetName: "Beta",
                        accentInk: Palette.dark.accent,
                        surface: Palette.dark.card,
                        expanded: expanded,
                        onToggleExpand: {
                            tracker.count += 1
                            expanded.toggle()
                            tracker.expanded = expanded
                        },
                        onPreviewMedia: { _ in }
                    )
                    Spacer(minLength: 0)
                }
                .padding(16)
                .frame(width: 460, height: 520, alignment: .topLeading)
            }
        }

        let (window, host) = makeHostedWindow(width: 460, height: 520) {
            CollabHarness(msg: msg, tracker: tracker)
                .environment(hub)
                .environment(\.palette, Palette.dark)
        }
        defer { tearDownHostedWindow(window) }

        guard let proseTV = findSubviews(ofType: HubSelectableNSTextView.self, in: host).first else {
            XCTFail("Expected HubSelectableNSTextView inside CollabEntryRow")
            return
        }
        let clickPt = proseTV.convert(NSPoint(x: 20, y: 12), to: nil)
        dispatchLeftClick(in: window, atWindowPoint: clickPt)
        XCTAssertEqual(tracker.count, 1, "CollabEntryRow collapsed prose click must expand once")
        XCTAssertTrue(tracker.expanded)

        host.layoutSubtreeIfNeeded()
        let expandedTV = findSubviews(ofType: HubSelectableNSTextView.self, in: host).first ?? proseTV
        dispatchLeftClick(in: window, atWindowPoint: expandedTV.convert(NSPoint(x: 20, y: 12), to: nil))
        XCTAssertEqual(tracker.count, 2, "CollabEntryRow expanded prose click must collapse once")
        XCTAssertFalse(tracker.expanded)
    }

    func testEquatableTimelineRowAndComposerDockInvalidateOnDarkModeAndColorChange() {
        let userMsg = ChatMessage(
            id: "theme-switch-user-1",
            botId: "flint",
            sessionId: "ses-theme",
            turn: 1,
            role: "user",
            from: nil,
            to: nil,
            text: "Hello dark mode bubble",
            media: nil,
            stage: nil,
            createdAt: "2026-12-27T09:30:00Z",
            tools: nil,
            durationMs: nil,
            costUsd: nil,
            contextTokens: nil,
            cacheReadTokens: nil,
            cacheWriteTokens: nil,
            cacheHitRate: nil,
            rotation: nil
        )
        let cachedRow = CachedTimelineRow(entry: .message(userMsg), stampVisible: false, stampText: "", switchedSide: false)
        let actions = ChatRowActions()
        let uiMode = ResolvedUIMode(mode: "standard", showDeveloperSettings: false, chatDetail: "standard", chatFlags: [:], chatCustom: false, categories: [:], isOverridden: false, legacyAutoDetected: false)
        let lightPal = Palette.light.bot("flint", 4, custom: "#5b8bb5")
        let darkPal = Palette.dark.bot("flint", 4, custom: "#5b8bb5")
        let altDarkPal = Palette.dark.bot("flint", 4, custom: "#9a7bc0")

        let lightRow = EquatableTimelineRow(
            row: cachedRow,
            isDark: false,
            soft: lightPal.bubbleBg,
            bubbleText: lightPal.bubbleText,
            accentColor: lightPal.ink,
            botId: "flint",
            botName: "Flint",
            botColor: "#5b8bb5",
            parentColorHex: "#5b8bb5",
            inSidebar: false,
            hasLaterTurn: false,
            isBotBusy: false,
            deliveryStatus: .replied,
            isExpanded: false,
            isFlashing: false,
            flashVisible: false,
            lang: "en",
            uiMode: uiMode,
            showCtxStats: false,
            canForward: false,
            actions: actions
        )
        let lightRowCopy = EquatableTimelineRow(
            row: cachedRow,
            isDark: false,
            soft: lightPal.bubbleBg,
            bubbleText: lightPal.bubbleText,
            accentColor: lightPal.ink,
            botId: "flint",
            botName: "Flint",
            botColor: "#5b8bb5",
            parentColorHex: "#5b8bb5",
            inSidebar: false,
            hasLaterTurn: false,
            isBotBusy: false,
            deliveryStatus: .replied,
            isExpanded: false,
            isFlashing: false,
            flashVisible: false,
            lang: "en",
            uiMode: uiMode,
            showCtxStats: false,
            canForward: false,
            actions: actions
        )
        let defaultCanForwardRow = EquatableTimelineRow(
            row: cachedRow,
            isDark: false,
            soft: lightPal.bubbleBg,
            bubbleText: lightPal.bubbleText,
            accentColor: lightPal.ink,
            botId: "flint",
            botName: "Flint",
            botColor: "#5b8bb5",
            parentColorHex: "#5b8bb5",
            inSidebar: false,
            hasLaterTurn: false,
            isBotBusy: false,
            deliveryStatus: .replied,
            isExpanded: false,
            isFlashing: false,
            flashVisible: false,
            lang: "en",
            uiMode: uiMode,
            showCtxStats: false,
            actions: actions
        )
        let forwardableLightRow = EquatableTimelineRow(
            row: cachedRow,
            isDark: false,
            soft: lightPal.bubbleBg,
            bubbleText: lightPal.bubbleText,
            accentColor: lightPal.ink,
            botId: "flint",
            botName: "Flint",
            botColor: "#5b8bb5",
            parentColorHex: "#5b8bb5",
            inSidebar: false,
            hasLaterTurn: false,
            isBotBusy: false,
            deliveryStatus: .replied,
            isExpanded: false,
            isFlashing: false,
            flashVisible: false,
            lang: "en",
            uiMode: uiMode,
            showCtxStats: false,
            canForward: true,
            actions: actions
        )
        let darkRow = EquatableTimelineRow(
            row: cachedRow,
            isDark: true,
            soft: darkPal.bubbleBg,
            bubbleText: darkPal.bubbleText,
            accentColor: darkPal.ink,
            botId: "flint",
            botName: "Flint",
            botColor: "#5b8bb5",
            parentColorHex: "#5b8bb5",
            inSidebar: false,
            hasLaterTurn: false,
            isBotBusy: false,
            deliveryStatus: .replied,
            isExpanded: false,
            isFlashing: false,
            flashVisible: false,
            lang: "en",
            uiMode: uiMode,
            showCtxStats: false,
            canForward: false,
            actions: actions
        )
        let altSoftRow = EquatableTimelineRow(
            row: cachedRow,
            isDark: true,
            soft: altDarkPal.bubbleBg,
            bubbleText: altDarkPal.bubbleText,
            accentColor: altDarkPal.ink,
            botId: "flint",
            botName: "Flint",
            botColor: "#5b8bb5",
            parentColorHex: "#5b8bb5",
            inSidebar: false,
            hasLaterTurn: false,
            isBotBusy: false,
            deliveryStatus: .replied,
            isExpanded: false,
            isFlashing: false,
            flashVisible: false,
            lang: "en",
            uiMode: uiMode,
            showCtxStats: false,
            canForward: false,
            actions: actions
        )
        XCTAssertEqual(lightRow, lightRowCopy, "Identical timeline rows must remain equal")
        XCTAssertEqual(lightRow, defaultCanForwardRow, "EquatableTimelineRow.canForward must default to false")
        XCTAssertNotEqual(lightRow, forwardableLightRow, "Changing canForward must invalidate EquatableTimelineRow")
        XCTAssertNotEqual(lightRow, darkRow, "Switching light -> dark must invalidate EquatableTimelineRow so user bubble soft fill updates")
        XCTAssertNotEqual(darkRow, altSoftRow, "Changing soft/accent color must invalidate EquatableTimelineRow")

        var errText = ""
        var replyTo: MessageReplyTo? = nil
        let errBinding = Binding(get: { errText }, set: { errText = $0 })
        let replyBinding = Binding(get: { replyTo }, set: { replyTo = $0 })
        let lightDock = ChatComposerDockView(
            botId: "flint",
            name: "Flint",
            isBusy: false,
            inDesktopSidebar: false,
            isDark: false,
            pal: lightPal,
            commands: [],
            pendingDrop: nil,
            sendErr: errBinding,
            replyTo: replyBinding,
            actions: actions
        )
        let lightDockCopy = ChatComposerDockView(
            botId: "flint",
            name: "Flint",
            isBusy: false,
            inDesktopSidebar: false,
            isDark: false,
            pal: lightPal,
            commands: [],
            pendingDrop: nil,
            sendErr: errBinding,
            replyTo: replyBinding,
            actions: actions
        )
        let darkDock = ChatComposerDockView(
            botId: "flint",
            name: "Flint",
            isBusy: false,
            inDesktopSidebar: false,
            isDark: true,
            pal: darkPal,
            commands: [],
            pendingDrop: nil,
            sendErr: errBinding,
            replyTo: replyBinding,
            actions: actions
        )
        let altColorDock = ChatComposerDockView(
            botId: "flint",
            name: "Flint",
            isBusy: false,
            inDesktopSidebar: false,
            isDark: true,
            pal: altDarkPal,
            commands: [],
            pendingDrop: nil,
            sendErr: errBinding,
            replyTo: replyBinding,
            actions: actions
        )
        XCTAssertEqual(lightDock, lightDockCopy, "Identical composer docks must remain equal")
        XCTAssertNotEqual(lightDock, darkDock, "Switching light -> dark must invalidate ChatComposerDockView")
        XCTAssertNotEqual(darkDock, altColorDock, "Changing bot palette must invalidate ChatComposerDockView")

        let optA = ModelOptionRowView(
            identityKey: "row:claude:sonnet",
            title: "Sonnet",
            subtitle: nil,
            isSelected: true,
            insideDisclosure: false,
            showTopSeparator: false,
            corners: .single,
            accent: darkPal.accent,
            textColor: Palette.dark.text,
            muteColor: Palette.dark.mute,
            cardFill: Palette.dark.formCard,
            separatorColor: Palette.dark.s2,
            isDark: true,
            accessibilitySize: false,
            actionSignature: "claude|sonnet",
            onTap: {}
        )
        let optB = ModelOptionRowView(
            identityKey: "row:claude:sonnet",
            title: "Sonnet",
            subtitle: nil,
            isSelected: true,
            insideDisclosure: false,
            showTopSeparator: false,
            corners: .single,
            accent: altDarkPal.accent,
            textColor: Palette.dark.text,
            muteColor: Palette.dark.mute,
            cardFill: Palette.dark.formCard,
            separatorColor: Palette.dark.s2,
            isDark: true,
            accessibilitySize: false,
            actionSignature: "claude|sonnet",
            onTap: {}
        )
        XCTAssertNotEqual(optA, optB, "Changing bot accent color must invalidate ModelOptionRowView")
    }

    func testEquatableTimelineRowInvalidatesOnShowDeliveryStatusChange() {
        let userMsg = ChatMessage(
            id: "delivery-status-vis-1",
            botId: "flint",
            sessionId: "ses-status",
            turn: 1,
            role: "user",
            from: nil,
            to: nil,
            text: "Consecutive user message",
            media: nil,
            stage: nil,
            createdAt: "2026-12-30T12:00:00Z",
            tools: nil,
            durationMs: nil,
            costUsd: nil,
            contextTokens: nil,
            cacheReadTokens: nil,
            cacheWriteTokens: nil,
            cacheHitRate: nil,
            rotation: nil
        )
        let cachedRow = CachedTimelineRow(entry: .message(userMsg), stampVisible: false, stampText: "", switchedSide: false)
        let actions = ChatRowActions()
        let uiMode = ResolvedUIMode(mode: "standard", showDeveloperSettings: false, chatDetail: "standard", chatFlags: [:], chatCustom: false, categories: [:], isOverridden: false, legacyAutoDetected: false)
        let pal = Palette.light.bot("flint", 4, custom: "#5b8bb5")

        let defaultRow = EquatableTimelineRow(
            row: cachedRow,
            isDark: false,
            soft: pal.bubbleBg,
            bubbleText: pal.bubbleText,
            accentColor: pal.ink,
            botId: "flint",
            botName: "Flint",
            botColor: "#5b8bb5",
            parentColorHex: "#5b8bb5",
            inSidebar: false,
            hasLaterTurn: false,
            isBotBusy: false,
            deliveryStatus: .replied,
            isExpanded: false,
            isFlashing: false,
            flashVisible: false,
            lang: "en",
            uiMode: uiMode,
            showCtxStats: false,
            canForward: false,
            actions: actions
        )
        let visibleRow = EquatableTimelineRow(
            row: cachedRow,
            isDark: false,
            soft: pal.bubbleBg,
            bubbleText: pal.bubbleText,
            accentColor: pal.ink,
            botId: "flint",
            botName: "Flint",
            botColor: "#5b8bb5",
            parentColorHex: "#5b8bb5",
            inSidebar: false,
            hasLaterTurn: false,
            isBotBusy: false,
            deliveryStatus: .replied,
            showDeliveryStatus: true,
            isExpanded: false,
            isFlashing: false,
            flashVisible: false,
            lang: "en",
            uiMode: uiMode,
            showCtxStats: false,
            canForward: false,
            actions: actions
        )
        let hiddenRow = EquatableTimelineRow(
            row: cachedRow,
            isDark: false,
            soft: pal.bubbleBg,
            bubbleText: pal.bubbleText,
            accentColor: pal.ink,
            botId: "flint",
            botName: "Flint",
            botColor: "#5b8bb5",
            parentColorHex: "#5b8bb5",
            inSidebar: false,
            hasLaterTurn: false,
            isBotBusy: false,
            deliveryStatus: .replied,
            showDeliveryStatus: false,
            isExpanded: false,
            isFlashing: false,
            flashVisible: false,
            lang: "en",
            uiMode: uiMode,
            showCtxStats: false,
            canForward: false,
            actions: actions
        )

        XCTAssertEqual(defaultRow, visibleRow, "EquatableTimelineRow.showDeliveryStatus must default to true")
        XCTAssertNotEqual(visibleRow, hiddenRow, "Changing showDeliveryStatus must invalidate EquatableTimelineRow")
    }

    @Observable
    final class ThemeToggleModel {
        var isDark = false
    }

    func testEquatableTimelineRowRerendersUserBubbleDarkFillAfterThemeSwitch() {
        struct LiveThemeSwitchHarness: View {
            var model: ThemeToggleModel
            let row: CachedTimelineRow
            let uiMode: ResolvedUIMode
            let actions: ChatRowActions
            var body: some View {
                let palette = Palette.resolved(dark: model.isDark)
                let pal = palette.bot("flint", 4, custom: "#5b8bb5")
                VStack(alignment: .leading, spacing: 0) {
                    EquatableTimelineRow(
                        row: row,
                        isDark: palette.dark,
                        soft: pal.bubbleBg,
                        bubbleText: pal.bubbleText,
                        accentColor: pal.ink,
                        botId: "flint",
                        botName: "Flint",
                        botColor: "#5b8bb5",
                        parentColorHex: "#5b8bb5",
                        inSidebar: false,
                        hasLaterTurn: false,
                        isBotBusy: false,
                        deliveryStatus: .replied,
                        isExpanded: false,
                        isFlashing: false,
                        flashVisible: false,
                        lang: "en",
                        uiMode: uiMode,
                        showCtxStats: false,
                        canForward: false,
                        actions: actions
                    )
                    .equatable()
                    Spacer(minLength: 0)
                }
                .padding(16)
                .frame(width: 420, height: 140, alignment: .topLeading)
                .background(palette.page)
                .environment(\.palette, palette)
                .environment(\.colorScheme, model.isDark ? .dark : .light)
            }
        }

        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "light", initialLangPref: "en")
        let router = Router(persistSelectedBot: false)
        let model = ThemeToggleModel()
        let userMsg = ChatMessage(
            id: "live-theme-user-1",
            botId: "flint",
            sessionId: "ses-live-theme",
            turn: 1,
            role: "user",
            from: nil,
            to: nil,
            text: "Test user bubble dark mode fill update",
            media: nil,
            stage: nil,
            createdAt: "2026-12-27T09:31:00Z",
            tools: nil,
            durationMs: nil,
            costUsd: nil,
            contextTokens: nil,
            cacheReadTokens: nil,
            cacheWriteTokens: nil,
            cacheHitRate: nil,
            rotation: nil
        )
        let row = CachedTimelineRow(entry: .message(userMsg), stampVisible: false, stampText: "", switchedSide: false)
        let uiMode = ResolvedUIMode(mode: "standard", showDeveloperSettings: false, chatDetail: "standard", chatFlags: [:], chatCustom: false, categories: [:], isOverridden: false, legacyAutoDetected: false)
        let actions = ChatRowActions()

        let (window, host) = makeHostedWindow(width: 420, height: 140) {
            LiveThemeSwitchHarness(model: model, row: row, uiMode: uiMode, actions: actions)
                .environment(hub)
                .environment(router)
        }
        defer { tearDownHostedWindow(window) }

        func sampleBubbleFillLuminance() -> Double {
            host.layoutSubtreeIfNeeded()
            window.displayIfNeeded()
            RunLoop.main.run(until: Date().addingTimeInterval(0.08))
            let bounds = host.bounds
            guard let rep = host.bitmapImageRepForCachingDisplay(in: bounds) else {
                XCTFail("Failed to allocate bitmap rep for theme switch test")
                return -1
            }
            host.cacheDisplay(in: bounds, to: rep)
            // Sample near the trailing edge of the user bubble padding (top-right inside 16pt outer padding)
            let sx = Int((bounds.width - 24) * Double(rep.pixelsWide) / Double(bounds.width))
            let sy = Int(26.0 * Double(rep.pixelsHigh) / Double(bounds.height))
            guard let color = rep.colorAt(x: max(0, min(rep.pixelsWide - 1, sx)), y: max(0, min(rep.pixelsHigh - 1, sy)))?.usingColorSpace(.sRGB) else {
                XCTFail("Failed to sample bubble pixel color")
                return -1
            }
            return 0.2126 * Double(color.redComponent) + 0.7152 * Double(color.greenComponent) + 0.0722 * Double(color.blueComponent)
        }

        let lightLum = sampleBubbleFillLuminance()
        XCTAssertGreaterThan(lightLum, 0.70, "Light mode user bubble background should be bright pastel (got lum=\(lightLum))")

        model.isDark = true
        let darkLum = sampleBubbleFillLuminance()
        XCTAssertLessThan(darkLum, 0.55, "Dark mode user bubble background must switch to vivid dark OKLCH fill immediately (got lum=\(darkLum))")
        XCTAssertGreaterThan(lightLum - darkLum, 0.30, "Light vs dark user bubble luminance delta should reflect immediate re-render (light=\(lightLum), dark=\(darkLum))")
    }

    @Observable
    final class ScrollNavModel {
        var showSecondary = false
        var expanded = false
        var input = ""
        var toggleCount = 0
    }

    func testExpandButtonOverCodeCardAndOverflowClipAndAfterFormAndSecondaryPage() {
        final class Tracker {
            var expandCount = 0
            var belowBtnCount = 0
        }
        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "dark", initialLangPref: "en")
        let router = Router(persistSelectedBot: false)

        // Case A: CodeCard occupies the bottom-right region behind the collapsed "Expand" button inside ScrollView.
        do {
            let tracker = Tracker()
            let codeMarkdown = """
            Intro paragraph above code block.

            ```swift
            \( (1...24).map { "let lineNumber\($0) = \"some long swift code line value number \($0) padding padding padding padding\"" }.joined(separator: "\n") )
            ```
            """
            let (window, _) = makeHostedWindow(width: 460, height: 420) {
                ScrollView(.vertical) {
                    VStack(alignment: .leading, spacing: 12) {
                        CollapsibleAssistantBody(isExpanded: false, onToggle: { tracker.expandCount += 1 }) {
                            MarkdownText(text: codeMarkdown)
                        }
                        .frame(width: 420, alignment: .leading)
                        Button("BelowButton") { tracker.belowBtnCount += 1 }
                            .frame(width: 200, height: 32)
                        Spacer(minLength: 0)
                    }
                    .padding(16)
                }
                .frame(width: 460, height: 420, alignment: .topLeading)
                .environment(hub)
                .environment(router)
                .environment(\.palette, Palette.dark)
            }
            defer { tearDownHostedWindow(window) }

            let expandPt = NSPoint(x: 420, y: 420 - 16 - 240 + 10)
            dispatchLeftClick(in: window, atWindowPoint: expandPt)
            XCTAssertEqual(tracker.expandCount, 1, "Clicking Expand over CodeCard inside ScrollView must toggle once")

            let belowPt = NSPoint(x: 80, y: 420 - 16 - 240 - 12 - 16)
            dispatchLeftClick(in: window, atWindowPoint: belowPt)
            XCTAssertEqual(tracker.belowBtnCount, 1, "Button below collapsed CodeCard must remain clickable")
        }

        // Case B: Tall prose HubSelectableNSTextView with active selection + links under the Expand button.
        do {
            let tracker = Tracker()
            let linkLine = "[link-spanning-entire-width-to-reach-bottom-right-expand-button-area-here](https://example.com/hit)"
            let tallProse = (1...25).map { _ in linkLine }.joined(separator: "\n")
            let (window, host) = makeHostedWindow(width: 460, height: 460) {
                ScrollView(.vertical) {
                    VStack(alignment: .leading, spacing: 12) {
                        CollapsibleAssistantBody(isExpanded: false, onToggle: { tracker.expandCount += 1 }) {
                            MarkdownText(text: tallProse)
                        }
                        .frame(width: 420, alignment: .leading)
                        Button("BelowProseButton") { tracker.belowBtnCount += 1 }
                            .frame(width: 200, height: 32)
                        Spacer(minLength: 0)
                    }
                    .padding(16)
                }
                .frame(width: 460, height: 460, alignment: .topLeading)
                .environment(hub)
                .environment(router)
                .environment(\.palette, Palette.dark)
            }
            defer { tearDownHostedWindow(window) }

            if let tv = findSubviews(ofType: HubSelectableNSTextView.self, in: host).first {
                tv.setSelectedRange(NSRange(location: 0, length: 12))
            }
            let expandPt = NSPoint(x: 420, y: 460 - 16 - 240 + 10)
            dispatchLeftClick(in: window, atWindowPoint: expandPt)
            XCTAssertEqual(tracker.expandCount, 1, "Clicking Expand over tall prose with selection & links must toggle once")

            let belowPt = NSPoint(x: 80, y: 460 - 16 - 240 - 12 - 16)
            dispatchLeftClick(in: window, atWindowPoint: belowPt)
            XCTAssertEqual(tracker.belowBtnCount, 1, "Button below collapsed tall prose must not be intercepted")
        }

        // Case C: TableBlockView with links behind the Expand button.
        do {
            let tracker = Tracker()
            let tableWithLinks = "Intro\n\n" + "| A | B | C |\n|---|---|---|\n" + (1...14).map { "| [r\($0)a](https://example.com) | [r\($0)b](https://example.com) | [r\($0)c](https://example.com) |" }.joined(separator: "\n")
            let (window, _) = makeHostedWindow(width: 460, height: 420) {
                ScrollView(.vertical) {
                    VStack(alignment: .leading, spacing: 12) {
                        CollapsibleAssistantBody(isExpanded: false, onToggle: { tracker.expandCount += 1 }) {
                            MarkdownText(text: tableWithLinks)
                        }
                        .frame(width: 420, alignment: .leading)
                        Spacer(minLength: 0)
                    }
                    .padding(16)
                }
                .frame(width: 460, height: 420, alignment: .topLeading)
                .environment(hub)
                .environment(router)
                .environment(\.palette, Palette.dark)
            }
            defer { tearDownHostedWindow(window) }

            let expandPt = NSPoint(x: 420, y: 420 - 16 - 240 + 10)
            dispatchLeftClick(in: window, atWindowPoint: expandPt)
            XCTAssertEqual(tracker.expandCount, 1, "Clicking Expand over TableBlockView with links must toggle once")
        }

        // Case D: Inside ScrollView with a TextField form card and secondary page round-trip.
        do {
            let model = ScrollNavModel()
            let tallProse = (1...30).map { "Scrollable prose line \($0): checking click after form focus and secondary page return." }.joined(separator: "\n")

            struct ScrollFormSubpageHarness: View {
                @Bindable var model: ScrollNavModel
                let markdown: String
                var body: some View {
                    Group {
                        if model.showSecondary {
                            VStack {
                                Text("Secondary Page")
                                TextField("Subpage field", text: $model.input)
                            }
                            .frame(maxWidth: .infinity, maxHeight: .infinity)
                        } else {
                            ScrollView(.vertical) {
                                VStack(alignment: .leading, spacing: 12) {
                                    CollapsibleAssistantBody(isExpanded: model.expanded, onToggle: {
                                        model.toggleCount += 1
                                        model.expanded.toggle()
                                    }) {
                                        MarkdownText(text: markdown)
                                    }
                                    .frame(width: 420, alignment: .leading)
                                    TextField("Form field", text: $model.input)
                                        .frame(width: 300, height: 28)
                                }
                                .padding(16)
                            }
                        }
                    }
                    .frame(width: 460, height: 500, alignment: .topLeading)
                }
            }

            let (window, host) = makeHostedWindow(width: 460, height: 500) {
                ScrollFormSubpageHarness(model: model, markdown: tallProse)
                    .environment(hub)
                    .environment(router)
                    .environment(\.palette, Palette.dark)
            }
            defer { tearDownHostedWindow(window) }

            if let tf = findSubviews(ofType: NSTextField.self, in: host).first {
                window.makeFirstResponder(tf)
                RunLoop.main.run(until: Date().addingTimeInterval(0.05))
            }
            model.showSecondary = true
            RunLoop.main.run(until: Date().addingTimeInterval(0.08))
            model.showSecondary = false
            host.layoutSubtreeIfNeeded()
            RunLoop.main.run(until: Date().addingTimeInterval(0.08))

            let expandPt = NSPoint(x: 420, y: 500 - 16 - 240 + 10)
            dispatchLeftClick(in: window, atWindowPoint: expandPt)
            XCTAssertEqual(model.toggleCount, 1, "Expand button after form + secondary page return must toggle once")
            XCTAssertTrue(model.expanded, "Bubble must expand after form + secondary page return")
        }
    }

    func testSyntheticClickRecoversFromStuckSwiftUIGestureRecognizer() {
        final class Tracker {
            var count = 0
        }
        let buttonPt = NSPoint(x: 80, y: 460 - 16 - 16)

        // 1. Same-window recovery: an unmatched mouseDown leaves SwiftUI.AppKitGestureRecognizer in .began,
        //    and dispatchLeftClick must reset it so the subsequent Button click is never swallowed.
        do {
            let tracker = Tracker()
            let (window, _) = makeHostedWindow(width: 460, height: 460) {
                ScrollView(.vertical) {
                    VStack(alignment: .leading, spacing: 12) {
                        Button("BelowProseButton") { tracker.count += 1 }
                            .frame(width: 200, height: 32)
                        Spacer(minLength: 0)
                    }
                    .padding(16)
                }
                .frame(width: 460, height: 460, alignment: .topLeading)
            }
            defer { tearDownHostedWindow(window) }

            let stuckEventNumber = Self.nextSyntheticEventNumber
            Self.nextSyntheticEventNumber += 1
            if let unmatchedDown = NSEvent.mouseEvent(
                with: .leftMouseDown,
                location: buttonPt,
                modifierFlags: [],
                timestamp: ProcessInfo.processInfo.systemUptime,
                windowNumber: window.windowNumber,
                context: nil,
                eventNumber: stuckEventNumber,
                clickCount: 1,
                pressure: 1.0
            ) {
                window.sendEvent(unmatchedDown)
            }
            XCTAssertTrue(
                collectGestureRecognizers(in: window).contains { $0.state == .began },
                "Expected unmatched mouseDown to leave a gesture recognizer in .began"
            )

            dispatchLeftClick(in: window, atWindowPoint: buttonPt)
            XCTAssertEqual(tracker.count, 1, "dispatchLeftClick must recover from a stuck .began gesture recognizer")
            XCTAssertTrue(
                collectGestureRecognizers(in: window).allSatisfy { $0.state == .possible },
                "All gesture recognizers must settle back to .possible after dispatchLeftClick"
            )

            // Leave a recognizer stuck again right before teardown to verify cross-window isolation.
            let orphanEventNumber = Self.nextSyntheticEventNumber
            Self.nextSyntheticEventNumber += 1
            if let orphanDown = NSEvent.mouseEvent(
                with: .leftMouseDown,
                location: buttonPt,
                modifierFlags: [],
                timestamp: ProcessInfo.processInfo.systemUptime,
                windowNumber: window.windowNumber,
                context: nil,
                eventNumber: orphanEventNumber,
                clickCount: 1,
                pressure: 1.0
            ) {
                window.sendEvent(orphanDown)
            }
        }

        // 2. Cross-window recovery: tearDownHostedWindow must clear AppKit's gesture environment so a fresh window's Button still fires.
        do {
            let tracker = Tracker()
            let (window, _) = makeHostedWindow(width: 460, height: 460) {
                ScrollView(.vertical) {
                    VStack(alignment: .leading, spacing: 12) {
                        Button("BelowProseButton") { tracker.count += 1 }
                            .frame(width: 200, height: 32)
                        Spacer(minLength: 0)
                    }
                    .padding(16)
                }
                .frame(width: 460, height: 460, alignment: .topLeading)
            }
            defer { tearDownHostedWindow(window) }

            dispatchLeftClick(in: window, atWindowPoint: buttonPt)
            XCTAssertEqual(tracker.count, 1, "Fresh window Button click must not be blocked by previous window teardown")
        }
    }

    func testSelectableTextViewClearsSelectionOnResignAndIgnoresStaleCurrentEvent() {
        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "dark", initialLangPref: "en")
        let model = ScrollNavModel()
        let tallProse = (1...24).map { "Selectable prose line \($0): checking focus handoff from form fields." }.joined(separator: "\n")

        struct SelectionFocusHarness: View {
            @Bindable var model: ScrollNavModel
            let markdown: String
            var body: some View {
                VStack(alignment: .leading, spacing: 12) {
                    CollapsibleAssistantBody(isExpanded: model.expanded, onToggle: {
                        model.toggleCount += 1
                        model.expanded.toggle()
                    }) {
                        MarkdownText(text: markdown)
                    }
                    .frame(width: 420, alignment: .leading)
                    TextField("Inline form field", text: $model.input)
                        .frame(width: 300, height: 28)
                    Spacer(minLength: 0)
                }
                .padding(16)
                .frame(width: 460, height: 420, alignment: .topLeading)
            }
        }

        let (window, host) = makeHostedWindow(width: 460, height: 420) {
            SelectionFocusHarness(model: model, markdown: tallProse)
                .environment(hub)
                .environment(\.palette, Palette.dark)
        }
        defer { tearDownHostedWindow(window) }

        guard let tv = findSubviews(ofType: HubSelectableNSTextView.self, in: host).first,
              let tf = findSubviews(ofType: NSTextField.self, in: host).first else {
            XCTFail("Expected HubSelectableNSTextView and NSTextField in SelectionFocusHarness")
            return
        }

        // 1. Select text in the prose view, then move focus to the form field (resigning first responder).
        window.makeFirstResponder(tv)
        tv.setSelectedRange(NSRange(location: 0, length: 14))
        XCTAssertGreaterThan(tv.selectedRange().length, 0)
        window.makeFirstResponder(tf)
        XCTAssertEqual(tv.selectedRange().length, 0, "Resigning first responder to a form field must clear stale text selection")

        // 2. Clicking the prose view after returning from the form field must toggle on the very first click.
        let prosePt = tv.convert(NSPoint(x: 24, y: 14), to: nil)
        dispatchLeftClick(in: window, atWindowPoint: prosePt)
        XCTAssertEqual(model.toggleCount, 1, "First plain click after form focus must expand collapsed bubble")
        XCTAssertTrue(model.expanded)

        // 3. resolvedMouseUpPoint must ignore non-mouse events or events from other windows.
        let downPt = NSPoint(x: 120, y: 40)
        let nonMouse = NSEvent.otherEvent(
            with: .applicationDefined,
            location: .zero,
            modifierFlags: [],
            timestamp: ProcessInfo.processInfo.systemUptime,
            windowNumber: window.windowNumber,
            context: nil,
            subtype: 0,
            data1: 0,
            data2: 0
        )
        XCTAssertEqual(
            HubSelectableNSTextView.resolvedMouseUpPoint(in: tv, downPoint: downPt, currentEvent: nonMouse),
            downPt,
            "Non-mouse currentEvent must not fabricate a bogus drag distance"
        )
        let foreignWindowUp = NSEvent.mouseEvent(
            with: .leftMouseUp,
            location: .zero,
            modifierFlags: [],
            timestamp: ProcessInfo.processInfo.systemUptime,
            windowNumber: window.windowNumber + 999,
            context: nil,
            eventNumber: 1,
            clickCount: 1,
            pressure: 0
        )
        XCTAssertEqual(
            HubSelectableNSTextView.resolvedMouseUpPoint(in: tv, downPoint: downPt, currentEvent: foreignWindowUp),
            downPt,
            "Mouse-up from a different window (e.g. closed sheet/popover) must not fabricate a bogus drag distance"
        )
    }

    func testChatBubbleRowLayoutRemeasuresWhenSiblingCollapsibleControlsToggleAfterFormFocus() {
        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "dark", initialLangPref: "en")
        let model = ScrollNavModel()
        let agentMsg = ChatMessage(
            id: "agent-reply-toggle-1",
            botId: "alpha",
            sessionId: "ses-1",
            turn: 1,
            role: "agent_reply",
            from: nil,
            to: nil,
            text: (1...8).map { "Agent step detail line \($0) expanding inside ChatBubbleRowLayout." }.joined(separator: "\n"),
            media: nil,
            stage: nil,
            createdAt: "2026-12-26T10:00:00Z",
            tools: ["read_file"],
            durationMs: 1400,
            costUsd: nil,
            contextTokens: nil,
            cacheReadTokens: nil,
            cacheWriteTokens: nil,
            cacheHitRate: nil,
            rotation: nil
        )

        struct SiblingControlsHarness: View {
            @Bindable var model: ScrollNavModel
            let msg: ChatMessage
            var body: some View {
                ScrollView(.vertical) {
                    VStack(alignment: .leading, spacing: 12) {
                        AgentReplyBubble(msg: msg, botId: "alpha")
                        DetailsBlockView(summary: "Expandable section", initiallyOpen: false) {
                            Text("Hidden details body line 1\nHidden details body line 2\nHidden details body line 3")
                        }
                        TextField("Form field", text: $model.input)
                            .frame(width: 300, height: 28)
                    }
                    .padding(16)
                    .frame(width: 440, alignment: .leading)
                }
                .frame(width: 460, height: 420, alignment: .topLeading)
            }
        }

        let (window, host) = makeHostedWindow(width: 460, height: 420) {
            SiblingControlsHarness(model: model, msg: agentMsg)
                .environment(hub)
                .environment(\.palette, Palette.dark)
        }
        defer { tearDownHostedWindow(window) }

        if let tf = findSubviews(ofType: NSTextField.self, in: host).first {
            window.makeFirstResponder(tf)
            RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        }

        // Click AgentReplyBubble header pill at top of ScrollView.
        XCTAssertFalse(hub.expandedAgentReplyIds.contains(agentMsg.id))
        let agentPillPt = NSPoint(x: 90, y: 420 - 16 - 14)
        dispatchLeftClick(in: window, atWindowPoint: agentPillPt)
        XCTAssertTrue(hub.expandedAgentReplyIds.contains(agentMsg.id), "AgentReplyBubble must expand cleanly inside ScrollView after form focus")

        host.layoutSubtreeIfNeeded()
        let expandedTV = findSubviews(ofType: HubSelectableNSTextView.self, in: host).first
        XCTAssertNotNil(expandedTV, "AgentReplyBubble body must be laid out when expanded")
        XCTAssertGreaterThan(expandedTV?.frame.height ?? 0, 60, "ChatBubbleRowLayout must re-measure to expanded height without stale cache")

        // Click again to collapse.
        dispatchLeftClick(in: window, atWindowPoint: agentPillPt)
        XCTAssertFalse(hub.expandedAgentReplyIds.contains(agentMsg.id), "AgentReplyBubble must collapse cleanly on second click")
    }

    func testHubStoreExpandedBubbleIdsSurvivesViewRecreation() {
        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "dark", initialLangPref: "en")
        hub.expandedBubbleIds.insert("msg-long-42")
        XCTAssertTrue(hub.expandedBubbleIds.contains("msg-long-42"))
        hub.expandedBubbleIds.remove("msg-long-42")
        XCTAssertFalse(hub.expandedBubbleIds.contains("msg-long-42"))
    }

    func testLongUserMessageBubbleClampsHeightAndTogglesOnPlainClick() {
        let longUserText = (1...24).map { "User log line \($0): detailed repro context for long user bubble folding." }.joined(separator: "\n")
        let userMsg = ChatMessage(
            id: "xctest-fold-user-1",
            botId: "alpha",
            sessionId: "ses-fold",
            turn: 1,
            role: "user",
            from: nil,
            to: nil,
            text: longUserText,
            media: nil,
            stage: nil,
            createdAt: "2026-12-28T10:15:00Z",
            tools: nil,
            durationMs: nil,
            costUsd: nil,
            contextTokens: nil,
            cacheReadTokens: nil,
            cacheWriteTokens: nil,
            cacheHitRate: nil,
            rotation: nil
        )
        XCTAssertTrue(ChatBubbleFold.shouldCollapse(role: userMsg.role, text: userMsg.body, isLive: false))

        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "dark", initialLangPref: "en")
        let router = Router(persistSelectedBot: false)
        let maxBody = CGFloat(ChatBubbleFold.collapsedMaxHeight)
        // Bubble chrome budget: vPad (20pt) + read receipt footer (~22pt + 6pt spacing)
        let maxBubbleHeight = maxBody + 64

        for (palette, palName) in [(Palette.light, "light"), (Palette.dark, "dark")] {
            let botPal = palette.bot("alpha", 0, custom: "#5b8bb5")
            for (width, compact, label) in [(CGFloat(700), false, "desktop"), (CGFloat(375), true, "compact")] {
                let collapsedHost = NSHostingView(
                    rootView: MessageBubble(
                        msg: userMsg,
                        soft: botPal.bubbleBg,
                        bubbleText: botPal.bubbleText,
                        botId: "alpha",
                        botName: "Alpha",
                        isExpanded: false
                    )
                    .frame(width: width, alignment: .trailing)
                    .environment(hub)
                    .environment(router)
                    .environment(\.palette, palette)
                    .environment(\.hubCompact, compact)
                )
                collapsedHost.frame = NSRect(x: 0, y: 0, width: width, height: 1400)
                collapsedHost.layoutSubtreeIfNeeded()
                let collapsedH = collapsedHost.fittingSize.height

                let expandedHost = NSHostingView(
                    rootView: MessageBubble(
                        msg: userMsg,
                        soft: botPal.bubbleBg,
                        bubbleText: botPal.bubbleText,
                        botId: "alpha",
                        botName: "Alpha",
                        isExpanded: true
                    )
                    .frame(width: width, alignment: .trailing)
                    .environment(hub)
                    .environment(router)
                    .environment(\.palette, palette)
                    .environment(\.hubCompact, compact)
                )
                expandedHost.frame = NSRect(x: 0, y: 0, width: width, height: 1400)
                expandedHost.layoutSubtreeIfNeeded()
                let expandedH = expandedHost.fittingSize.height

                XCTAssertGreaterThanOrEqual(collapsedH, maxBody, "\(palName)/\(label): collapsed user bubble too small (\(collapsedH))")
                XCTAssertLessThanOrEqual(collapsedH, maxBubbleHeight, "\(palName)/\(label): collapsed user bubble exceeded budget (\(collapsedH) > \(maxBubbleHeight))")
                XCTAssertGreaterThan(expandedH, collapsedH + 140, "\(palName)/\(label): expanded user bubble must grow (\(collapsedH) -> \(expandedH))")
            }
        }

        // Verify real macOS plain click on HubSelectablePlainText inside user MessageBubble toggles once,
        // and clicking with active text selection does NOT toggle.
        final class ToggleTracker {
            var expanded = false
            var count = 0
        }
        let tracker = ToggleTracker()
        let darkPal = Palette.dark.bot("alpha", 0, custom: "#5b8bb5")

        struct UserFoldHarness: View {
            @State var expanded = false
            let msg: ChatMessage
            let pal: BotPalette
            let tracker: ToggleTracker
            var body: some View {
                VStack(alignment: .trailing, spacing: 0) {
                    MessageBubble(
                        msg: msg,
                        soft: pal.bubbleBg,
                        bubbleText: pal.bubbleText,
                        botId: "alpha",
                        botName: "Alpha",
                        isExpanded: expanded,
                        onToggleExpand: {
                            tracker.count += 1
                            expanded.toggle()
                            tracker.expanded = expanded
                        }
                    )
                    Spacer(minLength: 0)
                }
                .padding(16)
                .frame(width: 460, height: 700, alignment: .topTrailing)
            }
        }

        let (window, host) = makeHostedWindow(width: 460, height: 700) {
            UserFoldHarness(msg: userMsg, pal: darkPal, tracker: tracker)
                .environment(hub)
                .environment(router)
                .environment(\.palette, Palette.dark)
        }
        defer { tearDownHostedWindow(window) }

        guard let userTV = findSubviews(ofType: HubSelectableNSTextView.self, in: host).first else {
            XCTFail("Expected HubSelectableNSTextView inside collapsible user MessageBubble")
            return
        }
        dispatchLeftClick(in: window, atWindowPoint: userTV.convert(NSPoint(x: 16, y: 12), to: nil))
        XCTAssertEqual(tracker.count, 1, "Collapsed user bubble plain click must expand once")
        XCTAssertTrue(tracker.expanded)

        host.layoutSubtreeIfNeeded()
        let expandedTV = findSubviews(ofType: HubSelectableNSTextView.self, in: host).first ?? userTV
        dispatchLeftClick(in: window, atWindowPoint: expandedTV.convert(NSPoint(x: 16, y: 12), to: nil))
        XCTAssertEqual(tracker.count, 2, "Expanded user bubble plain click must collapse once")
        XCTAssertFalse(tracker.expanded)

        host.layoutSubtreeIfNeeded()
        let activeTV = findSubviews(ofType: HubSelectableNSTextView.self, in: host).first ?? userTV
        activeTV.setSelectedRange(NSRange(location: 0, length: 6))
        dispatchLeftClick(in: window, atWindowPoint: activeTV.convert(NSPoint(x: 16, y: 12), to: nil))
        XCTAssertEqual(tracker.count, 2, "Clicking user bubble with active selection must not toggle fold")
        XCTAssertFalse(tracker.expanded)
    }

    func testComposerPredictionLogicAndSSEDecode() throws {
        var bots = [
            BotStatus(
                id: "alpha",
                name: "Alpha",
                busy: false,
                queued: 0,
                session: SessionRecord(id: "ses_1", sessionId: "ses_1")
            )
        ]

        // 1. SSE decode of composer_prediction event
        let raw = Data(#"{"seq":42,"type":"composer_prediction","botId":"alpha","payload":{"botId":"alpha","sessionId":"ses_1","messageId":"msg_2","text":"先部署 staging 验证","epoch":5}}"#.utf8)
        let frame = SSEEventDecoder.decode(event: "composer_prediction", rawData: raw, decoder: JSONDecoder())
        guard case let .composerPrediction(pred) = frame?.event else {
            return XCTFail("expected composerPrediction SSE event, got \(String(describing: frame?.event))")
        }
        XCTAssertEqual(pred.botId, "alpha")
        XCTAssertEqual(pred.text, "先部署 staging 验证")
        XCTAssertEqual(pred.epoch, 5)

        // 2. Apply event & resolve only when empty, enabled, idle, and matching latest assistant msg
        XCTAssertTrue(ComposerPredictionLogic.applyEvent(pred, to: &bots))
        let asstMsg = ChatMessage(id: "msg_2", botId: "alpha", sessionId: "ses_1", role: "assistant", text: "Deploy staging or prod?")
        XCTAssertEqual(
            ComposerPredictionLogic.resolve(
                enabled: true, bot: bots[0], draft: "", attachmentCount: 0,
                isBusy: false, queuedCount: 0, voiceBusy: false, latestVisibleMessage: asstMsg
            ),
            "先部署 staging 验证"
        )
        XCTAssertEqual(
            ComposerPredictionLogic.resolve(
                enabled: false, bot: bots[0], draft: "", attachmentCount: 0,
                isBusy: false, queuedCount: 0, voiceBusy: false, latestVisibleMessage: asstMsg
            ),
            ""
        )
        XCTAssertEqual(
            ComposerPredictionLogic.resolve(
                enabled: true, bot: bots[0], draft: "a", attachmentCount: 0,
                isBusy: false, queuedCount: 0, voiceBusy: false, latestVisibleMessage: asstMsg
            ),
            ""
        )

        // 3. Stale lower epoch ignored; newer empty prediction clears; user message clears
        let stale = ComposerPrediction(botId: "alpha", sessionId: "ses_1", messageId: "msg_1", text: "old", epoch: 4)
        XCTAssertFalse(ComposerPredictionLogic.applyEvent(stale, to: &bots))
        XCTAssertEqual(bots[0].composerPrediction?.text, "先部署 staging 验证")

        let userMsg = ChatMessage(id: "msg_3", botId: "alpha", sessionId: "ses_1", role: "user", text: "go ahead")
        XCTAssertTrue(ComposerPredictionLogic.clearStaleOnMessage(userMsg, in: &bots))
        XCTAssertNil(bots[0].composerPrediction)

        // 4. Optimistic dismiss + epoch guard prevents stale bot_status / SSE resurrection
        var epochs: [String: UInt64] = [:]
        XCTAssertTrue(ComposerPredictionLogic.applyEvent(pred, to: &bots, epochs: &epochs))
        XCTAssertTrue(ComposerPredictionLogic.optimisticClear(botId: "alpha", in: &bots, epochs: &epochs))
        XCTAssertNil(bots[0].composerPrediction)
        var staleBot = bots[0]
        staleBot.composerPrediction = pred
        let reconciled = ComposerPredictionLogic.reconcileBotStatus(staleBot, epochs: &epochs)
        XCTAssertNil(reconciled.composerPrediction)

        // 5. Missing background model hint check
        XCTAssertFalse(ComposerPredictionLogic.isBackgroundModelConfigured(nil))
        let unconfiguredSettings = SettingsData(backgroundModel: BackgroundModelConfig(provider: "harness", configured: false, effectiveLabel: ""), composerPredictionsEnabled: true)
        XCTAssertTrue(
            ComposerPredictionLogic.shouldShowBackgroundModelHint(
                allowComposerPrediction: true,
                settings: unconfiguredSettings,
                bot: bots[0],
                draft: "",
                attachmentCount: 0,
                isBusy: false,
                queuedCount: 0,
                voiceBusy: false,
                pendingForward: false,
                latestVisibleMessage: asstMsg,
                dismissed: false
            )
        )
        XCTAssertFalse(
            ComposerPredictionLogic.shouldShowBackgroundModelHint(
                allowComposerPrediction: true,
                settings: unconfiguredSettings,
                bot: bots[0],
                draft: "",
                attachmentCount: 0,
                isBusy: false,
                queuedCount: 0,
                voiceBusy: false,
                pendingForward: false,
                latestVisibleMessage: asstMsg,
                dismissed: true
            )
        )
    }

    func testComposerPredictionOnDemandTriggerAndDedup() throws {
        XCTAssertEqual(ComposerPredictionLogic.onDemandDebounceMs, 350)

        var bots = [
            BotStatus(
                id: "alpha",
                name: "Alpha",
                busy: false,
                queued: 0,
                session: SessionRecord(id: "ses_1", sessionId: "ses_1")
            ),
            BotStatus(
                id: "beta",
                name: "Beta",
                busy: false,
                queued: 0,
                session: SessionRecord(id: "ses_b1", sessionId: "ses_b1")
            )
        ]
        let configuredSettings = SettingsData(
            backgroundModel: BackgroundModelConfig(provider: "harness", configured: true, effectiveLabel: "Haiku"),
            composerPredictionsEnabled: true
        )
        let disabledSettings = SettingsData(
            backgroundModel: BackgroundModelConfig(provider: "harness", configured: true, effectiveLabel: "Haiku"),
            composerPredictionsEnabled: false
        )
        let unconfiguredSettings = SettingsData(
            backgroundModel: BackgroundModelConfig(provider: "harness", configured: false, effectiveLabel: ""),
            composerPredictionsEnabled: true
        )
        let asstMsg = ChatMessage(id: "msg_2", botId: "alpha", sessionId: "ses_1", role: "assistant", text: "Deploy staging or prod?")
        let internalMsg = ChatMessage(id: "msg_int", botId: "alpha", sessionId: "ses_1", role: "internal", text: "silent wakeup")
        let userMsg = ChatMessage(id: "msg_3", botId: "alpha", sessionId: "ses_1", role: "user", text: "staging")
        let latestSkippingInternal = ComposerPredictionLogic.findLatestVisibleMessage([asstMsg, internalMsg])
        XCTAssertEqual(latestSkippingInternal?.id, "msg_2")

        var tracker = ComposerPredictionTriggerTracker()
        var epochs: [String: UInt64] = [:]

        // 1. Only eligible when connected, foreground active, main window open, viewing this bot, empty composer, enabled, idle
        XCTAssertNil(ComposerPredictionLogic.evaluateTrigger(
            isConnected: false, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "alpha",
            isDetachedHistoryWindow: false, settings: configuredSettings, bot: bots[0],
            hasLiveTurn: false, hasPendingOutbox: false, isComposerEmpty: true,
            latestVisibleMessage: latestSkippingInternal, tracker: tracker
        ))
        XCTAssertNil(ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: false, isMainWindowOpen: true, visibleActiveBotId: "alpha",
            isDetachedHistoryWindow: false, settings: configuredSettings, bot: bots[0],
            hasLiveTurn: false, hasPendingOutbox: false, isComposerEmpty: true,
            latestVisibleMessage: latestSkippingInternal, tracker: tracker
        ))
        XCTAssertNil(ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: true, isMainWindowOpen: false, visibleActiveBotId: "alpha",
            isDetachedHistoryWindow: false, settings: configuredSettings, bot: bots[0],
            hasLiveTurn: false, hasPendingOutbox: false, isComposerEmpty: true,
            latestVisibleMessage: latestSkippingInternal, tracker: tracker
        ))
        XCTAssertNil(ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "beta",
            isDetachedHistoryWindow: false, settings: configuredSettings, bot: bots[0],
            hasLiveTurn: false, hasPendingOutbox: false, isComposerEmpty: true,
            latestVisibleMessage: latestSkippingInternal, tracker: tracker
        ))
        XCTAssertNil(ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "alpha",
            isDetachedHistoryWindow: true, settings: configuredSettings, bot: bots[0],
            hasLiveTurn: false, hasPendingOutbox: false, isComposerEmpty: true,
            latestVisibleMessage: latestSkippingInternal, tracker: tracker
        ))
        XCTAssertNil(ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "alpha",
            isDetachedHistoryWindow: false, settings: disabledSettings, bot: bots[0],
            hasLiveTurn: false, hasPendingOutbox: false, isComposerEmpty: true,
            latestVisibleMessage: latestSkippingInternal, tracker: tracker
        ))
        XCTAssertNil(ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "alpha",
            isDetachedHistoryWindow: false, settings: unconfiguredSettings, bot: bots[0],
            hasLiveTurn: false, hasPendingOutbox: false, isComposerEmpty: true,
            latestVisibleMessage: latestSkippingInternal, tracker: tracker
        ))
        XCTAssertNil(ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "alpha",
            isDetachedHistoryWindow: false, settings: configuredSettings, bot: bots[0],
            hasLiveTurn: false, hasPendingOutbox: false, isComposerEmpty: false,
            latestVisibleMessage: latestSkippingInternal, tracker: tracker
        ))
        XCTAssertNil(ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "alpha",
            isDetachedHistoryWindow: false, settings: configuredSettings, bot: bots[0],
            hasLiveTurn: true, hasPendingOutbox: false, isComposerEmpty: true,
            latestVisibleMessage: latestSkippingInternal, tracker: tracker
        ))
        XCTAssertNil(ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "alpha",
            isDetachedHistoryWindow: false, settings: configuredSettings, bot: bots[0],
            hasLiveTurn: false, hasPendingOutbox: true, isComposerEmpty: true,
            latestVisibleMessage: latestSkippingInternal, tracker: tracker
        ))
        XCTAssertNil(ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "alpha",
            isDetachedHistoryWindow: false, settings: configuredSettings, bot: bots[0],
            hasLiveTurn: false, hasPendingOutbox: false, isComposerEmpty: true,
            latestVisibleMessage: userMsg, tracker: tracker
        ))

        // Session mismatch (e.g. after /new) must not trigger for old session message
        let oldSessionAsst = ChatMessage(id: "msg_old", botId: "alpha", sessionId: "ses_0", role: "assistant", text: "Old reply")
        XCTAssertNil(ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "alpha",
            isDetachedHistoryWindow: false, settings: configuredSettings, bot: bots[0],
            hasLiveTurn: false, hasPendingOutbox: false, isComposerEmpty: true,
            latestVisibleMessage: oldSessionAsst, tracker: tracker
        ))

        // 2. Eligible trigger returns canonical (botId, sessionId, messageId) key
        let key1 = ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "alpha",
            isDetachedHistoryWindow: false, settings: configuredSettings, bot: bots[0],
            hasLiveTurn: false, hasPendingOutbox: false, isComposerEmpty: true,
            latestVisibleMessage: latestSkippingInternal, tracker: tracker
        )
        XCTAssertEqual(key1, ComposerPredictionTriggerKey(botId: "alpha", sessionId: "ses_1", messageId: "msg_2"))

        // 3. Cached response decodes and hydrates local bot prediction, and deduplicates subsequent re-entry
        tracker.beginRequest(key1!)
        XCTAssertNil(ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "alpha",
            isDetachedHistoryWindow: false, settings: configuredSettings, bot: bots[0],
            hasLiveTurn: false, hasPendingOutbox: false, isComposerEmpty: true,
            latestVisibleMessage: latestSkippingInternal, tracker: tracker
        ))

        let cachedJSON = Data(#"{"status":"cached","prediction":{"botId":"alpha","sessionId":"ses_1","messageId":"msg_2","text":"先部署 staging","epoch":7}}"#.utf8)
        let cachedResp = try JSONDecoder().decode(ComposerPredictionTriggerResponse.self, from: cachedJSON)
        XCTAssertEqual(cachedResp.status, "cached")
        XCTAssertTrue(ComposerPredictionLogic.applyTriggerResponse(
            cachedResp,
            for: key1!,
            latestVisibleMessage: latestSkippingInternal,
            to: &bots,
            epochs: &epochs,
            tracker: &tracker
        ))
        XCTAssertEqual(bots[0].composerPrediction?.text, "先部署 staging")
        XCTAssertNil(ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "alpha",
            isDetachedHistoryWindow: false, settings: configuredSettings, bot: bots[0],
            hasLiveTurn: false, hasPendingOutbox: false, isComposerEmpty: true,
            latestVisibleMessage: latestSkippingInternal, tracker: tracker
        ))

        // 4. Manual dismiss permanently suppresses re-trigger for the same (botId, sessionId, messageId),
        // even after switching away/back or clearing attempted cache on settings toggle
        let dKey = ComposerPredictionLogic.dismissKey(bot: bots[0], latestVisibleMessage: latestSkippingInternal)
        XCTAssertEqual(dKey, key1)
        tracker.markDismissed(dKey!)
        XCTAssertTrue(ComposerPredictionLogic.optimisticClear(botId: "alpha", in: &bots, epochs: &epochs))
        tracker.clearAttempted()
        XCTAssertNil(ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "alpha",
            isDetachedHistoryWindow: false, settings: configuredSettings, bot: bots[0],
            hasLiveTurn: false, hasPendingOutbox: false, isComposerEmpty: true,
            latestVisibleMessage: latestSkippingInternal, tracker: tracker
        ))

        // 5. New visible assistant message in the same bot gets a fresh key and triggers
        let asstMsg2 = ChatMessage(id: "msg_4", botId: "alpha", sessionId: "ses_1", role: "assistant", text: "Staging passed smoke tests.")
        let key2 = ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "alpha",
            isDetachedHistoryWindow: false, settings: configuredSettings, bot: bots[0],
            hasLiveTurn: false, hasPendingOutbox: false, isComposerEmpty: true,
            latestVisibleMessage: asstMsg2, tracker: tracker
        )
        XCTAssertEqual(key2, ComposerPredictionTriggerKey(botId: "alpha", sessionId: "ses_1", messageId: "msg_4"))

        // 6. Retryable skipped reason ("busy") releases attempt; terminal skipped ("dismissed") locks it out
        tracker.beginRequest(key2!)
        let busySkipResp = try JSONDecoder().decode(
            ComposerPredictionTriggerResponse.self,
            from: Data(#"{"status":"skipped","reason":"busy"}"#.utf8)
        )
        XCTAssertFalse(ComposerPredictionLogic.applyTriggerResponse(
            busySkipResp, for: key2!, latestVisibleMessage: asstMsg2,
            to: &bots, epochs: &epochs, tracker: &tracker
        ))
        XCTAssertEqual(
            ComposerPredictionLogic.evaluateTrigger(
                isConnected: true, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "alpha",
                isDetachedHistoryWindow: false, settings: configuredSettings, bot: bots[0],
                hasLiveTurn: false, hasPendingOutbox: false, isComposerEmpty: true,
                latestVisibleMessage: asstMsg2, tracker: tracker
            ),
            key2
        )

        tracker.beginRequest(key2!)
        let dismissedSkipResp = try JSONDecoder().decode(
            ComposerPredictionTriggerResponse.self,
            from: Data(#"{"status":"skipped","reason":"dismissed"}"#.utf8)
        )
        XCTAssertFalse(ComposerPredictionLogic.applyTriggerResponse(
            dismissedSkipResp, for: key2!, latestVisibleMessage: asstMsg2,
            to: &bots, epochs: &epochs, tracker: &tracker
        ))

        // 7. Silence-first: pending interactive prompts/cards suppress both resolve & trigger; clearForBots clears targeted bot
        XCTAssertTrue(ComposerPredictionLogic.isRetryableSkipReason("peer_unreachable"))
        XCTAssertFalse(ComposerPredictionLogic.isRetryableSkipReason("active_background_tasks"))
        XCTAssertFalse(ComposerPredictionLogic.isRetryableSkipReason("pending_interaction"))
        XCTAssertFalse(ComposerPredictionLogic.isRetryableSkipReason("transitional_reply"))

        let asstWithNextSteps = ChatMessage(
            id: "msg_5",
            botId: "alpha",
            sessionId: "ses_1",
            role: "assistant",
            text: "Pick an option?",
            nextSteps: NextStepCard(title: "Next", options: [NextStepOption(id: "a", label: "A", prompt: "Go A")])
        )
        var predBots = [
            BotStatus(
                id: "alpha",
                name: "Alpha",
                session: SessionRecord(id: "ses_1"),
                composerPrediction: ComposerPrediction(botId: "alpha", sessionId: "ses_1", messageId: "msg_5", text: "Go A", epoch: 9)
            ),
            BotStatus(
                id: "beta",
                name: "Beta",
                composerPrediction: ComposerPrediction(botId: "beta", text: "Keep Beta", epoch: 2)
            ),
        ]
        XCTAssertEqual(
            ComposerPredictionLogic.resolve(
                enabled: true, bot: predBots[0], draft: "", attachmentCount: 0,
                isBusy: false, queuedCount: 0, voiceBusy: false,
                latestVisibleMessage: asstWithNextSteps
            ),
            ""
        )
        XCTAssertEqual(
            ComposerPredictionLogic.resolve(
                enabled: true, bot: predBots[0], draft: "", attachmentCount: 0,
                isBusy: false, queuedCount: 0, voiceBusy: false,
                hasPendingInteraction: true,
                latestVisibleMessage: asstMsg2
            ),
            ""
        )
        XCTAssertNil(ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "alpha",
            isDetachedHistoryWindow: false, settings: configuredSettings, bot: bots[0],
            hasLiveTurn: false, hasPendingOutbox: false, hasPendingInteraction: true, isComposerEmpty: true,
            latestVisibleMessage: ChatMessage(id: "msg_6", botId: "alpha", sessionId: "ses_1", role: "assistant", text: "Confirm?"),
            tracker: ComposerPredictionTriggerTracker()
        ))
        XCTAssertTrue(ComposerPredictionLogic.clearForBots(["alpha"], in: &predBots))
        XCTAssertNil(predBots[0].composerPrediction)
        XCTAssertEqual(predBots[1].composerPrediction?.text, "Keep Beta")
        XCTAssertTrue(tracker.isDismissed(key2!))
        XCTAssertNil(ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "alpha",
            isDetachedHistoryWindow: false, settings: configuredSettings, bot: bots[0],
            hasLiveTurn: false, hasPendingOutbox: false, isComposerEmpty: true,
            latestVisibleMessage: asstMsg2, tracker: tracker
        ))

        // 7. Incoming SSE prediction marks hydrated; accepted empty clear tombstone marks dismissed
        let betaMsg = ChatMessage(id: "msg_b1", botId: "beta", sessionId: "ses_b1", role: "assistant", text: "Ready to run checks?")
        let betaPred = ComposerPrediction(botId: "beta", sessionId: "ses_b1", messageId: "msg_b1", text: "跑一下单测", epoch: 10)
        let appliedPred = ComposerPredictionLogic.applyEvent(betaPred, to: &bots, epochs: &epochs)
        XCTAssertTrue(appliedPred)
        ComposerPredictionLogic.recordIncomingEvent(
            betaPred, applied: appliedPred, bot: bots[1], latestVisibleMessage: betaMsg, tracker: &tracker
        )
        XCTAssertNil(ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "beta",
            isDetachedHistoryWindow: false, settings: configuredSettings, bot: bots[1],
            hasLiveTurn: false, hasPendingOutbox: false, isComposerEmpty: true,
            latestVisibleMessage: betaMsg, tracker: tracker
        ))

        let betaClear = ComposerPrediction(botId: "beta", sessionId: "ses_b1", messageId: "msg_b1", text: "", epoch: 11)
        let appliedClear = ComposerPredictionLogic.applyEvent(betaClear, to: &bots, epochs: &epochs)
        XCTAssertTrue(appliedClear)
        ComposerPredictionLogic.recordIncomingEvent(
            betaClear, applied: appliedClear, bot: bots[1], latestVisibleMessage: betaMsg, tracker: &tracker
        )
        XCTAssertTrue(tracker.isDismissed(ComposerPredictionTriggerKey(botId: "beta", sessionId: "ses_b1", messageId: "msg_b1")))
        tracker.clearAttempted()
        XCTAssertNil(ComposerPredictionLogic.evaluateTrigger(
            isConnected: true, isAppActive: true, isMainWindowOpen: true, visibleActiveBotId: "beta",
            isDetachedHistoryWindow: false, settings: configuredSettings, bot: bots[1],
            hasLiveTurn: false, hasPendingOutbox: false, isComposerEmpty: true,
            latestVisibleMessage: betaMsg, tracker: tracker
        ))
    }

    func testLiveProseBubbleClampsStreamingAndArchivedHeightWithTailDotOutsideClip() {
        let longMarkdown = Self.richTaskMarkdown
        XCTAssertTrue(ChatBubbleFold.shouldCollapse(role: "assistant", text: longMarkdown, isLive: true))
        XCTAssertTrue(ChatBubbleFold.shouldCollapse(role: "assistant", text: longMarkdown, isLive: false))

        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "dark", initialLangPref: "en")
        let maxBody = CGFloat(ChatBubbleFold.collapsedMaxHeight)
        // Bubble vertical chrome: vPad (20pt) + spacing (6pt) + LiveProseTailDot (10pt) + small margin.
        let maxBubbleHeight = maxBody + 48

        for isStreaming in [true, false] {
            for (width, compact, label) in [(CGFloat(540), false, "desktop"), (CGFloat(340), true, "compact")] {
                let collapsedHost = NSHostingView(
                    rootView: LiveProseBubbleView(
                        text: longMarkdown,
                        isStreaming: isStreaming,
                        inSidebar: false,
                        compact: compact,
                        isExpanded: false
                    )
                    .frame(width: width, alignment: .leading)
                    .environment(hub)
                    .environment(\.palette, Palette.dark)
                    .environment(\.hubCompact, compact)
                    .environment(\.hubWindowVisible, false)
                )
                collapsedHost.frame = NSRect(x: 0, y: 0, width: width, height: 1400)
                collapsedHost.layoutSubtreeIfNeeded()
                let collapsedH = collapsedHost.fittingSize.height

                let expandedHost = NSHostingView(
                    rootView: LiveProseBubbleView(
                        text: longMarkdown,
                        isStreaming: isStreaming,
                        inSidebar: false,
                        compact: compact,
                        isExpanded: true
                    )
                    .frame(width: width, alignment: .leading)
                    .environment(hub)
                    .environment(\.palette, Palette.dark)
                    .environment(\.hubCompact, compact)
                    .environment(\.hubWindowVisible, false)
                )
                expandedHost.frame = NSRect(x: 0, y: 0, width: width, height: 1400)
                expandedHost.layoutSubtreeIfNeeded()
                let expandedH = expandedHost.fittingSize.height

                XCTAssertGreaterThan(
                    expandedH,
                    maxBubbleHeight + 120,
                    "[\(label), streaming=\(isStreaming)] expanded live prose must exceed collapsed budget (expanded=\(expandedH))"
                )
                XCTAssertLessThanOrEqual(
                    collapsedH,
                    maxBubbleHeight,
                    "[\(label), streaming=\(isStreaming)] collapsed live prose must stay clamped to <= \(maxBubbleHeight)pt (got \(collapsedH))"
                )
                XCTAssertGreaterThan(
                    collapsedH,
                    maxBody,
                    "[\(label), streaming=\(isStreaming)] collapsed live prose must include full 240pt body + chrome (got \(collapsedH))"
                )
            }
        }

        // Streaming tail dot sits outside the 240pt clip region, so streaming collapsed height
        // exceeds archived collapsed height by spacing (6pt) + dot height (10pt) = 16pt.
        let streamingCollapsed = NSHostingView(
            rootView: LiveProseBubbleView(
                text: longMarkdown,
                isStreaming: true,
                inSidebar: false,
                compact: false,
                isExpanded: false
            )
            .frame(width: 500, alignment: .leading)
            .environment(hub)
            .environment(\.palette, Palette.dark)
            .environment(\.hubWindowVisible, false)
        )
        streamingCollapsed.frame = NSRect(x: 0, y: 0, width: 500, height: 1000)
        streamingCollapsed.layoutSubtreeIfNeeded()

        let archivedCollapsed = NSHostingView(
            rootView: LiveProseBubbleView(
                text: longMarkdown,
                isStreaming: false,
                inSidebar: false,
                compact: false,
                isExpanded: false
            )
            .frame(width: 500, alignment: .leading)
            .environment(hub)
            .environment(\.palette, Palette.dark)
            .environment(\.hubWindowVisible, false)
        )
        archivedCollapsed.frame = NSRect(x: 0, y: 0, width: 500, height: 1000)
        archivedCollapsed.layoutSubtreeIfNeeded()

        let tailDotDelta = streamingCollapsed.fittingSize.height - archivedCollapsed.fittingSize.height
        XCTAssertGreaterThanOrEqual(tailDotDelta, 12, "LiveProseTailDot must occupy visible layout height below the 240pt clip region (delta=\(tailDotDelta))")
        XCTAssertLessThanOrEqual(tailDotDelta, 22, "LiveProseTailDot should add only its compact footer height (delta=\(tailDotDelta))")
    }

    func testLiveProseExpandCarryoverOnMessageSSEArrival() {
        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "dark", initialLangPref: "en")
        let longText = Self.richTaskMarkdown
        let turn1 = LiveTurn(
            turnId: "turn_sse_1",
            sessionId: "ses_1",
            turn: 1,
            afterMessageId: "u_1",
            segmentSeq: 1,
            interimKind: "prose",
            interimText: longText
        )
        hub.msgs["alpha"] = [ChatMessage(id: "u_1", botId: "alpha", sessionId: "ses_1", turn: 1, role: "user", text: "analyze")]
        hub.setLiveTurn("alpha", turn1)

        // User manually expands streaming prose before settlement.
        let liveKey = hub.liveProseExpandKey(botId: "alpha", turnId: turn1.turnId, seq: 1)
        hub.expandedBubbleIds.insert(liveKey)

        let settled = ChatMessage(
            id: "a_1",
            botId: "alpha",
            sessionId: "ses_1",
            turn: 1,
            role: "assistant",
            text: longText,
            durationMs: 1200
        )
        hub.handleEvent(.message(botId: "alpha", message: settled))

        XCTAssertNil(hub.liveTurns["alpha"], "final assistant SSE must clear liveTurn")
        XCTAssertFalse(hub.expandedBubbleIds.contains(liveKey), "temporary live-prose expand key must be cleaned up")
        XCTAssertTrue(hub.expandedBubbleIds.contains("a_1"), "settled assistant id must inherit expanded state atomically")

        // When user did NOT expand the streaming prose, settled assistant stays collapsed (not in expandedBubbleIds).
        let turn2 = LiveTurn(
            turnId: "turn_sse_2",
            sessionId: "ses_1",
            turn: 2,
            afterMessageId: "u_2",
            segmentSeq: 1,
            interimKind: "prose",
            interimText: longText
        )
        hub.msgs["alpha"]?.append(ChatMessage(id: "u_2", botId: "alpha", sessionId: "ses_1", turn: 2, role: "user", text: "next"))
        hub.setLiveTurn("alpha", turn2)
        let settled2 = ChatMessage(
            id: "a_2",
            botId: "alpha",
            sessionId: "ses_1",
            turn: 2,
            role: "assistant",
            text: longText,
            durationMs: 900
        )
        hub.handleEvent(.message(botId: "alpha", message: settled2))

        XCTAssertNil(hub.liveTurns["alpha"])
        XCTAssertFalse(hub.expandedBubbleIds.contains("a_2"), "unexpanded live prose must settle collapsed at 240pt")
        XCTAssertTrue(hub.expandedBubbleIds.contains("a_1"), "prior settled expanded bubble must remain expanded")
    }

    func testLiveProseExpandCarryoverOnBotStatusHandoffPaths() {
        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "dark", initialLangPref: "en")
        let longText = Self.richTaskMarkdown

        // Path A: durable assistant (without turn-final metrics) already in msgs when bot_status(busy=false) arrives.
        let turnA = LiveTurn(
            turnId: "turn_status_a",
            sessionId: "ses_a",
            turn: 1,
            afterMessageId: "u_a",
            segmentSeq: 1,
            interimKind: "prose",
            interimText: longText
        )
        let userA = ChatMessage(id: "u_a", botId: "alpha", sessionId: "ses_a", turn: 1, role: "user", text: "go")
        let asstA = ChatMessage(id: "a_a", botId: "alpha", sessionId: "ses_a", turn: 1, role: "assistant", text: longText)
        hub.msgs["alpha"] = [userA, asstA]
        hub.setLiveTurn("alpha", turnA)
        let keyA = hub.liveProseExpandKey(botId: "alpha", turnId: turnA.turnId, seq: 1)
        hub.expandedBubbleIds.insert(keyA)

        let idleBot = BotStatus(id: "alpha", name: "Alpha", busy: false)
        hub.handleEvent(.botStatus(idleBot))

        XCTAssertNil(hub.liveTurns["alpha"], "bot_status(busy=false) with durable reply must clear liveTurn immediately")
        XCTAssertFalse(hub.expandedBubbleIds.contains(keyA))
        XCTAssertTrue(hub.expandedBubbleIds.contains("a_a"), "bot_status(busy=false) immediate handoff must carry over expanded state")

        // Path B: bot_status(busy=false) arrives BEFORE message SSE -> enters handoff grace -> message SSE lands.
        let seg1Text = longText + "\n\nIntermediate segment 1."
        let seg2Text = longText + "\n\nTrailing segment 2."
        let turnB = LiveTurn(
            turnId: "turn_status_b",
            sessionId: "ses_a",
            turn: 2,
            afterMessageId: "u_b",
            segmentSeq: 2,
            interimKind: "prose",
            interimText: seg2Text,
            segments: [LiveTurnSegment(seq: 1, kind: "prose", text: seg1Text, createdAt: 100, order: 1)]
        )
        XCTAssertEqual(LiveProseFoldState.trailingProseSeq(for: turnB), 2)
        let userB = ChatMessage(id: "u_b", botId: "alpha", sessionId: "ses_a", turn: 2, role: "user", text: "go 2")
        hub.msgs["alpha"]?.append(userB)
        hub.setLiveTurn("alpha", turnB)
        let keyB2 = hub.liveProseExpandKey(botId: "alpha", turnId: turnB.turnId, seq: 2)
        hub.expandedBubbleIds.insert(keyB2)

        hub.handleEvent(.botStatus(idleBot))
        XCTAssertNotNil(hub.liveTurns["alpha"], "bot_status(busy=false) ahead of durable reply holds liveTurn in handoff grace")
        XCTAssertNotNil(hub.liveTurnHandoffTasks["alpha"])

        let asstB = ChatMessage(id: "a_b", botId: "alpha", sessionId: "ses_a", turn: 2, role: "assistant", text: seg2Text)
        hub.handleEvent(.message(botId: "alpha", message: asstB))

        XCTAssertNil(hub.liveTurns["alpha"], "message SSE arriving in handoff grace clears liveTurn")
        XCTAssertNil(hub.liveTurnHandoffTasks["alpha"])
        XCTAssertFalse(hub.expandedBubbleIds.contains(keyB2))
        XCTAssertTrue(hub.expandedBubbleIds.contains("a_b"), "handoff grace message arrival must carry over trailing prose expansion")

        // Path C: empty turnId upgrades to real turnId mid-turn before settlement.
        let turnCInitial = LiveTurn(
            turnId: "",
            sessionId: "ses_a",
            turn: 3,
            afterMessageId: "u_c",
            segmentSeq: 1,
            interimKind: "prose",
            interimText: longText
        )
        let userC = ChatMessage(id: "u_c", botId: "alpha", sessionId: "ses_a", turn: 3, role: "user", text: "go 3")
        hub.msgs["alpha"]?.append(userC)
        hub.setLiveTurn("alpha", turnCInitial)
        let emptyKeyC = hub.liveProseExpandKey(botId: "alpha", turnId: "", seq: 1)
        hub.expandedBubbleIds.insert(emptyKeyC)

        hub.mergeLiveTurn("alpha", incoming: LiveTurn(
            turnId: "turn_status_c",
            sessionId: "ses_a",
            turn: 3,
            afterMessageId: "u_c",
            segmentSeq: 1,
            interimKind: "prose",
            interimText: longText + "\nextra"
        ))
        let migratedKeyC = hub.liveProseExpandKey(botId: "alpha", turnId: "turn_status_c", seq: 1)
        XCTAssertFalse(hub.expandedBubbleIds.contains(emptyKeyC))
        XCTAssertTrue(hub.expandedBubbleIds.contains(migratedKeyC), "empty turnId key must migrate when turnId arrives")

        let asstC = ChatMessage(id: "a_c", botId: "alpha", sessionId: "ses_a", turn: 3, role: "assistant", text: longText + "\nextra", durationMs: 800)
        hub.handleEvent(.message(botId: "alpha", message: asstC))
        XCTAssertFalse(hub.expandedBubbleIds.contains(migratedKeyC))
        XCTAssertTrue(hub.expandedBubbleIds.contains("a_c"), "migrated live-prose key must carry over to settled assistant id")
    }

    func testLiveProseExpandCarryoverOnDelayedHandoffRefreshAndLiveTurnCardLayout() async {
        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "dark", initialLangPref: "en")
        let longText = Self.richTaskMarkdown
        let seg1Text = longText + "\n\nIntermediate segment 1."
        let seg2Text = longText + "\n\nTrailing segment 2."
        let turnD = LiveTurn(
            turnId: "turn_handoff_d",
            sessionId: "ses_d",
            turn: 4,
            afterMessageId: "u_d",
            steps: [LiveTurnStep(seq: 1, kind: "tool", tool: "read_file", createdAt: 1002, order: 2)],
            segmentSeq: 2,
            interimKind: "prose",
            interimText: seg2Text,
            interimOrder: 3,
            segments: [LiveTurnSegment(seq: 1, kind: "prose", text: seg1Text, createdAt: 1001, order: 1)]
        )
        XCTAssertEqual(LiveProseFoldState.trailingProseSeq(for: turnD), 2)
        let userD = ChatMessage(id: "u_d", botId: "alpha", sessionId: "ses_d", turn: 4, role: "user", text: "report")
        hub.msgs["alpha"] = [userD]
        hub.setLiveTurn("alpha", turnD)

        // Verify LiveTurnCardView clamps both intermediate archived prose (seq 1) and active streaming prose (seq 2)
        // when collapsed, and expands only the segment toggled in hub.expandedBubbleIds.
        let cardCollapsed = NSHostingView(
            rootView: LiveTurnCardView(botId: "alpha", inSidebar: false)
                .frame(width: 600, alignment: .leading)
                .environment(hub)
                .environment(\.palette, Palette.dark)
                .environment(\.hubCompact, false)
                .environment(\.hubWindowVisible, false)
        )
        cardCollapsed.frame = NSRect(x: 0, y: 0, width: 600, height: 2200)
        cardCollapsed.layoutSubtreeIfNeeded()
        let collapsedCardH = cardCollapsed.fittingSize.height

        let keyD2 = hub.liveProseExpandKey(botId: "alpha", turnId: turnD.turnId, seq: 2)
        hub.expandedBubbleIds.insert(keyD2)
        let cardExpandedTail = NSHostingView(
            rootView: LiveTurnCardView(botId: "alpha", inSidebar: false)
                .frame(width: 600, alignment: .leading)
                .environment(hub)
                .environment(\.palette, Palette.dark)
                .environment(\.hubCompact, false)
                .environment(\.hubWindowVisible, false)
        )
        cardExpandedTail.frame = NSRect(x: 0, y: 0, width: 600, height: 2200)
        cardExpandedTail.layoutSubtreeIfNeeded()
        let expandedTailCardH = cardExpandedTail.fittingSize.height
        XCTAssertGreaterThan(
            expandedTailCardH - collapsedCardH,
            180,
            "Expanding trailing live prose in LiveTurnCardView must grow card height cleanly (collapsed=\(collapsedCardH), expanded=\(expandedTailCardH))"
        )

        // Simulate delayed handoff refresh pulling the durable assistant reply then clearing liveTurn.
        let asstD = ChatMessage(id: "a_d", botId: "alpha", sessionId: "ses_d", turn: 4, role: "assistant", text: longText)
        await runLiveTurnHandoff(
            delaysMs: [0, 0],
            sleep: { _ in },
            isStillHolding: { hub.liveTurns["alpha"]?.turnId == turnD.turnId },
            hasDurableReply: { hasDurableReplyForLiveTurn(messages: hub.msgs["alpha"] ?? [], liveTurn: hub.liveTurns["alpha"]) },
            refreshMessages: {
                hub.msgs["alpha"]?.append(asstD)
            },
            clearLiveTurn: {
                guard let finished = hub.removeLiveTurn("alpha") else { return }
                let assistantId = durableAssistantIdForLiveTurn(messages: hub.msgs["alpha"] ?? [], liveTurn: finished)
                hub.finalizeRemovedLiveTurn(botId: "alpha", finished: finished, settledAssistantId: assistantId)
            }
        )

        XCTAssertNil(hub.liveTurns["alpha"], "delayed handoff refresh must clear liveTurn once durable reply lands")
        XCTAssertFalse(hub.expandedBubbleIds.contains(keyD2), "temporary live-prose key must be removed on handoff clear")
        XCTAssertTrue(hub.expandedBubbleIds.contains("a_d"), "delayed handoff refresh must carry over expanded state to durable assistant id")
    }

    func testHubComposerGhostPredictionLayoutExpandsAndAlignsWithTypedText() {
        let container = HubComposerTextContainer()
        XCTAssertEqual(container.textView.textContainerInset.width, HubComposerTextMetrics.textLeadingInset)
        XCTAssertEqual(container.textView.textContainerInset.height, HubComposerTextMetrics.textTopInset)
        XCTAssertEqual(HubComposerTextMetrics.textTopInset, 12)
        XCTAssertEqual(HubComposerTextMetrics.textBottomInset, 12)
        XCTAssertEqual(HubComposerTextMetrics.ghostMaxLines, 4)

        // Button vertical centering math aligns cleanly with first-line center for both pointer (28pt) and touch (44pt).
        let macTop = HubComposerTextMetrics.ghostButtonsTopInset(lineHeight: 16, minHitTarget: 28)
        XCTAssertEqual(macTop, 6, "macOS 28pt ghost buttons must center on first line (12 + 8 - 14 = 6)")
        let iosTop = HubComposerTextMetrics.ghostButtonsTopInset(lineHeight: 20.3, minHitTarget: 44)
        XCTAssertEqual(iosTop, 0, "iOS 44pt ghost buttons must sit at top=0 (12 + 10.15 - 22 ≈ 0)")

        func measureComposerHeight(ghost: String, width: CGFloat = 320) -> CGFloat {
            let view = HubComposerTextView(
                text: .constant(""),
                placeholder: "Message Bot...",
                pendingCursorOffset: .constant(nil),
                ghostPrediction: ghost,
                ghostAcceptLabel: "Accept",
                ghostDismissLabel: "Dismiss",
                onAcceptGhostPrediction: ghost.isEmpty ? nil : {},
                onDismissGhostPrediction: ghost.isEmpty ? nil : {}
            )
            .frame(width: width, alignment: .leading)
            .environment(\.palette, Palette.dark)
            let host = NSHostingView(rootView: view)
            host.frame = NSRect(x: 0, y: 0, width: width, height: 600)
            host.layoutSubtreeIfNeeded()
            return host.fittingSize.height
        }

        // Measure the actual laid-out height inside a realistic `.safeAreaInset(edge: .bottom)`
        // (matching `hubFloatingComposerBar` in `ChatView`), where SwiftUI proposes the full
        // container height and `.frame(minHeight:maxHeight:)` would greedily expand to 132pt.
        func measureLaidOutHeightInSafeAreaInset(ghost: String, width: CGFloat = 640, containerHeight: CGFloat = 600) -> CGFloat {
            var measuredHeight: CGFloat = -1
            let view = Color.clear
                .safeAreaInset(edge: .bottom, spacing: 0) {
                    VStack(spacing: 4) {
                        HubComposerTextView(
                            text: .constant(""),
                            placeholder: "Message Bot...",
                            pendingCursorOffset: .constant(nil),
                            ghostPrediction: ghost,
                            ghostAcceptLabel: "Accept",
                            ghostDismissLabel: "Dismiss",
                            onAcceptGhostPrediction: ghost.isEmpty ? nil : {},
                            onDismissGhostPrediction: ghost.isEmpty ? nil : {}
                        )
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background {
                            GeometryReader { geo in
                                Color.clear.onAppear { measuredHeight = geo.size.height }
                                    .onChange(of: geo.size.height) { _, next in measuredHeight = next }
                            }
                        }
                        Color.clear.frame(height: 36)
                    }
                }
                .frame(width: width, height: containerHeight)
                .environment(\.palette, Palette.dark)
            let window = NSWindow(
                contentRect: NSRect(x: 0, y: 0, width: width, height: containerHeight),
                styleMask: [.borderless],
                backing: .buffered,
                defer: false
            )
            let host = NSHostingView(rootView: view)
            host.frame = NSRect(x: 0, y: 0, width: width, height: containerHeight)
            window.contentView = host
            host.layoutSubtreeIfNeeded()
            RunLoop.main.run(until: Date().addingTimeInterval(0.05))
            host.layoutSubtreeIfNeeded()
            window.orderOut(nil)
            return measuredHeight
        }

        let emptyH = measureComposerHeight(ghost: "")
        let oneLineH = measureComposerHeight(ghost: "先部署 staging")
        let twoLineH = measureComposerHeight(ghost: "第一行预测文案测试\n第二行预测文案测试")
        let fourLineH = measureComposerHeight(ghost: "第一行预测文案测试\n第二行预测文案测试\n第三行预测文案测试\n第四行预测文案测试")
        let eightLineH = measureComposerHeight(ghost: (1...8).map { "第\($0)行很长的预测建议文案" }.joined(separator: "\n"))

        XCTAssertGreaterThanOrEqual(emptyH, composerControlHeight)
        XCTAssertLessThanOrEqual(oneLineH, 48, "1-line ghost must hug single-line height instead of stretching (\(oneLineH))")
        XCTAssertGreaterThan(twoLineH, oneLineH + 10, "2-line ghost must grow above 1-line height (\(oneLineH) -> \(twoLineH))")
        XCTAssertGreaterThan(fourLineH, twoLineH + 20, "4-line ghost must expand smoothly beyond 2-line hard cap (\(twoLineH) -> \(fourLineH))")
        XCTAssertLessThanOrEqual(eightLineH, hubComposerMaxInputHeight + 0.5, "very long ghost must clamp cleanly within maxHeight (\(eightLineH))")
        XCTAssertLessThanOrEqual(abs(eightLineH - fourLineH), 2.0, "8-line ghost must clamp at 4 lines matching 4-line height (\(fourLineH) vs \(eightLineH))")

        // Real `.safeAreaInset(edge: .bottom)` layout checks (fails immediately if `.frame(maxHeight:)` expands to 132pt).
        let insetEmptyH = measureLaidOutHeightInSafeAreaInset(ghost: "")
        let insetOneLineH = measureLaidOutHeightInSafeAreaInset(ghost: "先把免费目录和 Awesome Lists 提交准备好，再起草一版 V2EX 演示帖。")
        let insetTwoLineH = measureLaidOutHeightInSafeAreaInset(ghost: "第一行预测文案测试\n第二行预测文案测试")
        let insetFourLineH = measureLaidOutHeightInSafeAreaInset(ghost: "第一行预测文案测试\n第二行预测文案测试\n第三行预测文案测试\n第四行预测文案测试")
        let insetEightLineH = measureLaidOutHeightInSafeAreaInset(ghost: (1...8).map { "第\($0)行很长的预测建议文案" }.joined(separator: "\n"))

        XCTAssertGreaterThanOrEqual(insetEmptyH, composerControlHeight, "empty composer in safeAreaInset must meet minHeight (\(insetEmptyH))")
        XCTAssertLessThanOrEqual(insetEmptyH, 44, "empty composer in safeAreaInset must stay compact (\(insetEmptyH))")
        XCTAssertGreaterThanOrEqual(insetOneLineH, composerControlHeight, "1-line ghost in safeAreaInset must meet minHeight (\(insetOneLineH))")
        XCTAssertLessThanOrEqual(insetOneLineH, 48, "1-line ghost in safeAreaInset must hug 1 line without reserving extra blank rows (\(insetOneLineH))")
        XCTAssertGreaterThan(insetTwoLineH, insetOneLineH + 10, "2-line ghost in safeAreaInset must grow cleanly (\(insetOneLineH) -> \(insetTwoLineH))")
        XCTAssertGreaterThan(insetFourLineH, insetTwoLineH + 20, "4-line ghost in safeAreaInset must expand to 4 lines (\(insetTwoLineH) -> \(insetFourLineH))")
        XCTAssertLessThanOrEqual(insetEightLineH, hubComposerMaxInputHeight + 0.5, "8-line ghost in safeAreaInset must clamp within maxHeight (\(insetEightLineH))")
        XCTAssertLessThanOrEqual(abs(insetEightLineH - insetFourLineH), 2.0, "8-line ghost in safeAreaInset must match 4-line clamp (\(insetFourLineH) vs \(insetEightLineH))")
    }

    func testHubComposerGhostPredictionPreservesTextViewIdentityAndMarkedTextOnFirstPinyinKey() {
        final class ComposerIMEBox: ObservableObject {
            @Published var text: String = ""
            @Published var pendingCursorOffset: Int? = nil
            @Published var ghost: String = "先发 staging 验证，再确认线上状态"
            @Published var isComposing: Bool = false
        }
        struct ComposerIMEHostView: View {
            @ObservedObject var box: ComposerIMEBox
            var body: some View {
                HubComposerTextView(
                    text: $box.text,
                    placeholder: "Message Bot...",
                    pendingCursorOffset: $box.pendingCursorOffset,
                    ghostPrediction: box.isComposing ? "" : box.ghost,
                    ghostAcceptLabel: "Accept",
                    ghostDismissLabel: "Dismiss",
                    onAcceptGhostPrediction: box.ghost.isEmpty ? nil : {},
                    onDismissGhostPrediction: box.ghost.isEmpty ? nil : {},
                    onMarkedTextChange: { marked in
                        if box.isComposing != marked { box.isComposing = marked }
                    }
                )
                .frame(width: 420, alignment: .leading)
                .environment(\.palette, Palette.dark)
            }
        }
        func findComposerTextView(in view: NSView) -> HubNSComposerTextView? {
            if let tv = view as? HubNSComposerTextView { return tv }
            for sub in view.subviews {
                if let found = findComposerTextView(in: sub) { return found }
            }
            return nil
        }

        let box = ComposerIMEBox()
        let window = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 460, height: 260),
            styleMask: [.borderless],
            backing: .buffered,
            defer: false
        )
        let host = NSHostingView(rootView: ComposerIMEHostView(box: box))
        host.frame = NSRect(x: 0, y: 0, width: 460, height: 260)
        window.contentView = host
        window.orderFront(nil)
        host.layoutSubtreeIfNeeded()
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        host.layoutSubtreeIfNeeded()

        guard let initialTV = findComposerTextView(in: host) else {
            return XCTFail("Expected HubNSComposerTextView to be mounted when ghost prediction is visible")
        }
        XCTAssertTrue(window.makeFirstResponder(initialTV), "composer textView must accept first responder")
        XCTAssertFalse(initialTV.hasMarkedText())
        XCTAssertFalse(box.isComposing)

        // Simulate first Pinyin keystroke ('n') while ghost prediction is displayed.
        // Previously `Group { if showsGhostPrediction ... }.background { representable }` tore down
        // and recreated `HubNSComposerTextView` when `showsGhostPrediction` flipped true -> false,
        // dropping IME marked text and committing literal "n".
        initialTV.setMarkedText("n", selectedRange: NSRange(location: 1, length: 0), replacementRange: NSRange(location: NSNotFound, length: 0))
        host.layoutSubtreeIfNeeded()
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        host.layoutSubtreeIfNeeded()

        let tvAfterFirstKey = findComposerTextView(in: host)
        XCTAssertTrue(tvAfterFirstKey === initialTV, "toggling ghost prediction on first IME keystroke must keep the exact same NSTextView instance")
        XCTAssertTrue(window.firstResponder === initialTV, "composer NSTextView must remain first responder during Pinyin composition")
        XCTAssertTrue(initialTV.hasMarkedText(), "first Pinyin keystroke must remain in marked-text composition state")
        XCTAssertEqual(initialTV.markedRange(), NSRange(location: 0, length: 1))
        XCTAssertTrue(box.isComposing, "onMarkedTextChange must report composing=true immediately")

        // Second Pinyin keystroke ('i') extends marked text, then Space/candidate commits "你".
        initialTV.setMarkedText("ni", selectedRange: NSRange(location: 2, length: 0), replacementRange: NSRange(location: NSNotFound, length: 0))
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        XCTAssertTrue(findComposerTextView(in: host) === initialTV)
        XCTAssertTrue(initialTV.hasMarkedText())
        XCTAssertEqual(initialTV.markedRange(), NSRange(location: 0, length: 2))

        initialTV.insertText("你", replacementRange: NSRange(location: NSNotFound, length: 0))
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        XCTAssertTrue(findComposerTextView(in: host) === initialTV)
        XCTAssertFalse(initialTV.hasMarkedText())
        XCTAssertFalse(box.isComposing)
        XCTAssertEqual(initialTV.string, "你")
        XCTAssertEqual(box.text, "你")

        // Clear back to empty so ghost returns, then start & cancel composition without committing.
        box.text = ""
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        XCTAssertEqual(initialTV.string, "")
        XCTAssertTrue(findComposerTextView(in: host) === initialTV)

        initialTV.setMarkedText("w", selectedRange: NSRange(location: 1, length: 0), replacementRange: NSRange(location: NSNotFound, length: 0))
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        XCTAssertTrue(initialTV.hasMarkedText())
        XCTAssertTrue(box.isComposing)

        initialTV.setMarkedText("", selectedRange: NSRange(location: 0, length: 0), replacementRange: NSRange(location: NSNotFound, length: 0))
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        XCTAssertTrue(findComposerTextView(in: host) === initialTV)
        XCTAssertFalse(initialTV.hasMarkedText())
        XCTAssertFalse(box.isComposing)
        XCTAssertEqual(box.text, "")

        // Unmarking raw pinyin (e.g. pressing Enter to keep ASCII letters) must sync to binding and not be wiped by updateNSView.
        initialTV.setMarkedText("ok", selectedRange: NSRange(location: 2, length: 0), replacementRange: NSRange(location: NSNotFound, length: 0))
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        initialTV.unmarkText()
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        XCTAssertTrue(findComposerTextView(in: host) === initialTV)
        XCTAssertFalse(initialTV.hasMarkedText())
        XCTAssertFalse(box.isComposing)
        XCTAssertEqual(initialTV.string, "ok")
        XCTAssertEqual(box.text, "ok")

        window.orderOut(nil)

        // Fresh composer WITHOUT ghost prediction must also preserve marked text on the very first
        // Pinyin keystroke (guards against lazy TextKit 2 -> TextKit 1 fallback in recomputeHeight).
        let emptyBox = ComposerIMEBox()
        emptyBox.ghost = ""
        let emptyWin = NSWindow(
            contentRect: NSRect(x: 0, y: 0, width: 460, height: 260),
            styleMask: [.borderless],
            backing: .buffered,
            defer: false
        )
        let emptyHost = NSHostingView(rootView: ComposerIMEHostView(box: emptyBox))
        emptyHost.frame = NSRect(x: 0, y: 0, width: 460, height: 260)
        emptyWin.contentView = emptyHost
        emptyWin.orderFront(nil)
        emptyHost.layoutSubtreeIfNeeded()
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        emptyHost.layoutSubtreeIfNeeded()
        guard let freshTV = findComposerTextView(in: emptyHost) else {
            return XCTFail("Expected HubNSComposerTextView to be mounted without ghost prediction")
        }
        XCTAssertTrue(emptyWin.makeFirstResponder(freshTV))
        freshTV.setMarkedText("n", selectedRange: NSRange(location: 1, length: 0), replacementRange: NSRange(location: NSNotFound, length: 0))
        emptyHost.layoutSubtreeIfNeeded()
        RunLoop.main.run(until: Date().addingTimeInterval(0.05))
        XCTAssertTrue(findComposerTextView(in: emptyHost) === freshTV)
        XCTAssertTrue(freshTV.hasMarkedText(), "first Pinyin keystroke without ghost must keep marked text (no TextKit 2->1 fallback)")
        XCTAssertEqual(freshTV.markedRange(), NSRange(location: 0, length: 1))
        XCTAssertTrue(emptyBox.isComposing)
        emptyWin.orderOut(nil)

        // Pure logic suppression checks during IME composition.
        let pred = ComposerPrediction(botId: "alpha", sessionId: "ses_1", messageId: "m1", text: "继续推进", epoch: 9)
        let bot = BotStatus(id: "alpha", name: "Alpha", busy: false, queued: 0, session: SessionRecord(id: "ses_1"), composerPrediction: pred)
        let asst = ChatMessage(id: "m1", botId: "alpha", sessionId: "ses_1", role: "assistant", text: "Done.")
        XCTAssertEqual(
            ComposerPredictionLogic.resolve(
                enabled: true,
                bot: bot,
                draft: "",
                isComposing: true,
                attachmentCount: 0,
                isBusy: false,
                queuedCount: 0,
                voiceBusy: false,
                latestVisibleMessage: asst
            ),
            ""
        )
        XCTAssertFalse(
            ComposerPredictionLogic.shouldShowBackgroundModelHint(
                allowComposerPrediction: true,
                settings: SettingsData(backgroundModel: BackgroundModelConfig(configured: false), composerPredictionsEnabled: true),
                bot: BotStatus(id: "alpha", name: "Alpha", busy: false, queued: 0, session: SessionRecord(id: "ses_1")),
                draft: "",
                isComposing: true,
                attachmentCount: 0,
                isBusy: false,
                queuedCount: 0,
                voiceBusy: false,
                pendingForward: false,
                latestVisibleMessage: asst,
                dismissed: false
            )
        )
    }

    func testMultiSelectUserAndAssistantRowFullWidthHitAndClientMsgIdMatching() {
        let userMsg = ChatMessage(
            id: "msg_user_srv_1",
            botId: "alpha",
            sessionId: "ses_ms",
            turn: 1,
            role: "user",
            from: "web",
            to: nil,
            text: "My own message in multi-select",
            media: nil,
            stage: nil,
            createdAt: "2026-12-31T08:00:00Z",
            clientMsgId: "cmsg_client_uuid_1"
        )
        let botMsg = ChatMessage(
            id: "msg_bot_srv_1",
            botId: "alpha",
            sessionId: "ses_ms",
            turn: 1,
            role: "assistant",
            from: "bot",
            to: nil,
            text: "Assistant reply in multi-select",
            media: nil,
            stage: nil,
            createdAt: "2026-12-31T08:00:05Z"
        )

        // Regression guard for C-10: CachedTimelineEntry.id uses clientMsgId for user messages
        // to preserve SwiftUI list identity, while multi-select stores durable m.id.
        let userEntry = CachedTimelineEntry.message(userMsg)
        let botEntry = CachedTimelineEntry.message(botMsg)
        XCTAssertEqual(userEntry.id, "cmsg_client_uuid_1")
        XCTAssertEqual(userEntry.multiSelectMessageId, "msg_user_srv_1")
        XCTAssertTrue(userEntry.isMultiSelected(in: ["msg_user_srv_1"], multiSelectMode: true))
        XCTAssertFalse(userEntry.isMultiSelected(in: ["cmsg_client_uuid_1"], multiSelectMode: true))
        XCTAssertFalse(userEntry.isMultiSelected(in: ["msg_user_srv_1"], multiSelectMode: false))
        XCTAssertTrue(botEntry.isMultiSelected(in: ["msg_bot_srv_1"], multiSelectMode: true))

        final class SelectionTracker {
            var selectedIds: Set<String> = []
            var toggledHistory: [String] = []
        }
        let tracker = SelectionTracker()
        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "dark", initialLangPref: "en")
        let router = Router(persistSelectedBot: false)

        struct MultiSelectHarness: View {
            @State var selectedIds: Set<String> = []
            let tracker: SelectionTracker
            let userMsg: ChatMessage
            let botMsg: ChatMessage

            private func toggle(_ msg: ChatMessage) {
                if selectedIds.contains(msg.id) {
                    selectedIds.remove(msg.id)
                } else {
                    selectedIds.insert(msg.id)
                }
                tracker.selectedIds = selectedIds
                tracker.toggledHistory.append(msg.id)
            }

            var body: some View {
                VStack(alignment: .leading, spacing: 12) {
                    MessageBubble(
                        msg: userMsg,
                        soft: Palette.dark.s1,
                        botId: "alpha",
                        botName: "Alpha",
                        accentColor: Palette.dark.accent,
                        checkAccentColor: Palette.dark.accent,
                        checkOnAccentColor: Palette.dark.onAccent,
                        multiSelectMode: true,
                        isSelected: selectedIds.contains(userMsg.id),
                        onToggleSelect: { toggle($0) }
                    )
                    MessageBubble(
                        msg: botMsg,
                        soft: Palette.dark.s1,
                        botId: "alpha",
                        botName: "Alpha",
                        accentColor: Palette.dark.accent,
                        checkAccentColor: Palette.dark.accent,
                        checkOnAccentColor: Palette.dark.onAccent,
                        multiSelectMode: true,
                        isSelected: selectedIds.contains(botMsg.id),
                        onToggleSelect: { toggle($0) }
                    )
                    Spacer(minLength: 0)
                }
                .padding(16)
                .frame(width: 560, height: 420, alignment: .topLeading)
            }
        }

        let (window, host) = makeHostedWindow(width: 560, height: 420) {
            MultiSelectHarness(tracker: tracker, userMsg: userMsg, botMsg: botMsg)
                .environment(hub)
                .environment(router)
                .environment(\.palette, Palette.dark)
                .environment(\.hubCompact, false)
        }
        defer { tearDownHostedWindow(window) }

        // All NSTextView subviews inside multi-select rows must disable hit-testing so clicks pass to the full-row overlay.
        let textViews = findSubviews(ofType: HubSelectableNSTextView.self, in: host)
        XCTAssertGreaterThanOrEqual(textViews.count, 2, "Expected both user and assistant text views in harness")
        for tv in textViews {
            XCTAssertTrue(tv.ignoresHitTesting, "HubSelectableNSTextView must ignore hit-testing in multi-select mode")
            let tvPt = tv.convert(NSPoint(x: tv.bounds.midX, y: tv.bounds.midY), to: tv.superview)
            XCTAssertNil(tv.hitTest(tvPt), "HubSelectableNSTextView.hitTest must return nil in multi-select mode")
        }

        // Full-row click overlays must span nearly the entire content width for both user (top) and bot (bottom) rows.
        let overlays = findSubviews(ofType: HubMacPlainClickNSView.self, in: host)
            .sorted { $0.convert($0.bounds, to: nil).maxY > $1.convert($1.bounds, to: nil).maxY }
        XCTAssertEqual(overlays.count, 2, "Expected one full-row click overlay per selectable message row")
        let userOverlay = overlays[0]
        let botOverlay = overlays[1]
        XCTAssertGreaterThan(userOverlay.bounds.width, 480, "User multi-select row hit target must span full width")
        XCTAssertGreaterThan(botOverlay.bounds.width, 480, "Bot multi-select row hit target must span full width")
        XCTAssertTrue(userOverlay.allowShiftClick, "Multi-select row overlay must allow Shift+Click range selection")

        // 1. Click blank left whitespace of the right-aligned user row -> selects user message.
        let userRowRect = userOverlay.convert(userOverlay.bounds, to: nil)
        let userBlankLeftPt = NSPoint(x: userRowRect.minX + 90, y: userRowRect.midY)
        dispatchLeftClick(in: window, atWindowPoint: userBlankLeftPt)
        XCTAssertTrue(tracker.selectedIds.contains(userMsg.id), "Clicking blank whitespace on user row must select user message")

        // 2. Click directly over the user bubble's text area (right side) -> deselects user message.
        let userBubbleRightPt = NSPoint(x: userRowRect.maxX - 60, y: userRowRect.midY)
        dispatchLeftClick(in: window, atWindowPoint: userBubbleRightPt)
        XCTAssertFalse(tracker.selectedIds.contains(userMsg.id), "Clicking directly on user bubble text must deselect user message")

        // 3. Shift+Click on user row -> re-selects user message cleanly.
        dispatchLeftClick(in: window, atWindowPoint: userBlankLeftPt, modifiers: [.shift])
        XCTAssertTrue(tracker.selectedIds.contains(userMsg.id), "Shift+Click on user row must still trigger selection")

        // 4. Click blank right whitespace of the left-aligned bot row -> selects bot message.
        let botRowRect = botOverlay.convert(botOverlay.bounds, to: nil)
        let botBlankRightPt = NSPoint(x: botRowRect.maxX - 80, y: botRowRect.midY)
        dispatchLeftClick(in: window, atWindowPoint: botBlankRightPt)
        XCTAssertEqual(tracker.selectedIds, Set([userMsg.id, botMsg.id]), "Both user and bot messages must be selected")

        // 5. Click directly over the bot bubble's text area (left side) -> deselects bot message.
        let botBubbleLeftPt = NSPoint(x: botRowRect.minX + 90, y: botRowRect.midY)
        dispatchLeftClick(in: window, atWindowPoint: botBubbleLeftPt)
        XCTAssertEqual(tracker.selectedIds, Set([userMsg.id]), "Clicking bot bubble text must deselect bot message while preserving user selection")
    }

    func testLiveTurnReconcileClearsStaleBusyOnDurableReply() {
        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "dark", initialLangPref: "en")
        let staleTurn = LiveTurn(
            turnId: "turn_reconcile_1",
            sessionId: "ses_r1",
            turn: 2,
            afterMessageId: "u_r2",
            text: "Streaming answer...",
            segmentSeq: 1,
            interimKind: "prose",
            interimText: "Streaming answer..."
        )
        let staleBusyBot = BotStatus(id: "alpha", name: "Alpha", busy: true, liveTurn: staleTurn)
        hub.bots = [staleBusyBot]
        hub.activeChat = "alpha"
        hub.msgs["alpha"] = [ChatMessage(id: "u_r2", botId: "alpha", sessionId: "ses_r1", turn: 2, role: "user", text: "hi")]
        hub.setLiveTurn("alpha", staleTurn)
        hub.setBotTool("alpha", "read_file")

        // Path 1: applyBootstrapSecondary receives durable assistant reply while bot.isBusy is still true.
        let durableReply = ChatMessage(
            id: "a_r2",
            botId: "alpha",
            sessionId: "ses_r1",
            turn: 2,
            role: "assistant",
            text: "Final persisted answer",
            durationMs: 1100
        )
        let boot = BootstrapResp(
            bots: [staleBusyBot],
            activeBotId: "alpha",
            activeMessages: [
                ChatMessage(id: "u_r2", botId: "alpha", sessionId: "ses_r1", turn: 2, role: "user", text: "hi"),
                durableReply
            ]
        )
        let handled = hub.applyBootstrapSecondary(boot, bots: [staleBusyBot], validIds: Set(["alpha"]), seq: hub.connSeq)
        XCTAssertTrue(handled, "applyBootstrapSecondary should handle active bot messages")
        XCTAssertNil(hub.liveTurns["alpha"], "applyBootstrapSecondary must clear liveTurn when durable reply exists even if bot.isBusy was true")
        XCTAssertFalse(hub.bots[0].isBusy, "applyBootstrapSecondary must converge stale busy=true to false")
        XCTAssertNil(hub.bots[0].liveTurn, "applyBootstrapSecondary must clear stale BotStatus.liveTurn")
        XCTAssertNil(hub.tools["alpha"], "applyBootstrapSecondary must clear stale tool indicator")

        // Path 2: direct loadMessages reconciliation helper must not be blocked by stale bot.isBusy == true.
        let staleTurn2 = LiveTurn(
            turnId: "turn_reconcile_2",
            sessionId: "ses_r1",
            turn: 3,
            afterMessageId: "u_r3",
            text: "Partial",
            segmentSeq: 1,
            interimKind: "prose",
            interimText: "Partial"
        )
        hub.bots = [BotStatus(id: "alpha", name: "Alpha", busy: true, liveTurn: staleTurn2)]
        hub.setLiveTurn("alpha", staleTurn2)
        let mergedMsgs = [
            ChatMessage(id: "u_r3", botId: "alpha", sessionId: "ses_r1", turn: 3, role: "user", text: "next"),
            ChatMessage(id: "a_r3", botId: "alpha", sessionId: "ses_r1", turn: 3, role: "assistant", text: "Persisted next")
        ]
        hub.reconcileLiveTurnWithDurableMessages(botId: "alpha", messages: mergedMsgs)
        XCTAssertNil(hub.liveTurns["alpha"], "reconcileLiveTurnWithDurableMessages must clear liveTurn regardless of stale bot.isBusy")
        XCTAssertFalse(hub.bots[0].isBusy, "reconcileLiveTurnWithDurableMessages must converge stale busy=true to false")
    }

    func testAntiReviveGateIgnoresStaleTurnEventsAndTerminalMessageConvergesBusy() {
        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "dark", initialLangPref: "en")
        let turn2 = LiveTurn(
            turnId: "turn_gate_2",
            sessionId: "ses_g",
            turn: 2,
            afterMessageId: "u_g2",
            text: "Working",
            segmentSeq: 1,
            interimKind: "prose",
            interimText: "Working"
        )
        hub.bots = [BotStatus(id: "alpha", name: "Alpha", busy: true, liveTurn: turn2)]
        hub.msgs["alpha"] = [ChatMessage(id: "u_g2", botId: "alpha", sessionId: "ses_g", turn: 2, role: "user", text: "run")]
        hub.setLiveTurn("alpha", turn2)

        // Terminal assistant SSE arrives before bot_status(busy=false) -> must clear liveTurn AND converge busy=false.
        let finalReply = ChatMessage(
            id: "a_g2",
            botId: "alpha",
            sessionId: "ses_g",
            turn: 2,
            role: "assistant",
            text: "Done",
            durationMs: 950
        )
        hub.handleEvent(.message(botId: "alpha", message: finalReply))
        XCTAssertNil(hub.liveTurns["alpha"], "terminal assistant message must clear liveTurn")
        XCTAssertFalse(hub.bots[0].isBusy, "terminal assistant message must converge stale busy=true to false")

        // Stale replay events for turn 2 must NOT resurrect liveTurn or busy=true.
        hub.handleEvent(.turnChunk(
            SSETurnChunkPayload(botId: "alpha", chunk: "late replay", segmentSeq: 1, interimKind: "prose", turnId: "turn_gate_2", afterMessageId: "u_g2", sessionId: "ses_g", turn: 2),
            rawSegmentsData: nil
        ))
        hub.flushAllPendingTurnChunks()
        XCTAssertNil(hub.liveTurns["alpha"], "stale turn_chunk for finished turn must be ignored")

        hub.handleEvent(.toolUse(
            SSEToolUsePayload(botId: "alpha", tool: "bash", seq: 1, turnId: "turn_gate_2", sessionId: "ses_g", turn: 2, afterMessageId: "u_g2")
        ))
        XCTAssertNil(hub.liveTurns["alpha"], "stale tool_use for finished turn must be ignored")
        XCTAssertNil(hub.tools["alpha"], "stale tool_use must not set active tool")

        hub.handleEvent(.botStatus(BotStatus(id: "alpha", name: "Alpha", busy: true, liveTurn: turn2)))
        XCTAssertNil(hub.liveTurns["alpha"], "stale bot_status(busy=true) for finished turn must not resurrect liveTurn")
        XCTAssertFalse(hub.bots[0].isBusy, "stale bot_status(busy=true) for finished turn must not resurrect busy=true")

        // syncLiveTurns on bootstrap/refresh must also refuse to resurrect a finished turn.
        hub.bots = [BotStatus(id: "alpha", name: "Alpha", busy: true, liveTurn: turn2)]
        hub.syncLiveTurns(from: hub.bots)
        XCTAssertNil(hub.liveTurns["alpha"], "syncLiveTurns must not resurrect turn with terminal assistant reply")
        XCTAssertFalse(hub.bots[0].isBusy, "syncLiveTurns must converge stale busy=true when terminal reply is present")

        // A genuinely new turn (turn 3) must NOT be blocked by turn 2's terminal reply.
        hub.msgs["alpha"]?.append(ChatMessage(id: "u_g3", botId: "alpha", sessionId: "ses_g", turn: 3, role: "user", text: "turn 3"))
        hub.handleEvent(.turnChunk(
            SSETurnChunkPayload(botId: "alpha", chunk: "Turn 3 live", segmentSeq: 1, interimKind: "prose", turnId: "turn_gate_3", afterMessageId: "u_g3", sessionId: "ses_g", turn: 3),
            rawSegmentsData: nil
        ))
        hub.flushAllPendingTurnChunks()
        XCTAssertEqual(hub.liveTurns["alpha"]?.turnId, "turn_gate_3", "new turn 3 must not be blocked by turn 2 terminal reply")
        XCTAssertEqual(hub.liveTurns["alpha"]?.text, "Turn 3 live")

        // Mid-turn non-terminal assistant message (no duration/cost/context/tools) must NOT block subsequent chunks in turn 3.
        let midTurnMsg = ChatMessage(id: "a_g3_mid", botId: "alpha", sessionId: "ses_g", turn: 3, role: "assistant", text: "Progress update")
        hub.handleEvent(.message(botId: "alpha", message: midTurnMsg))
        hub.handleEvent(.turnChunk(
            SSETurnChunkPayload(botId: "alpha", chunk: " continues", segmentSeq: 1, interimKind: "prose", turnId: "turn_gate_3", afterMessageId: "u_g3", sessionId: "ses_g", turn: 3),
            rawSegmentsData: nil
        ))
        hub.flushAllPendingTurnChunks()
        XCTAssertEqual(hub.liveTurns["alpha"]?.text, "Turn 3 live continues", "mid-turn non-terminal assistant message must not block turn chunks")
    }

    func testUTF16OffsetIdempotentChunkMergeWithCJKAndEmoji() {
        // Direct UTF-16 offset helper checks with CJK + 4-byte emoji surrogate pairs.
        // "\u{4F60}\u{597D}\u{1F600}\u{4E16}\u{754C}" has UTF-16 length: 1 + 1 + 2 + 1 + 1 = 6.
        let baseCJK = "\u{4F60}\u{597D}\u{1F600}\u{4E16}\u{754C}"
        XCTAssertEqual(baseCJK.utf16.count, 6)

        // Exact duplicate chunk -> no-op.
        let dup = mergeStreamChunkByUTF16Offset(existing: baseCJK, currentOffset: 6, chunk: "\u{1F600}\u{4E16}\u{754C}", chunkOffset: 2, maxChars: 64 * 1024)
        XCTAssertEqual(dup.text, baseCJK)
        XCTAssertEqual(dup.nextOffset, 6)
        XCTAssertEqual(dup.appended, "")

        // Partial overlap across emoji boundary -> appends ONLY uncovered suffix "\u{548C}\u{5E73}".
        let partial = mergeStreamChunkByUTF16Offset(existing: baseCJK, currentOffset: 6, chunk: "\u{1F600}\u{4E16}\u{754C}\u{548C}\u{5E73}", chunkOffset: 2, maxChars: 64 * 1024)
        XCTAssertEqual(partial.text, baseCJK + "\u{548C}\u{5E73}")
        XCTAssertEqual(partial.nextOffset, 8)
        XCTAssertEqual(partial.appended, "\u{548C}\u{5E73}")

        // Surrogate-pair mid-cut safety: must never crash if malformed offset lands on trailing surrogate.
        let safeCut = utf16Suffix(of: "A\u{1F600}B", droppingUTF16Prefix: 2)
        XCTAssertEqual(safeCut, "B")

        // Legacy server (chunkOffset == nil) appends unconditionally for backward compatibility.
        let legacy = mergeStreamChunkByUTF16Offset(existing: "Hi", currentOffset: nil, chunk: " there", chunkOffset: nil, maxChars: 64 * 1024)
        XCTAssertEqual(legacy.text, "Hi there")
        XCTAssertNil(legacy.nextOffset)

        // Full HubStore snapshot + replayed/overlapping turn_chunk end-to-end idempotency.
        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "dark", initialLangPref: "en")
        let snapshot = LiveTurn(
            turnId: "turn_utf16_1",
            sessionId: "ses_u16",
            turn: 1,
            text: baseCJK,
            segmentSeq: 1,
            interimKind: "prose",
            interimText: baseCJK,
            textOffset: 6,
            interimOffset: 6
        )
        hub.mergeLiveTurn("alpha", incoming: snapshot)

        // Replayed duplicate chunk (offset 0, len 4) -> must NOT duplicate prefix.
        hub.handleEvent(.turnChunk(
            SSETurnChunkPayload(botId: "alpha", chunk: "\u{4F60}\u{597D}\u{1F600}", segmentSeq: 1, interimKind: "prose", turnId: "turn_utf16_1", sessionId: "ses_u16", turn: 1, textOffset: 0, interimOffset: 0),
            rawSegmentsData: nil
        ))
        // Partially overlapping chunk (offset 2, covers "\u{1F600}\u{4E16}\u{754C}" + new "\u{548C}\u{5E73}") -> must append only "\u{548C}\u{5E73}".
        hub.handleEvent(.turnChunk(
            SSETurnChunkPayload(botId: "alpha", chunk: "\u{1F600}\u{4E16}\u{754C}\u{548C}\u{5E73}", segmentSeq: 1, interimKind: "prose", turnId: "turn_utf16_1", sessionId: "ses_u16", turn: 1, textOffset: 2, interimOffset: 2),
            rawSegmentsData: nil
        ))
        // Contiguous next chunk (offset 8) -> appends cleanly.
        hub.handleEvent(.turnChunk(
            SSETurnChunkPayload(botId: "alpha", chunk: "!", segmentSeq: 1, interimKind: "prose", turnId: "turn_utf16_1", sessionId: "ses_u16", turn: 1, textOffset: 8, interimOffset: 8),
            rawSegmentsData: nil
        ))
        hub.flushAllPendingTurnChunks()

        XCTAssertEqual(hub.liveTurns["alpha"]?.text, baseCJK + "\u{548C}\u{5E73}!", "UTF-16 offset merge must eliminate duplicate/partial replay concatenation in text")
        XCTAssertEqual(hub.liveTurns["alpha"]?.interimText, baseCJK + "\u{548C}\u{5E73}!", "UTF-16 offset merge must eliminate duplicate/partial replay in interimText")
        XCTAssertEqual(hub.liveTurns["alpha"]?.textOffset, 9)
        XCTAssertEqual(hub.liveTurns["alpha"]?.interimOffset, 9)

        // Segment 2 starts fresh interimOffset while textOffset continues monotonically.
        hub.handleEvent(.turnChunk(
            SSETurnChunkPayload(botId: "alpha", chunk: "\nSeg2", segmentSeq: 2, interimKind: "prose", interimText: "Seg2", turnId: "turn_utf16_1", sessionId: "ses_u16", turn: 1, textOffset: 9, interimOffset: 0),
            rawSegmentsData: nil
        ))
        hub.handleEvent(.turnChunk(
            SSETurnChunkPayload(botId: "alpha", chunk: " ok", segmentSeq: 2, interimKind: "prose", turnId: "turn_utf16_1", sessionId: "ses_u16", turn: 1, textOffset: 14, interimOffset: 4),
            rawSegmentsData: nil
        ))
        hub.flushAllPendingTurnChunks()

        XCTAssertEqual(hub.liveTurns["alpha"]?.text, baseCJK + "\u{548C}\u{5E73}!\nSeg2 ok")
        XCTAssertEqual(hub.liveTurns["alpha"]?.interimText, "Seg2 ok")
        XCTAssertEqual(hub.liveTurns["alpha"]?.textOffset, 17)
        XCTAssertEqual(hub.liveTurns["alpha"]?.interimOffset, 7)
    }

    func testLiveTurnCrossTurnIsolationDuringHandoffToolUseAndSteer() {
        let hub = HubStore(autoConnect: false, ephemeralPrefs: true, initialThemePref: "dark", initialLangPref: "en")
        hub.bots = [BotStatus(id: "alpha", name: "Alpha", busy: true)]
        hub.msgs["alpha"] = [
            ChatMessage(id: "u_1", botId: "alpha", sessionId: "ses_iso", turn: 1, role: "user", text: "status?")
        ]

        // 1. Turn 1 streams prose, then bot_status(busy=false) arrives ahead of durable reply -> handoff grace.
        let turn1 = LiveTurn(
            turnId: "ses_iso:1:1000",
            sessionId: "ses_iso",
            turn: 1,
            startedAt: 1000,
            afterMessageId: "u_1",
            text: "Dispatching background check now.",
            segmentSeq: 1,
            interimKind: "prose",
            interimText: "Dispatching background check now."
        )
        hub.setLiveTurn("alpha", turn1)
        hub.handleEvent(.botStatus(BotStatus(id: "alpha", name: "Alpha", busy: false)))
        XCTAssertNotNil(hub.liveTurns["alpha"], "Turn 1 should be held during handoff grace")
        XCTAssertNotNil(hub.liveTurnHandoffTasks["alpha"], "handoff task should be active")

        // 2. Turn 2 begins with bot_status(busy=true, liveTurn=nil) -> must clear Turn 1's held prose/timer immediately.
        hub.handleEvent(.botStatus(BotStatus(id: "alpha", name: "Alpha", busy: true, liveTurn: nil)))
        XCTAssertNil(hub.liveTurns["alpha"], "bot_status(busy=true, liveTurn=nil) must clear held Turn 1 liveTurn")
        XCTAssertNil(hub.liveTurnHandoffTasks["alpha"], "handoff task must be cancelled on new busy status")

        // 3. Re-enter handoff grace for Turn 1, then Turn 2 starts directly with a minimal tool_use (empty turnId).
        // Must NOT merge Turn 2's tool_use into Turn 1's held prose or startedAt timer.
        hub.setLiveTurn("alpha", turn1)
        hub.handleEvent(.botStatus(BotStatus(id: "alpha", name: "Alpha", busy: false)))
        XCTAssertNotNil(hub.liveTurnHandoffTasks["alpha"])
        hub.handleEvent(.toolUse(SSEToolUsePayload(botId: "alpha", tool: "task_spawn", seq: 1, turnId: nil, startedAt: 9000)))
        XCTAssertEqual(hub.liveTurns["alpha"]?.lastTool, "task_spawn")
        XCTAssertNil(hub.liveTurns["alpha"]?.text, "minimal tool_use after handoff must not inherit Turn 1 text")
        XCTAssertNil(hub.liveTurns["alpha"]?.interimText, "minimal tool_use after handoff must not inherit Turn 1 interimText")
        XCTAssertEqual(hub.liveTurns["alpha"]?.startedAt, 9000, "new turn must not inherit Turn 1 startedAt timer")

        // 4. turn_steered moving anchor from u_1 -> u_2 even with empty/matching turnId must reset prose & timer.
        hub.setLiveTurn("alpha", turn1)
        hub.handleEvent(.turnSteered(SSETurnSteeredPayload(
            botId: "alpha",
            taskId: nil,
            messageId: "u_2",
            sessionId: "ses_iso",
            turn: 1,
            turnId: "ses_iso:1:1000",
            afterMessageId: "u_2",
            startedAt: 15000
        )))
        XCTAssertEqual(hub.liveTurns["alpha"]?.afterMessageId, "u_2")
        XCTAssertNil(hub.liveTurns["alpha"]?.text, "turn_steered to new afterMessageId must clear previous prose")
        XCTAssertNil(hub.liveTurns["alpha"]?.interimText, "turn_steered to new afterMessageId must clear previous interimText")
        XCTAssertEqual(hub.liveTurns["alpha"]?.startedAt, 15000, "turn_steered to new afterMessageId must reset timer")

        // 5. hasTerminalAssistantReplyForTurn must NOT drop Turn 2 or post-steer :s1 events before u_2 lands in msgs.
        let unnumberedTurn1Reply = ChatMessage(
            id: "a_1_unnum",
            botId: "alpha",
            sessionId: "ses_iso",
            turn: nil,
            role: "assistant",
            text: "Turn 1 reply",
            durationMs: 800
        )
        let preSteerCheckpointReply = ChatMessage(
            id: "a_1_ckpt",
            botId: "alpha",
            sessionId: "ses_iso",
            turn: 1,
            role: "assistant",
            text: "Pre-steer reply",
            durationMs: 800
        )
        XCTAssertFalse(
            hasTerminalAssistantReplyForTurn(
                messages: [hub.msgs["alpha"]![0], unnumberedTurn1Reply],
                turn: 2,
                sessionId: "ses_iso",
                afterMessageId: "u_2_not_yet_landed",
                turnId: "ses_iso:2:2000"
            ),
            "unnumbered Turn 1 reply must not drop Turn 2 events before u_2 lands"
        )
        XCTAssertFalse(
            hasTerminalAssistantReplyForTurn(
                messages: [hub.msgs["alpha"]![0], preSteerCheckpointReply],
                turn: 1,
                sessionId: "ses_iso",
                afterMessageId: "u_2_steer_not_yet_landed",
                turnId: "ses_iso:1:2000:s1"
            ),
            "pre-steer checkpoint assistant reply must not drop post-steer :s1 events before u_2 lands"
        )

        // 6. Stale bot_status(busy=true, liveTurn=turn1) after Turn 1 terminal reply clears stale active liveTurn too.
        hub.msgs["alpha"] = [
            ChatMessage(id: "u_1", botId: "alpha", sessionId: "ses_iso", turn: 1, role: "user", text: "status?"),
            preSteerCheckpointReply
        ]
        hub.setLiveTurn("alpha", turn1)
        hub.handleEvent(.botStatus(BotStatus(id: "alpha", name: "Alpha", busy: true, liveTurn: turn1)))
        XCTAssertNil(hub.liveTurns["alpha"], "stale bot_status for finished turn must clear matching active liveTurn")
    }

    func testMacComposerEnablesVerticalScrollerWhenCrossingExactMaxHeightBoundary() {
        let container = HubComposerTextContainer()
        container.frame = NSRect(x: 0, y: 0, width: 420, height: 132)
        container.textView.font = AppFont.platformFont(.body)

        var reportedHeights: [CGFloat] = []
        container.onHeightChange = { reportedHeights.append($0) }

        // First find an exact line count whose total height lands right at maxHeight (no overflow yet),
        // then append more lines to verify the early-return path never leaves hasVerticalScroller stuck false.
        let lineH = ceil(container.textView.font?.boundingRectForFont.height ?? 17)
        let exactBoundaryLines = max(1, Int(floor((container.maxHeight - container.textView.textContainerInset.height * 2) / max(1, lineH))))
        let boundaryText = (1...exactBoundaryLines).map { "Line \($0)" }.joined(separator: "\n")
        container.textView.string = boundaryText
        container.recomputeHeight(async: false)

        // Force maxHeight right onto the measured total so total == maxHeight (previously fell into [maxHeight-0.5, maxHeight+1] dead band).
        if let lm = container.textView.layoutManager, let tc = container.textView.textContainer {
            lm.ensureLayout(for: tc)
            let exactTotal = ceil(lm.usedRect(for: tc).height) + container.textView.textContainerInset.height * 2
            container.maxHeight = exactTotal
            container.recomputeHeight(async: false)
            XCTAssertFalse(container.scrollView.hasVerticalScroller, "exact maxHeight fit should not show vertical scroller yet")
        }

        // Now keep typing additional lines beyond maxHeight.
        container.textView.string = boundaryText + "\nExtra line 1\nExtra line 2\nExtra line 3"
        container.recomputeHeight(async: false)

        XCTAssertTrue(container.scrollView.hasVerticalScroller, "overflowing macOS composer MUST enable vertical scroller even after touching exact maxHeight")
        XCTAssertEqual(reportedHeights.last ?? 0, container.maxHeight, accuracy: 0.5, "reported composer height must stay capped at maxHeight")

        // Clearing resets vertical scroller and restores minHeight.
        container.textView.string = ""
        container.recomputeHeight(async: false)
        XCTAssertFalse(container.scrollView.hasVerticalScroller, "clearing draft must disable vertical scroller")
        XCTAssertEqual(reportedHeights.last ?? 0, container.minHeight, accuracy: 0.5)
    }
}
