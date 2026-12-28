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
@Observable final class HubStore {
    var bots: [BotStatus] = []; var pendingIntranetPick: IntranetDevicePickPrompt? = nil
    func bot(for id: String) -> BotStatus? { bots.first { $0.id == id } }
    func t(_ key: String, _ vars: [String: Any] = [:]) -> String { L.t(key, vars) }
    func showToast(_ msg: String) {}
    func routeLoopbackLink(_ loopback: ParsedLoopbackLink, botId: String, taskId: String?, messageRole: String?, originHost: String?, router: Router) {}
}
@Observable final class Router { var selected: String? = nil; func openStage(botId: String, tab: StageTab, replaceNew: Bool) {} }
enum StageStateOps {
    static func fileTab(path: String) -> StageTab { StageTab(id: path, kind: .file, rawKind: "file", title: path) }
    static func filesTab(title: String, path: String) -> StageTab { StageTab(id: path, kind: .files, rawKind: "files", title: title) }
    static func browserTab(target: String, port: Int, deviceName: String, title: String?, path: String, botId: String, defaultTitle: String) -> StageTab { StageTab(id: "\(target):\(port)", kind: .browser, rawKind: "browser", title: title ?? defaultTitle) }
    static func basename(of path: String) -> String { (path as NSString).lastPathComponent }
}
enum ChatBubbleFold {
    static func shouldToggleOnPlainClick(clickCount: Int, hasModifier: Bool, hadSelectionBefore: Bool, hasSelectionAfter: Bool, clickedLink: Bool, dragDistance: Double) -> Bool { false }
}
func parseISO(_ raw: String) -> Date? { nil }
enum L {
    static var lang: String = "en"
    static func t(_ key: String) -> String { enStrings[key] ?? key }
    static func t(_ key: String, _ args: [String: Any]) -> String { enStrings[key] ?? key }
}
func fastSplitLines(_ s: String) -> [Substring] {
    s.split(separator: "\n", omittingEmptySubsequences: false)
}
func fastTrimWhitespace(_ s: String) -> String {
    s.trimmingCharacters(in: .whitespacesAndNewlines)
}
struct CodeCard: View, Equatable { var lang: String; var code: String; var body: some View { Text(code) } }
struct DetailsBlockView<Content: View>: View { var summary: String; var initiallyOpen: Bool; @ViewBuilder var content: () -> Content; var body: some View { content() } }
struct TableBlockView<Cell: View>: View { var headers: [String]; var aligns: [MarkdownText.TableAlign]; var rows: [[String]]; var inlineBuilder: (String, Bool, Bool) -> Cell; var body: some View { EmptyView() } }
struct MarkdownImageView: View { var alt: String; var urlString: String; var body: some View { EmptyView() } }
let enStrings: [String: String] = ["mdDetails": "Details", "mdImageFallback": "[Image]", "mdImageFallbackAlt": "[Image: {alt}]"]
let zhStrings: [String: String] = ["mdDetails": "详情", "mdImageFallback": "[图片]", "mdImageFallbackAlt": "[图片：{alt}]"]
typealias PlatformImage = NSImage; typealias PlatformColor = NSColor
func platformColorToHex(_ c: Color) -> String? { nil }
let platformIsTouch = false; let platformMinHitTarget: CGFloat = 28
func copyToClipboard(_ text: String) {}
enum PebbleMotion { static let fast: Animation = .easeOut(duration: 0.15); static func withMotion(_ a: Animation, reduceMotion: Bool, _ b: () -> Void) { b() } }
extension View { func hubBorderlessMenu() -> some View { self } }
enum AppFont {
    enum Role { case caption, secondary, body, cardTitle, title, hero }
    static let body: CGFloat = 14
    static func font(_ role: Role, weight: Font.Weight = .regular, design: Font.Design = .default) -> Font { .system(size: 14, weight: weight, design: design) }
    static func platformFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont { NSFont.systemFont(ofSize: 14, weight: weight) }
    static func platformMonospacedFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont { NSFont.monospacedSystemFont(ofSize: 13, weight: weight) }
    static func scaledPointSize(_ role: Role, for dynamicTypeSize: DynamicTypeSize) -> CGFloat { 14 }
}

