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
}
