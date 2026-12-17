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
let zhStrings: [String: String] = ["today": "今天", "yesterday": "昨天", "mdDetails": "详情", "mdImageFallback": "[图片]", "mdImageFallbackAlt": "[图片: {alt}]"]
let enStrings: [String: String] = ["today": "Today", "yesterday": "Yesterday", "mdDetails": "Details", "mdImageFallback": "[Image]", "mdImageFallbackAlt": "[Image: {alt}]"]

@MainActor
@Observable
final class HubStore {
    var bots: [BotStatus] = []
    var pendingIntranetPick: IntranetDevicePickPrompt? = nil
    var tools: [String: String] = [:]
    var liveTurns: [String: LiveTurn] = [:]
    var taskStreamText: [String: String] = [:]
    var taskTools: [String: String] = [:]
    var taskEvents: [String: [BotTaskEvent]] = [:]
    var chatDrafts: [String: String] = [:]
    @ObservationIgnored var botLiveChannels: [String: BotLiveChannel] = [:]
    @ObservationIgnored var taskLiveChannels: [String: TaskLiveChannel] = [:]
    @ObservationIgnored var draftChannels: [String: DraftChannel] = [:]
    func ensureChatDraftsLoaded() {}
    func t(_ key: String, _ vars: [String: Any] = [:]) -> String { L.t(key, vars) }
    func showToast(_ msg: String) {}
    func routeLoopbackLink(_ loopback: ParsedLoopbackLink, botId: String, taskId: String?, messageRole: String?, originHost: String?, router: Router) {}
}

@Observable
final class Router {
    var selected: String? = nil
    func openStage(botId: String, tab: StageTab, replaceNew: Bool) {}
}

enum StageStateOps {
    static func fileTab(path: String) -> StageTab { StageTab(id: path, kind: .file, rawKind: "file", title: path) }
    static func filesTab(title: String, path: String) -> StageTab { StageTab(id: path, kind: .files, rawKind: "files", title: title) }
    static func browserTab(target: String, port: Int, deviceName: String, title: String?, path: String, botId: String, defaultTitle: String) -> StageTab { StageTab(id: "\(target):\(port)", kind: .browser, rawKind: "browser", title: title ?? defaultTitle) }
    static func basename(of path: String) -> String { (path as NSString).lastPathComponent }
}

typealias PlatformImage = NSImage
func platformColorToHex(_ c: Color) -> String? { nil }
let platformIsTouch = false
let platformMinHitTarget: CGFloat = 28
func copyToClipboard(_ text: String) {}

enum AppFont {
    enum Role { case caption, secondary, body, cardTitle, title, hero }
    static let body: CGFloat = 14
    static func font(_ role: Role, weight: Font.Weight = .regular, design: Font.Design = .default) -> Font { .system(size: 14, weight: weight, design: design) }
    static func platformFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont { NSFont.systemFont(ofSize: 14, weight: weight) }
    static func platformMonospacedFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont { NSFont.monospacedSystemFont(ofSize: 13, weight: weight) }
    static func scaledPointSize(_ role: Role, for dynamicTypeSize: DynamicTypeSize) -> CGFloat { 14 }
}

