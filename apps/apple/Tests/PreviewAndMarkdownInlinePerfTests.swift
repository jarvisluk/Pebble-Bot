import AppKit
import Foundation
import Observation
import SwiftUI

struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String }
struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }
struct IntranetDevicePickPrompt {
    struct Candidate: Identifiable { var id: String; var target: String; var port: Int; var deviceName: String; var title: String? }
    var botId: String; var port: Int; var path: String; var candidates: [Candidate]
}
@Observable
final class HubStore {
    var bots: [BotStatus] = []
    var pendingIntranetPick: IntranetDevicePickPrompt? = nil
    func bot(for id: String) -> BotStatus? { bots.first { $0.id == id } }
    func t(_ key: String, _ vars: [String: Any] = [:]) -> String { L.t(key, vars) }
    func showToast(_ msg: String) {}
    func routeLoopbackLink(_ loopback: ParsedLoopbackLink, botId: String, taskId: String?, messageRole: String?, originHost: String?, router: Router) {}
}
@Observable
final class Router {
    var selected: String? = nil
    func openStage(botId: String, tab: StageTab, replaceNew: Bool) {}
}
let enStrings: [String: String] = ["codeTag": "[code]", "mdImageFallback": "[Image]", "mdImageFallbackAlt": "[Image: {alt}]"]
let zhStrings: [String: String] = ["codeTag": "[代码]", "mdImageFallback": "[图片]", "mdImageFallbackAlt": "[图片：{alt}]"]
typealias PlatformImage = NSImage
typealias PlatformColor = NSColor
func platformColorToHex(_ c: Color) -> String? { nil }
let platformIsTouch = false
let platformMinHitTarget: CGFloat = 28
func copyToClipboard(_ text: String) {}
enum PebbleMotion {
    static let fast: Animation = .easeOut(duration: 0.15)
    static func withMotion(_ animation: Animation, reduceMotion: Bool, _ body: () -> Void) { body() }
}
extension View {
    func hubBorderlessMenu() -> some View { self }
}
enum AppFont {
    enum Role { case caption, secondary, body, cardTitle, title, hero }
    static let body: CGFloat = 14
    static func font(_ role: Role, weight: Font.Weight = .regular, design: Font.Design = .default) -> Font { .system(size: 14, weight: weight, design: design) }
    static func platformFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont { NSFont.systemFont(ofSize: 14, weight: weight) }
    static func platformMonospacedFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont { NSFont.monospacedSystemFont(ofSize: 13, weight: weight) }
    static func scaledPointSize(_ role: Role, for dynamicTypeSize: DynamicTypeSize) -> CGFloat { 14 }
}

@main
struct PreviewAndMarkdownInlinePerfTests {
    static func expect(_ condition: Bool, _ message: String) {
        if !condition {
            fputs("FAIL: \(message)\n", stderr)
            exit(1)
        }
    }

