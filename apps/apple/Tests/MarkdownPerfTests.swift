import AppKit; import Foundation; import Observation; import SwiftUI
struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String }
struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }
struct IntranetDevicePickPrompt {
    struct Candidate: Identifiable { var id: String; var target: String; var port: Int; var deviceName: String; var title: String? }
    var botId: String; var port: Int; var path: String; var candidates: [Candidate]
}
@Observable
final class HubStore {
    var bots: [BotStatus] = []; var pendingIntranetPick: IntranetDevicePickPrompt? = nil; func bot(for id: String) -> BotStatus? { bots.first { $0.id == id } }; func t(_ key: String, _ vars: [String: Any] = [:]) -> String { L.t(key, vars) }; func showToast(_ msg: String) {}; func routeLoopbackLink(_ loopback: ParsedLoopbackLink, botId: String, taskId: String?, messageRole: String?, originHost: String?, router: Router) {}
}
@Observable
final class Router {
    var selected: String? = nil; func openStage(botId: String, tab: StageTab, replaceNew: Bool) {}
}
enum StageStateOps {
    static func fileTab(path: String) -> StageTab { StageTab(id: path, kind: .file, rawKind: "file", title: path) }; static func filesTab(title: String, path: String) -> StageTab { StageTab(id: path, kind: .files, rawKind: "files", title: title) }; static func browserTab(target: String, port: Int, deviceName: String, title: String?, path: String, botId: String, defaultTitle: String) -> StageTab { StageTab(id: "\(target):\(port)", kind: .browser, rawKind: "browser", title: title ?? defaultTitle) }; static func basename(of path: String) -> String { (path as NSString).lastPathComponent }
}
typealias PlatformImage = NSImage; func platformColorToHex(_ c: Color) -> String? { nil }; let platformIsTouch = false; let platformMinHitTarget: CGFloat = 28; func copyToClipboard(_ text: String) {}
enum AppFont {
    enum Role { case caption, secondary, body, cardTitle, title, hero }
    static let body: CGFloat = 14; static func font(_ role: Role, weight: Font.Weight = .regular, design: Font.Design = .default) -> Font { .system(size: 14, weight: weight, design: design) }; static func platformFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont { NSFont.systemFont(ofSize: 14, weight: weight) }; static func platformMonospacedFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont { NSFont.monospacedSystemFont(ofSize: 13, weight: weight) }; static func scaledPointSize(_ role: Role, for dynamicTypeSize: DynamicTypeSize) -> CGFloat { 14 }
}
@main
enum MarkdownPerfTests {
    private static var passed = 0; private static var failed = 0
    private static func expect(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) { if cond { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n", stderr) } }
    private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) { if actual == expected { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr) } }
    private static func links(in attr: AttributedString) -> [String] { attr.runs.compactMap { $0.link?.absoluteString } }
    static func main() {
        let pal = Palette.light; let hWords = "hello here have how help http https: http:/ https://example.com/docs?q=1."; let hAttr = MarkdownText.buildInlineAttributed(hWords, palette: pal, baseColor: pal.text, colorTag: 1, useCache: false)
        expectEqual(String(hAttr.characters), hWords, "bare URL preserves trailing period and non-URL h-words")
        expectEqual(links(in: hAttr), ["https://example.com/docs?q=1"], "extracts single bare URL cleanly")
        let htmlSrc = "a < b and <b>bold</b> <a href=\"https://example.org/p\">click</a> <br/> <https://pebble.local/x> <i>open"; let htmlAttr = MarkdownText.buildInlineAttributed(htmlSrc, palette: pal, baseColor: pal.text, colorTag: 1, useCache: false)
        expectEqual(links(in: htmlAttr), ["https://example.org/p", "https://pebble.local/x"], "handles anchor and autolink")
        expect(String(htmlAttr.characters).contains("\n"), "converts <br/> to newline")
        expect(String(htmlAttr.characters).contains("a < b"), "preserves plain < comparison")
        expect(String(htmlAttr.characters).contains("<i>open"), "preserves unclosed tag")
        let fnSrc = "claim[^1] and def[^2]: not ref"; let fnAttr = MarkdownText.buildInlineAttributed(fnSrc, palette: pal, baseColor: pal.text, colorTag: 1, useCache: false)
        expectEqual(String(fnAttr.characters), "claim[1] and def[^2]: not ref", "parses footnote ref without matching def")
        let crlfBlocks = MarkdownText.parse("# Title\r\n\r\n- [x] done\r\n1. item\r\n---\r\n[^1]: note", useCache: false)
        expectEqual(crlfBlocks.count, 4, "parses CRLF markdown blocks")
        if case let .list(items) = crlfBlocks[1] { expectEqual(items.count, 2, "parses task and ordered list items") } else { expect(false, "expected list block") }
        let histMsg = "Historical cached message with **bold** and https://example.com/hist"; _ = MarkdownText.parse(histMsg, useCache: true); _ = MarkdownText.buildInlineAttributed(histMsg, palette: pal, baseColor: pal.text, colorTag: 1, useCache: true)
        let histMath = "\\frac{a+b}{c+d} + \\alpha^2"
        _ = MarkdownText.renderMathAttributed(histMath, baseColor: pal.text, baseSize: AppFont.body)
        expect(MarkdownText.hasCachedBlocks(histMsg), "historical blocks entered parser cache")
        expect(MarkdownText.hasCachedInline(histMsg, palette: pal, colorTag: 1), "historical inline entered inline cache")
        expect(hasCachedMathRender(histMath, baseColor: pal.text, baseSize: AppFont.body), "historical math entered math render cache")
        for k in 0..<600 { let streamPrefix = "Streaming token burst \(k) hello here have how help https://example.com/s/\(k)"; _ = MarkdownText.parse(streamPrefix, useCache: false); _ = MarkdownText.buildInlineAttributed(streamPrefix, palette: pal, baseColor: pal.text, colorTag: 1, useCache: false) }
        expect(MarkdownText.hasCachedBlocks(histMsg), "streaming parse with useCache=false did not evict parser cache")
        expect(MarkdownText.hasCachedInline(histMsg, palette: pal, colorTag: 1), "streaming inline with useCache=false did not evict inline cache")
        MarkdownText.clearCaches()
        expect(!MarkdownText.hasCachedBlocks(histMsg), "clearCaches evicts parser cache")
        expect(!MarkdownText.hasCachedInline(histMsg, palette: pal, colorTag: 1), "clearCaches evicts inline cache")
        expect(!hasCachedMathRender(histMath, baseColor: pal.text, baseSize: AppFont.body), "clearCaches evicts math render cache")
        let sentence = "Here we have high-frequency hardware helpers handling huge histories where x < y and z < w, check https://example.com/a and `code` and **bold** text. "; let longPara = String(repeating: sentence, count: 140); let t0 = CFAbsoluteTimeGetCurrent()
        for _ in 0..<10 { _ = MarkdownText.buildInlineAttributed(longPara, palette: pal, baseColor: pal.text, colorTag: 1, useCache: false) }
        let inlineElapsedMs = (CFAbsoluteTimeGetCurrent() - t0) * 1000.0
        expect(inlineElapsedMs < 1000.0, "10x 21KB h-word paragraph inline parse completed in \(String(format: "%.1f", inlineElapsedMs))ms (< 1000ms)")
        let unclosedHtml = String(repeating: "<b>", count: 800) + " tail"
        let tHtml0 = CFAbsoluteTimeGetCurrent()
        let unclosedHtmlAttr = MarkdownText.buildInlineAttributed(unclosedHtml, palette: pal, baseColor: pal.text, colorTag: 1, useCache: false)
        let unclosedHtmlMs = (CFAbsoluteTimeGetCurrent() - tHtml0) * 1000.0
        expect(String(unclosedHtmlAttr.characters) == unclosedHtml, "unclosed HTML inline tags preserved verbatim")
        expect(unclosedHtmlMs < 200.0, "800x unclosed <b> inline parse completed in \(String(format: "%.1f", unclosedHtmlMs))ms (< 200ms)")
        let unclosedDetails = String(repeating: "<details><summary>s</summary>\nbody\n", count: 400)
        let tDet0 = CFAbsoluteTimeGetCurrent()
        let unclosedDetailsBlocks = MarkdownText.parse(unclosedDetails, useCache: false)
        let unclosedDetailsMs = (CFAbsoluteTimeGetCurrent() - tDet0) * 1000.0
        expect(!unclosedDetailsBlocks.isEmpty, "unclosed details parses without dropping content")
        expect(unclosedDetailsMs < 200.0, "400x unclosed <details> block parse completed in \(String(format: "%.1f", unclosedDetailsMs))ms (< 200ms)")
        let tsSamples = ["2026-12-14T13:09:53Z", "2026-12-14T13:09:53.456Z", "2026-12-14T21:09:53+08:00", "2026-12-14T08:09:53.123-05:00"]; let expectedBase: Int64 = 1797253793000
        expectEqual(parseFastRFC3339EpochMs(tsSamples[0]), expectedBase, "parses Z timestamp")
        expectEqual(parseFastRFC3339EpochMs(tsSamples[1]), expectedBase + 456, "parses fractional Z timestamp")
        expectEqual(parseFastRFC3339EpochMs(tsSamples[2]), expectedBase, "parses +08:00 offset")
        expectEqual(parseFastRFC3339EpochMs(tsSamples[3]), expectedBase + 123, "parses -05:00 offset")
        let t1 = CFAbsoluteTimeGetCurrent(); var acc: Int64 = 0
        for i in 0..<10_000 { acc &+= parseFastRFC3339EpochMs(tsSamples[i & 3]) ?? 0 }
        let isoElapsedMs = (CFAbsoluteTimeGetCurrent() - t1) * 1000.0
        expect(acc != 0 && isoElapsedMs < 200.0, "10k RFC3339 parses completed in \(String(format: "%.2f", isoElapsedMs))ms (< 200ms)")
        let sseDecoder = JSONDecoder(); let chunkJSON = Data(#"{"seq":42,"payload":{"botId":"b1","turnId":"t1","chunk":"hello ","segmentSeq":2,"interimKind":"prose","interimText":"hello world","startedAt":"2026-12-14T13:09:53.456Z","segments":[{"seq":1,"kind":"thought","text":"plan","createdAt":"2026-12-14T13:09:53Z"}]}}"#.utf8); let decodedChunk = SSEEventDecoder.decode(event: "turn_chunk", rawData: chunkJSON, decoder: sseDecoder)
        expectEqual(decodedChunk?.seq, 42, "SSE envelope seq decoded off MainActor")
        if case let .turnChunk(payload, rawSegs) = decodedChunk?.event { expectEqual(payload.botId, "b1", "turn_chunk botId decoded"); expectEqual(payload.chunk, "hello ", "turn_chunk text decoded"); expectEqual(payload.startedAt, expectedBase + 456, "turn_chunk flexible RFC3339 startedAt decoded"); expect(rawSegs != nil, "turn_chunk preserves rawSegmentsData for deferred decode"); let segs = rawSegs.flatMap { SSEEventDecoder.decodeTurnChunkSegments(from: $0) }; expectEqual(segs?.count, 1, "deferred segment decode extracts segments"); expectEqual(segs?.first?.text, "plan", "deferred segment text matches") } else { expect(false, "expected turnChunk event") }
        let noSegJSON = Data(#"{"seq":43,"payload":{"botId":"b1","turnId":"t1","chunk":"world"}}"#.utf8)
        if case let .turnChunk(_, rawSegs) = SSEEventDecoder.decode(event: "turn_chunk", rawData: noSegJSON, decoder: sseDecoder)?.event { expect(rawSegs == nil, "turn_chunk without segments skips rawSegmentsData retention") } else { expect(false, "expected turnChunk event without segments") }
        let previewSrc = "Check [docs](https://example.com) and ```swift\nlet x = 1\n``` **bold**"; let p1 = plainPreview(previewSrc); let p2 = plainPreview(previewSrc)
        expectEqual(p1, p2, "plainPreview cache returns identical output")
        expect(p1.contains("docs") && p1.contains("bold"), "plainPreview strips markdown cleanly")
        let proseAndCode = """
        # Title
        First paragraph with **bold** and `code`.
        - Item one
        - Item two
        - Item three
        > Quoted line
        [^1]: Footnote note
        ```swift
        let x = 1
        ```
        Trailing paragraph.
        """
        let groupedBlocks = MarkdownText.parse(proseAndCode, useCache: false); let segs = MarkdownText.groupRenderSegments(groupedBlocks)
        expectEqual(segs.count, 3, "prose blocks before and after code card group cleanly")
        if case let .prose(firstProse) = segs[0] { expectEqual(firstProse.count, 5, "heading+para+list+quote+footnote merge into one continuous selectable prose segment") } else { expect(false, "first segment should be .prose") }
        if case .widget(.code) = segs[1] { expect(true, "middle segment is code widget") } else { expect(false, "middle segment should be .widget(.code)") }
        if case let .prose(trailingProse) = segs[2] { expectEqual(trailingProse.count, 1, "trailing paragraph forms prose segment") } else { expect(false, "last segment should be .prose") }
        let tv = HubSelectableNSTextView.makeTextKit1()
        expect(tv.layoutManager != nil && tv.textContainer != nil, "HubSelectableNSTextView initializes TextKit 1 layoutManager")
        let multiLine = NSAttributedString(string: "First paragraph with enough words to wrap across multiple lines inside a narrow bubble.\n\n• Item one\n• Item two\n• Item three", attributes: [.font: NSFont.systemFont(ofSize: 14)])
        tv.textStorage?.setAttributedString(multiLine)
        let measured = tv.measureSize(proposedWidth: 320)
        expect(measured.width > 100 && measured.width <= 320, "HubSelectableNSTextView measures width within proposal (\(measured.width))")
        expect(measured.height > 70, "HubSelectableNSTextView measures multi-line height accurately (\(measured.height))")
        let shortTv = HubSelectableNSTextView.makeTextKit1(); shortTv.textStorage?.setAttributedString(NSAttributedString(string: "短消息", attributes: [.font: NSFont.systemFont(ofSize: 14)]))
        let shortMeasured = shortTv.measureSize(proposedWidth: 320)
        expect(shortMeasured.width < 80, "unwrapped short text hugs content instead of proposal (\(shortMeasured.width))")
        let paragraphsTv = HubSelectableNSTextView.makeTextKit1(); paragraphsTv.textStorage?.setAttributedString(NSAttributedString(string: "第一行\n第二行\n第三行", attributes: [.font: NSFont.systemFont(ofSize: 14)]))
        let paragraphsMeasured = paragraphsTv.measureSize(proposedWidth: 320)
        expect(paragraphsMeasured.width < 80, "unwrapped explicit newlines hug longest line (\(paragraphsMeasured.width))")
        let wrappedTv = HubSelectableNSTextView.makeTextKit1(); wrappedTv.textStorage?.setAttributedString(NSAttributedString(string: String(repeating: "很长的消息内容", count: 40), attributes: [.font: NSFont.systemFont(ofSize: 14)]))
        let wrappedMeasured = wrappedTv.measureSize(proposedWidth: 320)
        expect(wrappedMeasured.width == 320, "wrapped text fills max proposal width (\(wrappedMeasured.width))")
        tv.setSelectedRange(NSRange(location: 0, length: multiLine.length))
        expectEqual(tv.selectedRange().length, multiLine.length, "HubSelectableNSTextView selects continuously across paragraphs and list items")
        let listMd = "1. 请检查 `slate / strategy-daily-health-and-fix` 的运行状态"; let listBlocks = MarkdownText.parse(listMd, useCache: false); let listAttr = buildMacMarkdownAttributedString(blocks: listBlocks, palette: pal, fg: pal.text, fgTag: 1, dynamicTypeSize: .medium, useCache: false); var foundNativeBg = false
        listAttr.enumerateAttribute(.backgroundColor, in: NSRange(location: 0, length: listAttr.length), options: []) { val, _, _ in if val != nil { foundNativeBg = true } }
        expect(!foundNativeBg, "buildMacMarkdownAttributedString does not emit native .backgroundColor for inline code")
        let listTv = HubSelectableNSTextView.makeTextKit1()
        listTv.textStorage?.setAttributedString(listAttr)
        let listWidth: CGFloat = 220; let listSize = listTv.measureSize(proposedWidth: listWidth); listTv.frame = NSRect(origin: .zero, size: listSize)
        listTv.layout()
        let listSegs = listTv.inlineBackgroundSegments()
        expect(listSegs.count >= 2, "wrapped inline code in ordered list splits into >= 2 background segments (\(listSegs.count))")
        if listSegs.count >= 2 { let headIndent: CGFloat = 18; expect(listSegs[0].rect.maxX < listWidth - 2, "first line inline code background does not stretch to container edge (\(listSegs[0].rect.maxX) vs \(listWidth))"); expect(listSegs[1].rect.minX >= headIndent - 2, "wrapped line inline code background respects list headIndent (\(listSegs[1].rect.minX) vs \(headIndent))"); expect(listSegs[1].rect.minY > listSegs[0].rect.maxY + 1, "wrapped inline code lines have vertical breathing gap (\(listSegs[0].rect.maxY) -> \(listSegs[1].rect.minY))") }
        let bulletMd = "- 时间：`2026-12-14-12:00:00-strategy-health-check` 完成"; let bulletAttr = buildMacMarkdownAttributedString(blocks: MarkdownText.parse(bulletMd, useCache: false), palette: pal, fg: pal.text, fgTag: 1, dynamicTypeSize: .medium, useCache: false); let bulletTv = HubSelectableNSTextView.makeTextKit1()
        bulletTv.textStorage?.setAttributedString(bulletAttr)
        let bulletSize = bulletTv.measureSize(proposedWidth: 210); bulletTv.frame = NSRect(origin: .zero, size: bulletSize)
        bulletTv.layout()
        let bulletSegs = bulletTv.inlineBackgroundSegments()
        expect(bulletSegs.count >= 2, "wrapped long token inline code in bullet list splits into >= 2 segments (\(bulletSegs.count))")
        if bulletSegs.count >= 2 { expect(bulletSegs[1].rect.minX >= 16, "bullet list wrapped line does not intrude into marker indent (\(bulletSegs[1].rect.minX))"); expect(bulletSegs[1].rect.minY > bulletSegs[0].rect.maxY + 1, "bullet list wrapped lines do not overlap vertically") }
        let quoteMd = "> 检查 `slate / strategy-daily-health-and-fix` 状态"; let quoteAttr = buildMacMarkdownAttributedString(blocks: MarkdownText.parse(quoteMd, useCache: false), palette: pal, fg: pal.text, fgTag: 1, dynamicTypeSize: .medium, useCache: false); let quoteTv = HubSelectableNSTextView.makeTextKit1()
        quoteTv.textStorage?.setAttributedString(quoteAttr)
        let quoteSize = quoteTv.measureSize(proposedWidth: 210); quoteTv.frame = NSRect(origin: .zero, size: quoteSize)
        quoteTv.layout()
        let quoteSegs = quoteTv.inlineBackgroundSegments()
        expect(quoteSegs.count >= 2, "wrapped inline code in quote splits into >= 2 segments (\(quoteSegs.count))")
        if quoteSegs.count >= 2 { let quoteIndent: CGFloat = 15; expect(quoteSegs[1].rect.minX >= quoteIndent - 2, "quote wrapped line respects quote indent (\(quoteSegs[1].rect.minX))"); expect(quoteSegs[1].rect.minY > quoteSegs[0].rect.maxY + 1, "quote wrapped lines do not overlap vertically") }
        let paraMd = "普通段落中的 `slate / strategy-daily-health-and-fix` 和 `2026-12-14 12:00` 混排折行"; let paraAttr = buildMacMarkdownAttributedString(blocks: MarkdownText.parse(paraMd, useCache: false), palette: pal, fg: pal.text, fgTag: 1, dynamicTypeSize: .medium, useCache: false); let paraTv = HubSelectableNSTextView.makeTextKit1()
        paraTv.textStorage?.setAttributedString(paraAttr)
        let paraWidth: CGFloat = 200; let paraSize = paraTv.measureSize(proposedWidth: paraWidth); paraTv.frame = NSRect(origin: .zero, size: paraSize)
        paraTv.layout()
        let paraSegs = paraTv.inlineBackgroundSegments()
        expect(paraSegs.count >= 3, "paragraph with wrapped and second inline code produces >= 3 segments (\(paraSegs.count))")
        if paraSegs.count >= 2 { expect(paraSegs[0].rect.maxX < paraWidth - 2, "paragraph wrapped first line does not stretch to container edge (\(paraSegs[0].rect.maxX))"); expect(paraSegs[1].rect.minY > paraSegs[0].rect.maxY + 1, "paragraph wrapped lines have vertical breathing gap") }
        if let rep = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: max(1, Int(ceil(listSize.width))), pixelsHigh: max(1, Int(ceil(listSize.height))), bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0), let ctx = NSGraphicsContext(bitmapImageRep: rep) { NSGraphicsContext.saveGraphicsState(); NSGraphicsContext.current = ctx; listTv.setSelectedRange(NSRange(location: 0, length: min(12, listAttr.length))); listTv.drawBackground(in: NSRect(origin: .zero, size: listSize)); NSGraphicsContext.restoreGraphicsState(); expect(true, "drawBackground executes cleanly with selection and inline code backgrounds") }
        let streamChunk1 = "TG 语音已开录，每 10 分钟滚"; let streamChunk2 = "TG 语音已开录，每 10 分钟滚动摘要已开启"
        let streamAttr1 = buildMacMarkdownAttributedString(blocks: MarkdownText.parse(streamChunk1, useCache: false), palette: pal, fg: pal.text, fgTag: 1, dynamicTypeSize: .medium, useCache: false)
        let streamAttr2 = buildMacMarkdownAttributedString(blocks: MarkdownText.parse(streamChunk2, useCache: false), palette: pal, fg: pal.text, fgTag: 1, dynamicTypeSize: .medium, useCache: false)
        let streamKey1 = MacSelectableRenderKey(id: "stream-1", textLength: streamAttr1.length); let streamKey2 = MacSelectableRenderKey(id: "stream-2", textLength: streamAttr2.length)
        let streamTv = HubSelectableNSTextView.makeTextKit1()
        expect(streamTv.applyAttributedTextIfNeeded(streamAttr1, renderKey: streamKey1, invalidateIntrinsic: false), "initial streaming chunk applies to textStorage")
        let size1 = streamTv.measureSize(proposedWidth: 760); streamTv.frame = NSRect(origin: .zero, size: size1); streamTv.layout()
        expect(streamTv.applyAttributedTextIfNeeded(streamAttr2, renderKey: streamKey2, invalidateIntrinsic: false), "sizeThatFits syncs updated streaming chunk before measuring")
        let size2 = streamTv.measureSize(proposedWidth: 760)
        expect(size2.width > size1.width + 20, "measured width grows for appended streaming text (\(size1.width) -> \(size2.width))")
        streamTv.frame = NSRect(origin: .zero, size: size2); streamTv.layout()
        if let lm = streamTv.layoutManager, let tc = streamTv.textContainer { let used2 = lm.usedRect(for: tc); expect(used2.height <= size2.height + 1, "laid-out height does not overflow measured frame (\(used2.height) vs \(size2.height))") }
        expect(!streamTv.applyAttributedTextIfNeeded(streamAttr2, renderKey: streamKey2, invalidateIntrinsic: true), "subsequent updateNSView skips redundant textStorage update for same renderKey")
        streamTv.setSelectedRange(NSRange(location: 0, length: streamAttr2.length))
        expect(streamTv.applyAttributedTextIfNeeded(streamAttr1, renderKey: streamKey1, invalidateIntrinsic: false), "shrinking text applies new renderKey")
        expectEqual(streamTv.selectedRange().length, 0, "out-of-bounds selection is cleared when text shrinks")
        // Regression test: SwiftUI narrow width probes (e.g. 68pt / 100pt) during streaming must NOT
        // corrupt the live NSTextView's textContainer.containerSize when bounds.width is wider (508pt).
        let probeLongText = String(repeating: "实测结论提示：仅通过单元测试构造离线对象无法捕获真实布局竞态。", count: 5)
        let probeAttr = buildMacMarkdownAttributedString(blocks: MarkdownText.parse(probeLongText, useCache: false), palette: pal, fg: pal.text, fgTag: 1, dynamicTypeSize: .medium, useCache: false)
        let probeKey = MacSelectableRenderKey(id: "probe-long", textLength: probeAttr.length)
        let probeTv = HubSelectableNSTextView.makeTextKit1()
        probeTv.applyAttributedTextIfNeeded(probeAttr, renderKey: probeKey, invalidateIntrinsic: false)
        let wideSize = probeTv.measureForSwiftUI(proposedWidth: 508, cacheMeasure: false)
        probeTv.frame = NSRect(origin: .zero, size: wideSize)
        probeTv.layout()
        let narrowProbeSize = probeTv.measureForSwiftUI(proposedWidth: 68, cacheMeasure: false)
        expect(narrowProbeSize.height > wideSize.height * 3, "narrow 68pt probe still returns tall wrapped size (\(narrowProbeSize.height) vs \(wideSize.height))")
        if let tc = probeTv.textContainer, let lm = probeTv.layoutManager {
            expect(abs(tc.containerSize.width - probeTv.bounds.width) <= 0.5, "narrow SwiftUI probe does not corrupt live textContainer.containerSize.width (\(tc.containerSize.width) vs bounds \(probeTv.bounds.width))")
            let usedAfterProbe = lm.usedRect(for: tc)
            expect(usedAfterProbe.height <= probeTv.bounds.height + 2.0, "live text view usedRect does not overflow bounds after narrow probe (\(usedAfterProbe.height) vs \(probeTv.bounds.height))")
        }
        // Incremental growth at constant placed width (508pt) syncs and stays aligned
        let probeLongText2 = probeLongText + "\n\n追加第二段流式输出，确保在 508pt 宽度下高度正确增长且无截断。"
        let probeAttr2 = buildMacMarkdownAttributedString(blocks: MarkdownText.parse(probeLongText2, useCache: false), palette: pal, fg: pal.text, fgTag: 1, dynamicTypeSize: .medium, useCache: false)
        let probeKey2 = MacSelectableRenderKey(id: "probe-long-2", textLength: probeAttr2.length)
        probeTv.applyAttributedTextIfNeeded(probeAttr2, renderKey: probeKey2, invalidateIntrinsic: false)
        let wideSize2 = probeTv.measureForSwiftUI(proposedWidth: 508, cacheMeasure: false)
        expect(wideSize2.height > wideSize.height + 16, "growing streaming text increases measured height at 508pt (\(wideSize.height) -> \(wideSize2.height))")
        probeTv.frame = NSRect(origin: .zero, size: wideSize2)
        if let tc = probeTv.textContainer, let lm = probeTv.layoutManager {
            expect(abs(tc.containerSize.width - probeTv.bounds.width) <= 0.5, "setFrameSize keeps textContainer width aligned with bounds (\(tc.containerSize.width) vs \(probeTv.bounds.width))")
            let usedAfterGrow = lm.usedRect(for: tc)
            expect(usedAfterGrow.height <= probeTv.bounds.height + 2.0, "growing streaming text does not clip vertically (\(usedAfterGrow.height) vs \(probeTv.bounds.height))")
        }
        MacTextKitMeasurer.resetCacheForTesting()
        let dragLongAttr = NSAttributedString(string: String(repeating: "Sidebar drag layout stress test paragraph with **bold** and inline text. ", count: 12), attributes: [.font: NSFont.systemFont(ofSize: 14)])
        let dragKey = MacSelectableRenderKey(id: "drag-long", textLength: dragLongAttr.length)
        let uncachedSize = MacTextKitMeasurer.measure(dragLongAttr, renderKey: nil, proposedWidth: 280)
        let cachedSize1 = MacTextKitMeasurer.measure(dragLongAttr, renderKey: dragKey, proposedWidth: 280)
        let cachedSize2 = MacTextKitMeasurer.measure(dragLongAttr, renderKey: dragKey, proposedWidth: 280)
        expectEqual(cachedSize1, uncachedSize, "cached MacTextKitMeasurer matches uncached measurement")
        expectEqual(cachedSize2, cachedSize1, "repeat cached MacTextKitMeasurer returns identical size")
        let shortDragAttr = NSAttributedString(string: "Short message", attributes: [.font: NSFont.systemFont(ofSize: 14)])
        let shortDragKey = MacSelectableRenderKey(id: "drag-short", textLength: shortDragAttr.length)
        let shortAt260 = MacTextKitMeasurer.measure(shortDragAttr, renderKey: shortDragKey, proposedWidth: 260)
        let shortAt380 = MacTextKitMeasurer.measure(shortDragAttr, renderKey: shortDragKey, proposedWidth: 380)
        expectEqual(shortAt380, shortAt260, "unwrapped fast path returns identical size across wider drag widths")
        let tUncached0 = CFAbsoluteTimeGetCurrent()
        for _ in 0..<60 { _ = MacTextKitMeasurer.measure(dragLongAttr, renderKey: nil, proposedWidth: 280) }
        let uncachedMs = (CFAbsoluteTimeGetCurrent() - tUncached0) * 1000.0
        let tCached0 = CFAbsoluteTimeGetCurrent()
        for _ in 0..<6000 { _ = MacTextKitMeasurer.measure(dragLongAttr, renderKey: dragKey, proposedWidth: 280) }
        let cachedMs = max(0.001, (CFAbsoluteTimeGetCurrent() - tCached0) * 1000.0)
        let measureSpeedup = (uncachedMs / 60.0) / (cachedMs / 6000.0)
        expect(measureSpeedup >= 50.0, "MacTextKitMeasurer cache achieves >= 50x speedup (got \(String(format: "%.1f", measureSpeedup))x)")
        // MathBlockView.splitTopLevelFracs brace depth & escape regression checks
        expectEqual(MathBlockView.splitTopLevelFracs(#"\frac{1}{2} + \frac{3}{4}"#), [.frac(num: "1", den: "2"), .text(" + "), .frac(num: "3", den: "4")], "splits top-level fractions")
        expectEqual(MathBlockView.splitTopLevelFracs(#"\sqrt{\frac{1}{2}}"#), [.text(#"\sqrt{\frac{1}{2}}"#)], "does not split frac inside braces")
        expectEqual(MathBlockView.splitTopLevelFracs(#"a + \{\frac{1}{2}\}"#), [.text(#"a + \{"#), .frac(num: "1", den: "2"), .text(#"\}"#)], "handles escaped braces around frac")
        expectEqual(MathBlockView.splitTopLevelFracs(#"\text{\frac{a}{b}} + \dfrac{c}{d}"#), [.text(#"\text{\frac{a}{b}} + "#), .frac(num: "c", den: "d")], "splits only outer dfrac")
        // Styled synthetic parens in \frac rendering
        let parenFrac = MarkdownText.renderMathAttributedUncached(#"\frac{a + b}{c + d}"#, baseColor: pal.text, baseSize: 14)
        expectEqual(String(parenFrac.characters), "(a + b)/(c + d)", "parenthesized frac text preserved")
        expect(parenFrac.runs.allSatisfy { $0.font != nil && $0.foregroundColor != nil }, "synthetic frac parens carry font and foregroundColor")
        if failed > 0 { fputs("MarkdownPerfTests: \(passed) passed, \(failed) failed\n", stderr); exit(1) }
        print("MarkdownPerfTests: \(passed) passed, 0 failed " + "(10x 21KB inline: \(String(format: "%.1f", inlineElapsedMs))ms, 10k RFC3339: \(String(format: "%.2f", isoElapsedMs))ms)")
    }
}