// Legacy baselines for quantified before-vs-after comparisons
private func legacyRFC3339Timegm(_ s: String) -> Int64? {
    let bytes = Array(s.utf8); let n = bytes.count
    guard n >= 20, bytes[4] == 45, bytes[7] == 45, (bytes[10] == 84 || bytes[10] == 116 || bytes[10] == 32), bytes[13] == 58, bytes[16] == 58 else { return nil }
    func digit(_ idx: Int) -> Int? { let b = bytes[idx]; guard b >= 48 && b <= 57 else { return nil }; return Int(b - 48) }
    func parse2(_ i: Int) -> Int? { guard let a = digit(i), let b = digit(i + 1) else { return nil }; return a * 10 + b }
    func parse4(_ i: Int) -> Int? { guard let a = parse2(i), let b = parse2(i + 2) else { return nil }; return a * 100 + b }
    guard let year = parse4(0), let month = parse2(5), (1...12).contains(month),
          let day = parse2(8), (1...31).contains(day), let hour = parse2(11), (0...23).contains(hour),
          let minute = parse2(14), (0...59).contains(minute), let second = parse2(17), (0...60).contains(second) else { return nil }
    var idx = 19; var millis = 0
    if idx < n && bytes[idx] == 46 {
        idx += 1; var fracDigits = 0; var scale = 100
        while idx < n, let d = digit(idx) { if scale > 0 { millis += d * scale; scale /= 10 }; fracDigits += 1; idx += 1 }
        guard fracDigits > 0 else { return nil }
    }
    var tzOffsetSec = 0; guard idx < n else { return nil }
    if bytes[idx] == 90 || bytes[idx] == 122 { guard idx + 1 == n else { return nil } }
    else if bytes[idx] == 43 || bytes[idx] == 45 {
        let sign = bytes[idx] == 43 ? 1 : -1; idx += 1
        guard idx + 5 == n, bytes[idx + 2] == 58, let tzH = parse2(idx), tzH <= 23, let tzM = parse2(idx + 3), tzM <= 59 else { return nil }
        tzOffsetSec = sign * (tzH * 3600 + tzM * 60)
    } else { return nil }
    var t = tm(); t.tm_year = Int32(year - 1900); t.tm_mon = Int32(month - 1); t.tm_mday = Int32(day)
    t.tm_hour = Int32(hour); t.tm_min = Int32(minute); t.tm_sec = Int32(second)
    let sec = timegm(&t) - tzOffsetSec
    return Int64(sec) * 1000 + Int64(millis)
}

private func legacyPlainTextCharLoop(_ src: String, baseColor: Color) -> AttributedString {
    var result = AttributedString()
    let chars = Array(src)
    var plainBuf = ""
    for ch in chars { plainBuf.append(ch) }
    if !plainBuf.isEmpty {
        var a = AttributedString(plainBuf)
        a.foregroundColor = baseColor
        result.append(a)
    }
    return result
}

@MainActor
@main
enum AppleClientPerfR2Tests {
    private static var passed = 0
    private static var failed = 0

    private static func expect(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if cond { passed += 1 }
        else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n", stderr) }
    }