    static func main() {
        L.lang = "en"
        let palette = Palette.dark
        MarkdownText.clearCaches()

        // 1. plainPreviewUncached correctness checks
        expect(plainPreviewUncached("") == "", "empty preview")
        expect(plainPreviewUncached("All checks passed on main branch with zero warnings.") == "All checks passed on main branch with zero warnings.", "clean ASCII preview")
        expect(plainPreviewUncached("已合并主分支并通过全部测试。") == "已合并主分支并通过全部测试。", "clean CJK preview")
        expect(plainPreviewUncached("  leading and trailing  ") == "leading and trailing", "trim spaces")
        expect(plainPreviewUncached("double  space   collapse") == "double space collapse", "collapse double spaces")
        expect(plainPreviewUncached("line1\n\tline2") == "line1 line2", "collapse newline and tab")
        expect(plainPreviewUncached("# Heading *bold* `code`") == "Heading bold code", "strip markdown ascii")
        expect(plainPreviewUncached("hello\u{00A0}world") == "hello world", "collapse nbsp")
        expect(plainPreviewUncached("hello\u{3000}world") == "hello world", "collapse ideographic space")
        expect(plainPreviewUncached("See [docs](https://example.com) now") == "See docs now", "markdown link")
        expect(plainPreviewUncached("Before ```swift\nlet x = 1\n``` after") == "Before code after", "fenced code")

        // 2. MarkdownInline correctness checks
        let htmlSample = "Check <b>bold</b>, <strong>strong</strong>, <i>italic</i>, <em>em</em>, <u>u</u>, <s>s</s>, <del>del</del>, <code>code()</code>, <kbd>Cmd+K</kbd>, <mark>hi</mark>, <sup>2</sup>, <sub>i</sub>, <a href=\"https://example.com/a\">link</a>, <https://example.com/b>, <mailto:a@b.com>, <file:///tmp/x>, <notalink>, and `inline_code_span`."
        let htmlAttr = MarkdownText.buildInlineAttributed(htmlSample, palette: palette, baseColor: palette.text, colorTag: 1, useCache: false)
        let htmlText = String(htmlAttr.characters)
        expect(htmlText.contains("bold"), "html <b> preserved")
        expect(htmlText.contains("strong"), "html <strong> preserved")
        expect(htmlText.contains("code()"), "html <code> preserved")
        expect(htmlText.contains("Cmd+K"), "html <kbd> preserved")
        expect(htmlText.contains("link"), "html <a> preserved")
        expect(htmlText.contains("https://example.com/b"), "autolink preserved")
        expect(htmlText.contains("mailto:a@b.com"), "mailto autolink preserved")
        expect(htmlText.contains("<notalink>"), "unknown angle tag kept literal")
        expect(htmlText.contains("inline_code_span"), "backtick code preserved")

        // 2b. Edge-case correctness for unmatched parens & multi-backtick exhaustion tracking
        let unmatchedLinks = String(repeating: "[x](y ", count: 200)
        let unmatchedLinksOut = String(MarkdownText.buildInlineAttributed(unmatchedLinks, palette: palette, baseColor: palette.text, colorTag: 1, useCache: false).characters)
        expect(unmatchedLinksOut == unmatchedLinks, "unmatched link parens preserved verbatim")

        let unmatchedImgs = String(repeating: "![x](y ", count: 200)
        let unmatchedImgsOut = String(MarkdownText.buildInlineAttributed(unmatchedImgs, palette: palette, baseColor: palette.text, colorTag: 1, useCache: false).characters)
        expect(unmatchedImgsOut == unmatchedImgs, "unmatched image parens preserved verbatim")

        let unmatchedLinksWithClose = String(repeating: "[x](y ", count: 800) + ")"
        let unmatchedLinksWithCloseOut = String(MarkdownText.buildInlineAttributed(unmatchedLinksWithClose, palette: palette, baseColor: palette.text, colorTag: 1, useCache: false).characters)
        expect(unmatchedLinksWithCloseOut == unmatchedLinksWithClose, "unmatched link parens with trailing ')' preserved verbatim")

        let unmatchedImgsWithClose = String(repeating: "![x](y ", count: 800) + ")"
        let unmatchedImgsWithCloseOut = String(MarkdownText.buildInlineAttributed(unmatchedImgsWithClose, palette: palette, baseColor: palette.text, colorTag: 1, useCache: false).characters)
        expect(unmatchedImgsWithCloseOut == unmatchedImgsWithClose, "unmatched image parens with trailing ')' preserved verbatim")

        let nextLineLink = MarkdownText.buildInlineAttributed("[x](y\n[docs](https://example.com)", palette: palette, baseColor: palette.text, colorTag: 1, useCache: false)
        expect(nextLineLink.runs.contains { $0.link?.absoluteString == "https://example.com" }, "link on next line after unmatched paren still links")

        let sameLineAfterClose = MarkdownText.buildInlineAttributed("[a]((b) [docs](https://example.com)", palette: palette, baseColor: palette.text, colorTag: 1, useCache: false)
        expect(sameLineAfterClose.runs.contains { $0.link?.absoluteString == "https://example.com" }, "link after unmatched '(' with ')' on same line still links")

        let nestedParenLink = MarkdownText.buildInlineAttributed("[wiki](https://en.wikipedia.org/wiki/Foo_(bar))", palette: palette, baseColor: palette.text, colorTag: 1, useCache: false)
        expect(nestedParenLink.runs.contains { $0.link?.absoluteString == "https://en.wikipedia.org/wiki/Foo_(bar)" }, "nested paren link preserved")

        let unclosedDoubleTick = MarkdownText.buildInlineAttributed("prefix ``unclosed prose", palette: palette, baseColor: palette.text, colorTag: 1, useCache: false)
        expect(String(unclosedDoubleTick.characters) == "prefix ``unclosed prose", "unclosed multi-backtick preserved verbatim")

        // 2c. Shared single-pass UTF-8 interactive link & HTTP prefix detector checks
        expect(markdownContainsInteractiveLink("[docs](https://example.com)"), "markdown link detected")
        expect(markdownContainsInteractiveLink("see ]("), "bare ]( detected")
        expect(markdownContainsInteractiveLink("http://example.com"), "http:// detected")
        expect(markdownContainsInteractiveLink("https://example.com"), "https:// detected")
        expect(!markdownContainsInteractiveLink("http:/almost"), "truncated http:/ ignored")
        expect(!markdownContainsInteractiveLink("https:/almost"), "truncated https:/ ignored")
        expect(!markdownContainsInteractiveLink("high throughput hash header"), "plain h-heavy prose has no link")
        expect(!markdownContainsInteractiveLink((String(repeating: "hh", count: 2000) as NSString) as String), "bridged NSString h-run has no link")
        expect(markdownContainsInteractiveLink((String(repeating: "h", count: 500) + "https://a.co" as NSString) as String), "bridged NSString trailing https link detected")
        expect(markdownHasHTTPPrefix("http://example.com"), "http prefix")
        expect(markdownHasHTTPPrefix("HTTPS://EXAMPLE.COM/img.png"), "uppercase https prefix")
        expect(!markdownHasHTTPPrefix("ftp://example.com"), "ftp rejected")
        expect(!markdownHasHTTPPrefix("http:/example.com"), "malformed http rejected")
        expect(!markdownHasHTTPPrefix("file:///tmp/a.png"), "file scheme rejected")

        // 3. Benchmark: plainPreviewUncached on clean messages (most common chat row preview path)
        let cleanSamples = [
            "Deployment succeeded on mac-mini and predator without any errors or regressions in the pipeline.",
            "All 30 Swift contract tests passed cleanly in under 4 seconds with zero warnings reported.",
            "Updated the configuration snapshot handler and verified reload behavior on both desktop and mobile.",
            "已同步最新提交到远端仓库并完成了苹果端和安卓端的双端编译校验。",
            "Summary: latency dropped by 18ms p95 after removing redundant heap allocations in the hot path."
        ]
        var previewGuard = 0
        let tPreview0 = CFAbsoluteTimeGetCurrent()
        for _ in 0..<20000 {
            for s in cleanSamples {
                previewGuard &+= plainPreviewUncached(s).utf8.count
            }
        }
        let previewMs = (CFAbsoluteTimeGetCurrent() - tPreview0) * 1000.0
        expect(previewGuard > 0, "previewGuard non-zero")

        // 4. Benchmark: MarkdownInline buildInlineAttributed (useCache: false) with HTML tags, autolinks, and backtick code
        let inlineLong = htmlSample + " " + String(repeating: "Some prose with `token_value` and `another_key` plus <foo> and <code>let x = 1</code> and <strong>important</strong>. ", count: 6)
        var inlineGuard = 0
        let tInline0 = CFAbsoluteTimeGetCurrent()
        for _ in 0..<1000 {
            inlineGuard &+= MarkdownText.buildInlineAttributed(inlineLong, palette: palette, baseColor: palette.text, colorTag: 1, useCache: false).characters.count
        }
        let inlineMs = (CFAbsoluteTimeGetCurrent() - tInline0) * 1000.0
        expect(inlineGuard > 0, "inlineGuard non-zero")

        print(String(format: "PASS: plainPreview_clean_100k=%.2fms markdown_inline_1k=%.2fms", previewMs, inlineMs))
    }
}
