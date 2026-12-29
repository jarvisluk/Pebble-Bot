import AppKit
import Foundation
import Observation
import SwiftUI

// Reproducible microbenchmark and correctness checks for Run 20261229f Apple client optimizations.
// Measures MarkdownText.buildInlineAttributed (useCache: false) across:
//   1. Prose heavy with 'h' characters (with one inline token so the main loop executes)
//   2. Realistic mixed markdown reply (code, bold, links, HTML, math, bare URLs)
//   3. Unclosed '<a ' run (200 occurrences without '>')
//   4. Unclosed '$' tokens (200 occurrences of '$FOO ')
//   5. CJK + English mixed prose with bold/code
//
// Run with:
//   swiftc -O -j8 -parse-as-library \
//     apps/apple/Pebble/Theme.swift \
//     apps/apple/Pebble/PebbleCore.swift \
//     apps/apple/Pebble/Models.swift \
//     apps/apple/Pebble/Markdown.swift \
//     apps/apple/Pebble/Markdown/MarkdownParser.swift \
//     apps/apple/Pebble/Markdown/MarkdownInline.swift \
//     apps/apple/Pebble/Markdown/MarkdownMath.swift \
//     apps/apple/Pebble/Markdown/WorkspaceLinkResolver.swift \
//     apps/apple/Pebble/PlatformMarkdownSelection.swift \
//     apps/apple/Bench/Run20261229fPerfBench.swift \
//     -o /tmp/perf20261229f && /tmp/perf20261229f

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
let zhStrings: [String: String] = ["codeTag": "[代码]", "mdImageFallback": "[图片]", "mdImageFallbackAlt": "[图片：{alt}]"] // i18n:allow-cjk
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

private func nowNs() -> UInt64 {
    var ts = timespec()
    clock_gettime(CLOCK_MONOTONIC, &ts)
    return UInt64(ts.tv_sec) * 1_000_000_000 + UInt64(ts.tv_nsec)
}

private func measureMs(_ label: String, iters: Int, _ body: () -> Int) {
    _ = body() // warmup
    let t0 = nowNs()
    var sink = 0
    for _ in 0..<iters {
        sink &+= body()
    }
    let dtMs = Double(nowNs() - t0) / 1_000_000.0
    print(String(format: "%-54s %8.2f ms (iters=%d, sink=%d)", (label as NSString).utf8String!, dtMs, iters, sink))
}

@main
struct Run20261229fPerfBench {
    static func main() {
        L.lang = "en"
        let palette = Palette.dark
        MarkdownText.clearCaches()

        func render(_ s: String) -> AttributedString {
            MarkdownText.buildInlineAttributed(s, palette: palette, baseColor: palette.text, colorTag: 1, useCache: false)
        }

        // --- Correctness assertions ---
        // 1. Bare URLs (valid, trailing punct, truncated/invalid prefixes)
        let urlAttr = render("Check https://example.com/path?a=1. Also http://test.org/ok, plus http:/bad https:/bad h ht htt http https https:")
        let links = urlAttr.runs.compactMap { $0.link?.absoluteString }
        precondition(links.contains("https://example.com/path?a=1"), "missing https bare url")
        precondition(links.contains("http://test.org/ok"), "missing http bare url")
        precondition(links.count == 2, "unexpected bare urls: \(links)")
        let urlText = String(urlAttr.characters)
        precondition(urlText.contains("http:/bad https:/bad h ht htt http https https:"), "truncated prefixes altered")

        // 2. Inline math, prices, escaped dollar, mixed dollar edge case
        let mathAttr = render("Compute $x+1$ and keep $10 and $20 literal, also \\$y.")
        let mathText = String(mathAttr.characters)
        precondition(mathText.contains("x") && mathText.contains("$10 and $20") && mathText.contains("$y"), "math/price/escape mismatch: \(mathText)")
        let mixedDollar = render("$a $10 $b$")
        precondition(String(mixedDollar.characters).contains("$a $10"), "mixed dollar prefix mismatch")

        // 3. Unclosed angle brackets (must preserve verbatim, and still parse valid tag when '>' exists)
        let unclosedAngle = String(repeating: "<a ", count: 200)
        precondition(String(render(unclosedAngle).characters) == unclosedAngle, "unclosed angle mismatch")
        let angleThenBold = String(repeating: "<a ", count: 10) + "<b>bold</b>"
        precondition(String(render(angleThenBold).characters).contains("bold"), "bold after unclosed <a failed")
        let angleBeyond512 = "<a " + String(repeating: "x", count: 520) + "<b>bold</b>"
        precondition(String(render(angleBeyond512).characters).contains("bold"), "bold beyond 512 chars failed")

        // 4. Unclosed dollar runs
        let unclosedDollars = String(repeating: "$FOO ", count: 200)
        precondition(String(render(unclosedDollars).characters) == unclosedDollars, "unclosed dollar mismatch")

        // 5. CJK + English mixed prose
        let cjkSample = "这里有 **重要结果** 和 `status_ok`，请查看 https://example.com/report 并确认。" // i18n:allow-cjk
        let cjkAttr = render(cjkSample)
        precondition(cjkAttr.runs.contains { $0.link?.absoluteString == "https://example.com/report" }, "CJK bare url failed")
        precondition(String(cjkAttr.characters).contains("status_ok"), "CJK inline code failed") // i18n:allow-cjk

        // --- Benchmarks ---
        // Workload 1: 'h'-heavy English prose with one inline token (forces main loop)
        let hHeavy = String(repeating: "The high throughput hash header has the threshold shifted higher through health checks. ", count: 18) + "`ok`"
        measureMs("buildInlineAttributed (h-heavy prose ~1.5KB)", iters: 1500) {
            render(hHeavy).characters.count
        }

        // Workload 2: Realistic mixed markdown reply
        let mixed = """
        Summary of **deployment** on `mac-mini` and `predator`: see [docs](https://example.com/docs) or https://status.example.com/live. \
        Latency dropped from <b>42ms</b> to <strong>18ms</strong> with <code>fastPath()</code> and $O(n)$ scan, cost $10 vs $20.
        """
        let mixedLong = String(repeating: mixed + " ", count: 5)
        measureMs("buildInlineAttributed (mixed markdown ~1.2KB)", iters: 1000) {
            render(mixedLong).characters.count
        }

        // Workload 3: Unclosed '<a ' run (200x, no '>')
        measureMs("buildInlineAttributed (200x unclosed '<a ')", iters: 400) {
            render(unclosedAngle).characters.count
        }

        // Workload 4: Unclosed '$' tokens (200x '$FOO ')
        measureMs("buildInlineAttributed (200x unclosed '$FOO ')", iters: 1500) {
            render(unclosedDollars).characters.count
        }

        // Workload 5: CJK + English mixed prose
        let cjkLong = String(repeating: cjkSample + " ", count: 12)
        measureMs("buildInlineAttributed (CJK+EN mixed ~0.9KB)", iters: 1500) {
            render(cjkLong).characters.count
        }
    }
}