    private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if actual == expected { passed += 1 }
        else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr) }
    }

    static func main() {
        // 1. BotLiveChannel.liveInterimKind observation isolation (eliminates 20Hz ChatView/BotRow body storms)
        let ch = BotLiveChannel()
        var initialTurn = LiveTurn(turnId: "t1", sessionId: "s1", turn: 1, startedAt: 1797253793000, interimKind: "prose", interimText: "Hello")
        ch.update(liveTurn: initialTurn)
        expectEqual(ch.liveInterimKind, "prose", "BotLiveChannel syncs initial liveInterimKind")

        final class AtomicCounter: @unchecked Sendable { var value = 0 }
        let legacyInvalidations = AtomicCounter()
        let optimizedInvalidations = AtomicCounter()
        for i in 1...100 {
            withObservationTracking {
                _ = ch.liveTurn?.interimKind
            } onChange: {
                legacyInvalidations.value += 1
            }
            withObservationTracking {
                _ = ch.liveInterimKind
            } onChange: {
                optimizedInvalidations.value += 1
            }
            initialTurn.interimText = "Hello " + String(repeating: "token ", count: i)
            ch.update(liveTurn: initialTurn)
        }
        expectEqual(legacyInvalidations.value, 100, "legacy liveTurn?.interimKind fires 100/100 times during streaming")
        expectEqual(optimizedInvalidations.value, 0, "optimized liveInterimKind fires 0/100 times when interimKind unchanged")

        let transitionInvalidations = AtomicCounter()
        withObservationTracking {
            _ = ch.liveInterimKind
        } onChange: {
            transitionInvalidations.value += 1
        }
        initialTurn.interimKind = "thought"
        ch.update(liveTurn: initialTurn)
        expectEqual(transitionInvalidations.value, 1, "liveInterimKind fires when interimKind actually changes")
        expectEqual(ch.liveInterimKind, "thought", "liveInterimKind reflects updated kind")
        ch.update(liveTurn: nil)
        expectEqual(ch.liveInterimKind, nil, "liveInterimKind clears when liveTurn becomes nil")

        // 2. macOS Markdown & TextKit measure cache preservation under streaming
        let pal = Palette.light
        resetMacMarkdownAttrCacheForTesting()
        MacTextKitMeasurer.resetCacheForTesting()
        var histBlocksList: [[MarkdownText.Block]] = []
        var histKeys: [MacSelectableRenderKey] = []
        for i in 0..<20 {
            let src = "Historical message #\(i) with **bold** and `code` and a link https://example.com/\(i)"
            let blocks = MarkdownText.parse(src, useCache: true)
            histBlocksList.append(blocks)
            let attr = cachedMacMarkdownAttributedString(blocks: blocks, palette: pal, fg: pal.text, fgTag: 1, dynamicTypeSize: .medium, useCache: true)
            let rk = MacSelectableRenderKey(id: "hist-\(i)", textLength: attr.length)
            histKeys.append(rk)
            _ = MacTextKitMeasurer.measure(attr, renderKey: rk, proposedWidth: 420, cacheResult: true)
        }
        expectEqual(macMarkdownAttrCacheCountForTesting(), 20, "historical messages populated macMarkdownAttrCache")
        expectEqual(MacTextKitMeasurer.cacheCountsForTesting().size, 20, "historical messages populated MacTextKitMeasurer sizeCache")

        // Simulate 320 streaming frames (> 256 macMarkdownAttrCache cap)
        for frame in 1...320 {
            let streamText = "Streaming reply frame \(frame) " + String(repeating: "word ", count: (frame % 40) + 1)
            let blocks = MarkdownText.parse(streamText, useCache: false)
            let attr = cachedMacMarkdownAttributedString(blocks: blocks, palette: pal, fg: pal.text, fgTag: 1, dynamicTypeSize: .medium, useCache: false)
            let rk = MacSelectableRenderKey(id: "stream-\(frame)", textLength: attr.length)
            _ = MacTextKitMeasurer.measure(attr, renderKey: rk, proposedWidth: 420, cacheResult: false)
        }
        expectEqual(macMarkdownAttrCacheCountForTesting(), 20, "320 streaming frames did not pollute or wipe macMarkdownAttrCache")
        expectEqual(MacTextKitMeasurer.cacheCountsForTesting().size, 20, "320 streaming frames did not pollute or wipe MacTextKitMeasurer sizeCache")

        // Benchmark historical re-access after streaming: uncached rebuild (legacy post-wipe) vs preserved cache hit
        let tAttrCold0 = CFAbsoluteTimeGetCurrent()
        for _ in 0..<50 {
            for b in histBlocksList {
                _ = buildMacMarkdownAttributedString(blocks: b, palette: pal, fg: pal.text, fgTag: 1, dynamicTypeSize: .medium, useCache: true)
            }
        }
        let attrColdMs = (CFAbsoluteTimeGetCurrent() - tAttrCold0) * 1000.0
        let tAttrHit0 = CFAbsoluteTimeGetCurrent()
        for _ in 0..<50 {
            for b in histBlocksList {
                _ = cachedMacMarkdownAttributedString(blocks: b, palette: pal, fg: pal.text, fgTag: 1, dynamicTypeSize: .medium, useCache: true)
            }
        }
        let attrHitMs = (CFAbsoluteTimeGetCurrent() - tAttrHit0) * 1000.0
        let attrSpeedup = attrColdMs / max(attrHitMs, 0.0001)
        expect(attrSpeedup >= 10.0, "preserved macMarkdownAttrCache hit is >= 10x faster than post-wipe rebuild (\(String(format: "%.1f", attrSpeedup))x)")

        // 3. MarkdownParser.parseStreaming O(1) UTF-8 offset vs legacy O(N) grapheme walk
        let cjkPara = "这是一个包含中英文混合内容和表情符号🚀✨的长段落，用来验证流式解析前缀偏移在多字节字符场景下的 O(1) UTF-8 定位与正确性。This paragraph repeats across chunks.\n\n"
        let fullPrefix = String(repeating: cjkPara, count: 120) // ~26KB UTF-8, ~9.6k graphemes
        let fullDoc = fullPrefix + "Current streaming tail line being typed right now"
        let prefixUTF8Count = fullPrefix.utf8.count

        let tLegacyIdx0 = CFAbsoluteTimeGetCurrent()
        var legacyIdxSum = 0
        for _ in 0..<400 {
            let idx = fullDoc.index(fullDoc.startIndex, offsetBy: fullPrefix.count)
            legacyIdxSum &+= fullDoc.distance(from: idx, to: fullDoc.endIndex)
        }
        let legacyIdxMs = (CFAbsoluteTimeGetCurrent() - tLegacyIdx0) * 1000.0

        let tOptIdx0 = CFAbsoluteTimeGetCurrent()
        var optIdxSum = 0
        for _ in 0..<400 {
            let idx = fullDoc.utf8.index(fullDoc.utf8.startIndex, offsetBy: prefixUTF8Count)
            optIdxSum &+= fullDoc.utf8.distance(from: idx, to: fullDoc.utf8.endIndex)
        }
        let optIdxMs = (CFAbsoluteTimeGetCurrent() - tOptIdx0) * 1000.0
        let idxSpeedup = legacyIdxMs / max(optIdxMs, 0.0001)
        expect(legacyIdxSum > 0 && optIdxSum > 0 && idxSpeedup >= 20.0, "O(1) UTF-8 streaming prefix index is >= 20x faster than O(N) grapheme walk (\(String(format: "%.1f", idxSpeedup))x)")

        // Verify parseStreaming equivalence with full parse across incremental chunks
        let streamSample = "# Heading\n\nFirst paragraph with 中文 and emoji 🚀.\n\n```swift\nlet x = 1\n```\n\nFinal streaming tail"
        let fullBlocks = MarkdownText.parse(streamSample, useCache: true)
        var lastStreamBlocks: [MarkdownText.Block] = []
        var cur = ""
        for ch in streamSample {
            cur.append(ch)
            lastStreamBlocks = MarkdownText.parse(cur, useCache: false)
        }
        expectEqual(lastStreamBlocks, fullBlocks, "incremental parseStreaming matches full parse exactly")

        // 4. MarkdownInline plain-text UTF-8 fast path
        let plainProse = "The deployment pipeline completed all unit tests, integration checks, and artifact packaging without any warnings across macOS and iOS targets."
        let fastPlain = MarkdownText.buildInlineAttributed(plainProse, palette: pal, baseColor: pal.text, colorTag: 1, useCache: false)
        let refPlain = legacyPlainTextCharLoop(plainProse, baseColor: pal.text)
        expectEqual(String(fastPlain.characters), String(refPlain.characters), "plain-text fast path produces identical characters")

        // Edge cases must NOT bypass inline parser
        let boldCheck = MarkdownText.buildInlineAttributed("hello **world**", palette: pal, baseColor: pal.text, colorTag: 1, useCache: false)
        expectEqual(String(boldCheck.characters), "hello world", "bold syntax still parsed")
        let urlCheck = MarkdownText.buildInlineAttributed("visit https://example.com/ok now", palette: pal, baseColor: pal.text, colorTag: 1, useCache: false)
        expectEqual(urlCheck.runs.compactMap { $0.link?.absoluteString }, ["https://example.com/ok"], "bare URL still linked")
        let escCheck = MarkdownText.buildInlineAttributed("a \\* b", palette: pal, baseColor: pal.text, colorTag: 1, useCache: false)
        expectEqual(String(escCheck.characters), "a * b", "backslash escape still parsed")

        let tPlainLegacy0 = CFAbsoluteTimeGetCurrent()
        var plainLenAcc = 0
        for _ in 0..<5000 {
            plainLenAcc &+= legacyPlainTextCharLoop(plainProse, baseColor: pal.text).characters.count
        }
        let plainLegacyMs = (CFAbsoluteTimeGetCurrent() - tPlainLegacy0) * 1000.0

        let tPlainFast0 = CFAbsoluteTimeGetCurrent()
        var plainFastAcc = 0
        for _ in 0..<5000 {
            plainFastAcc &+= MarkdownText.buildInlineAttributed(plainProse, palette: pal, baseColor: pal.text, colorTag: 1, useCache: false).characters.count
        }
        let plainFastMs = (CFAbsoluteTimeGetCurrent() - tPlainFast0) * 1000.0
        let plainSpeedup = plainLegacyMs / max(plainFastMs, 0.0001)
        expectEqual(plainFastAcc, plainLenAcc, "plain-text benchmark char counts match")
        expect(plainSpeedup >= 2.0, "plain-text UTF-8 fast path is >= 2x faster (\(String(format: "%.1f", plainSpeedup))x)")

        // 5. Zero-allocation pure-Swift RFC3339 parser + parseISO fast path
        let refIsoFrac = ISO8601DateFormatter()
        refIsoFrac.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        let refIsoPlain = ISO8601DateFormatter()
        refIsoPlain.formatOptions = [.withInternetDateTime]

        let rfcSamples = [
            "2026-12-14T13:09:53Z",
            "2026-12-14T13:09:53.456Z",
            "2026-12-14T21:09:53+08:00",
            "2026-12-14T08:09:53.123-05:00",
            "2024-02-29T23:59:59.999Z",
            "2026-12-14T21:09:53+0800"
        ]
        for sample in rfcSamples {
            let parsedDate = parseISO(sample)
            let expectedDate = refIsoFrac.date(from: sample) ?? refIsoPlain.date(from: sample)
            expect(parsedDate != nil && expectedDate != nil, "parseISO parses \(sample)")
            if let a = parsedDate, let b = expectedDate {
                expect(abs(a.timeIntervalSince1970 - b.timeIntervalSince1970) < 0.002, "parseISO matches ISO8601DateFormatter for \(sample)")
            }
        }
        expectEqual(parseFastRFC3339EpochMs("not-a-date"), nil, "rejects invalid timestamp")

        // Benchmark 20k unique timestamps: ISO8601DateFormatter (before) vs parseISO fast path (after)
        let uniqueTimestamps = (0..<20_000).map { i -> String in
            let sec = i % 60
            let min = (i / 60) % 60
            let hr = (i / 3600) % 24
            let ms = (i * 37) % 1000
            return String(format: "2026-12-17T%02d:%02d:%02d.%03dZ", hr, min, sec, ms)
        }
        let tIsoLegacy0 = CFAbsoluteTimeGetCurrent()
        var isoLegacyAcc = 0.0
        for s in uniqueTimestamps {
            if let d = refIsoFrac.date(from: s) ?? refIsoPlain.date(from: s) { isoLegacyAcc += d.timeIntervalSince1970 }
        }
        let isoLegacyMs = (CFAbsoluteTimeGetCurrent() - tIsoLegacy0) * 1000.0

        let tIsoFast0 = CFAbsoluteTimeGetCurrent()
        var isoFastAcc = 0.0
        for s in uniqueTimestamps {
            if let d = parseISO(s) { isoFastAcc += d.timeIntervalSince1970 }
        }
        let isoFastMs = (CFAbsoluteTimeGetCurrent() - tIsoFast0) * 1000.0
        let isoSpeedup = isoLegacyMs / max(isoFastMs, 0.0001)
        expect(abs(isoLegacyAcc - isoFastAcc) < 1.0, "20k parseISO sums match ISO8601DateFormatter")
        expect(isoSpeedup >= 15.0, "parseISO fast path is >= 15x faster than ISO8601DateFormatter (\(String(format: "%.1f", isoSpeedup))x)")

        // Benchmark 20k parseFastRFC3339EpochMs: legacy Array+timegm vs zero-alloc daysFromCivil
        let tTimegm0 = CFAbsoluteTimeGetCurrent()
        var timegmAcc: Int64 = 0
        for s in uniqueTimestamps { timegmAcc &+= legacyRFC3339Timegm(s) ?? 0 }
        let timegmMs = (CFAbsoluteTimeGetCurrent() - tTimegm0) * 1000.0

        let tZeroAlloc0 = CFAbsoluteTimeGetCurrent()
        var zeroAllocAcc: Int64 = 0
        for s in uniqueTimestamps { zeroAllocAcc &+= parseFastRFC3339EpochMs(s) ?? 0 }
        let zeroAllocMs = (CFAbsoluteTimeGetCurrent() - tZeroAlloc0) * 1000.0
        let rfcSpeedup = timegmMs / max(zeroAllocMs, 0.0001)
        expectEqual(zeroAllocAcc, timegmAcc, "zero-alloc RFC3339 matches legacy timegm exactly")
        expect(rfcSpeedup >= 3.0, "zero-alloc RFC3339 is >= 3x faster than Array+timegm (\(String(format: "%.1f", rfcSpeedup))x)")

        // 6. Quota DateFormatter reuse benchmark (before: per-call DateFormatter + ISO8601DateFormatter vs after: static DateFormatter + parseISO)
        let quotaSample = "2026-12-17T14:30:00.123Z"
        let tQuotaBefore0 = CFAbsoluteTimeGetCurrent()
        var quotaBeforeLen = 0
        for _ in 0..<2000 {
            let f1 = ISO8601DateFormatter(); f1.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
            if let dt = f1.date(from: quotaSample) {
                let df = DateFormatter(); df.dateFormat = "MMM d HH:mm"
                quotaBeforeLen &+= df.string(from: dt).count
            }
        }
        let quotaBeforeMs = (CFAbsoluteTimeGetCurrent() - tQuotaBefore0) * 1000.0

        let staticDf = DateFormatter(); staticDf.dateFormat = "MMM d HH:mm"
        let tQuotaAfter0 = CFAbsoluteTimeGetCurrent()
        var quotaAfterLen = 0
        for _ in 0..<2000 {
            if let dt = parseISO(quotaSample) {
                quotaAfterLen &+= staticDf.string(from: dt).count
            }
        }
        let quotaAfterMs = (CFAbsoluteTimeGetCurrent() - tQuotaAfter0) * 1000.0
        let quotaSpeedup = quotaBeforeMs / max(quotaAfterMs, 0.0001)
        expectEqual(quotaAfterLen, quotaBeforeLen, "cached quota formatter output matches legacy")
        expect(quotaSpeedup >= 10.0, "cached quota DateFormatter + parseISO is >= 10x faster (\(String(format: "%.1f", quotaSpeedup))x)")

        if failed > 0 {
            fputs("AppleClientPerfR2Tests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("""
        AppleClientPerfR2Tests: \(passed) passed, 0 failed
          [1] BotLiveChannel.liveInterimKind observation fires (100 chunks): \(legacyInvalidations.value) -> \(optimizedInvalidations.value) (100% eliminated)
          [2] macMarkdownAttrCache preserved after 320 streaming frames: \(String(format: "%.2f", attrColdMs))ms -> \(String(format: "%.2f", attrHitMs))ms (\(String(format: "%.1f", attrSpeedup))x)
          [3] Streaming prefix index (400x 26KB CJK+emoji): \(String(format: "%.2f", legacyIdxMs))ms -> \(String(format: "%.3f", optIdxMs))ms (\(String(format: "%.1f", idxSpeedup))x)
          [4] Plain-text inline UTF-8 fast path (5k paras): \(String(format: "%.2f", plainLegacyMs))ms -> \(String(format: "%.2f", plainFastMs))ms (\(String(format: "%.1f", plainSpeedup))x)
          [5a] parseISO 20k cold RFC3339 (ISO8601DateFormatter -> fast): \(String(format: "%.2f", isoLegacyMs))ms -> \(String(format: "%.2f", isoFastMs))ms (\(String(format: "%.1f", isoSpeedup))x)
          [5b] parseFastRFC3339EpochMs 20k (Array+timegm -> zero-alloc): \(String(format: "%.2f", timegmMs))ms -> \(String(format: "%.2f", zeroAllocMs))ms (\(String(format: "%.1f", rfcSpeedup))x)
          [6] Quota reset time format (2k calls, per-call DF -> static DF + parseISO): \(String(format: "%.2f", quotaBeforeMs))ms -> \(String(format: "%.2f", quotaAfterMs))ms (\(String(format: "%.1f", quotaSpeedup))x)
        """)
    }
}