// Legacy NSLock + Color-hashed wipe-all cache for direct A/B comparison in the same binary.
private struct LegacyMathCacheKey: Hashable {
    let expr: String
    let sizeKey: Int
    let displayMode: Bool
    let color: Color
    func hash(into h: inout Hasher) {
        h.combine(sizeKey); h.combine(displayMode); h.combine(color)
        h.combine(expr.utf8.count); h.combine(expr)
    }
}
private let legacyMathLock = NSLock()
private var legacyMathCache: [LegacyMathCacheKey: AttributedString] = [:]
private func legacyRenderMath(_ expr: String, baseColor: Color, baseSize: CGFloat) -> AttributedString {
    let key = LegacyMathCacheKey(expr: expr, sizeKey: Int((baseSize * 10).rounded()), displayMode: false, color: baseColor)
    legacyMathLock.lock()
    if let hit = legacyMathCache[key] { legacyMathLock.unlock(); return hit }
    legacyMathLock.unlock()
    let val = MarkdownText.renderMathAttributedUncached(expr, baseColor: baseColor, baseSize: baseSize)
    legacyMathLock.lock()
    if legacyMathCache.count >= 1024 { legacyMathCache.removeAll(keepingCapacity: true) }
    legacyMathCache[key] = val
    legacyMathLock.unlock()
    return val
}

@main
struct MarkdownMathStreamingPerfTests {
    private static var passed = 0
    private static var failed = 0
    private static func expect(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if cond { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n", stderr) }
    }

    static func main() {
        let pal = Palette.dark
        let formulas = [
            #"\frac{-b \pm \sqrt{b^2 - 4ac}}{2a}"#,
            #"\sum_{i=1}^{n} x_i^2 = \mathbf{A}\cdot\vec{v}"#,
            #"\sqrt[3]{x^2 + y^2} \leq \frac{\alpha + \beta}{\gamma}"#,
            #"E = mc^2 + \hbar \omega"#,
        ]

        // 1. Math LRU cache correctness + no wipe-all thrashing beyond 1024 entries
        MarkdownText.clearCaches()
        let hotMath = #"\frac{\partial \mathcal{L}}{\partial \theta} = \nabla_\theta J(\theta)"#
        for i in 0..<1100 {
            _ = MarkdownText.renderMathAttributed("x_{\(i)} + y_{\(i)} = \\frac{\(i)}{2}", baseColor: pal.text, baseSize: 14, colorTag: 1)
            if i % 10 == 0 {
                _ = MarkdownText.renderMathAttributed(hotMath, baseColor: pal.text, baseSize: 14, colorTag: 1)
            }
        }
        expect(hasCachedMathRender(hotMath, baseColor: pal.text, baseSize: 14, colorTag: 1), "LRU math cache retains hot formula after 1100 inserts")
        expect(!hasCachedMathRender("x_{0} + y_{0} = \\frac{0}{2}", baseColor: pal.text, baseSize: 14, colorTag: 1), "LRU math cache evicts oldest cold formula")

        // 2. MathBlockView Equatable check
        let mb1 = MathBlockView(expr: "E = mc^2", color: pal.text, colorTag: 1)
        let mb2 = MathBlockView(expr: "E = mc^2", color: pal.text, colorTag: 1)
        let mb3 = MathBlockView(expr: "E = mc^2", color: pal.text2, colorTag: 2)
        expect(mb1 == mb2, "MathBlockView equal for matching expr and colorTag")
        expect(mb1 != mb3, "MathBlockView unequal for different colorTag")

        // 3. Inline LRU cache retains hot entry past 4096 inserts
        MarkdownText.clearCaches()
        let hotInline = "Hot inline message with **bold** and $x^2 + y^2$"
        for i in 0..<4200 {
            _ = MarkdownText.buildInlineAttributed("Cold inline entry number \(i) with `code`", palette: pal, baseColor: pal.text, colorTag: 1, useCache: true)
            if i % 20 == 0 {
                _ = MarkdownText.buildInlineAttributed(hotInline, palette: pal, baseColor: pal.text, colorTag: 1, useCache: true)
            }
        }
        expect(MarkdownText.hasCachedInline(hotInline, palette: pal, colorTag: 1), "LRU inline cache retains hot entry after 4200 inserts")
        expect(hasCachedMathRender("x^2 + y^2", baseColor: pal.text, baseSize: AppFont.body, colorTag: 1), "inline math populated colorTag=1 cache entry")

        // 4. Streaming parseSegments correctness & incremental reuse
        MarkdownText.clearCaches()
        var sections: [String] = []
        for s in 0..<20 {
            sections.append("### Section \(s)\n\nParagraph \(s) with **bold**, `code_\(s)`, and $x_\(s)^2 + \\alpha$.\n\n- item A \(s)\n- item B \(s)\n")
        }
        sections.append("```swift\nfunc solve(_ n: Int) -> Int {\n    return n * (n + 1) / 2\n}\n```\n")
        let baseDoc = sections.joined(separator: "\n")
        let tokens = (0..<120).map { "word\($0) " }
        var stream = baseDoc
        var sink = 0
        let tStreamNew0 = CFAbsoluteTimeGetCurrent()
        for tok in tokens {
            stream.append(tok)
            let res = MarkdownText.parseSegments(stream, useCache: false)
            sink &+= res.segments.count
        }
        let streamNewMs = (CFAbsoluteTimeGetCurrent() - tStreamNew0) * 1000.0
        let fullBlocks = MarkdownText.parse(stream, useCache: true)
        let fullSegs = MarkdownText.groupRenderSegments(fullBlocks)
        let incRes = MarkdownText.parseSegments(stream, useCache: false)
        expect(incRes.blocks == fullBlocks, "incremental parseSegments blocks match full parse")
        expect(incRes.segments == fullSegs, "incremental parseSegments segments match full groupRenderSegments")

        // 5. Math 12,000 hits benchmark: legacy vs new
        MarkdownText.clearCaches()
        for f in formulas {
            _ = legacyRenderMath(f, baseColor: pal.text, baseSize: 15)
            _ = MarkdownText.renderMathAttributed(f, baseColor: pal.text, baseSize: 15, colorTag: 1)
        }
        let tLegacy0 = CFAbsoluteTimeGetCurrent()
        for _ in 0..<3000 {
            for f in formulas {
                sink &+= legacyRenderMath(f, baseColor: pal.text, baseSize: 15).characters.count
            }
        }
        let legacyMathMs = (CFAbsoluteTimeGetCurrent() - tLegacy0) * 1000.0

        let tNew0 = CFAbsoluteTimeGetCurrent()
        for _ in 0..<3000 {
            for f in formulas {
                sink &+= MarkdownText.renderMathAttributed(f, baseColor: pal.text, baseSize: 15, colorTag: 1).characters.count
            }
        }
        let newMathMs = (CFAbsoluteTimeGetCurrent() - tNew0) * 1000.0

        // 6. Full ungrouped parse+groupRenderSegments vs cached parseSegments (100 repeat reads on completed doc)
        let tFullRepeat0 = CFAbsoluteTimeGetCurrent()
        for _ in 0..<100 {
            let b = MarkdownText.parse(stream, useCache: true)
            sink &+= MarkdownText.groupRenderSegments(b).count
        }
        let fullRepeatMs = (CFAbsoluteTimeGetCurrent() - tFullRepeat0) * 1000.0

        let tCachedSeg0 = CFAbsoluteTimeGetCurrent()
        for _ in 0..<100 {
            sink &+= MarkdownText.parseSegments(stream, useCache: true).segments.count
        }
        let cachedSegMs = (CFAbsoluteTimeGetCurrent() - tCachedSeg0) * 1000.0

        expect(sink > 0, "benchmark sink non-zero")
        if failed > 0 {
            fputs("MarkdownMathStreamingPerfTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print(String(format: "PASS: %d passed, 0 failed | math_12k_hits: legacy=%.2fms new=%.2fms (%.2fx) | stream_120_tokens=%.2fms | doc_100x_segments: ungrouped=%.2fms cached=%.2fms (%.2fx)",
                     passed, legacyMathMs, newMathMs, legacyMathMs / max(newMathMs, 0.001),
                     streamNewMs, fullRepeatMs, cachedSegMs, fullRepeatMs / max(cachedSegMs, 0.001)))
    }
}
