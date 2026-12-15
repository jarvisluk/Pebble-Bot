import AppKit
import Foundation
import Observation
import SwiftUI

struct MeshInviteUsedEvent: Codable, Equatable, Sendable {
    var inviteId: String
}

struct LANJoinRequestView: Identifiable, Codable, Equatable {
    var id: String
}

struct IntranetDevicePickPrompt {
    struct Candidate: Identifiable {
        var id: String
        var target: String
        var port: Int
        var deviceName: String
        var title: String?
    }
    var botId: String
    var port: Int
    var path: String
    var candidates: [Candidate]
}

@Observable
final class HubStore {
    var bots: [BotStatus] = []
    var pendingIntranetPick: IntranetDevicePickPrompt? = nil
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
    static func fileTab(path: String) -> StageTab {
        StageTab(id: path, kind: .file, rawKind: "file", title: path)
    }
    static func filesTab(title: String, path: String) -> StageTab {
        StageTab(id: path, kind: .files, rawKind: "files", title: title)
    }
    static func browserTab(target: String, port: Int, deviceName: String, title: String?, path: String, botId: String, defaultTitle: String) -> StageTab {
        StageTab(id: "\(target):\(port)", kind: .browser, rawKind: "browser", title: title ?? defaultTitle)
    }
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
    static func font(_ role: Role, weight: Font.Weight = .regular, design: Font.Design = .default) -> Font {
        .system(size: 14, weight: weight, design: design)
    }
    static func platformFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont {
        NSFont.systemFont(ofSize: 14, weight: weight)
    }
    static func platformMonospacedFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont {
        NSFont.monospacedSystemFont(ofSize: 13, weight: weight)
    }
    static func scaledPointSize(_ role: Role, for dynamicTypeSize: DynamicTypeSize) -> CGFloat { 14 }
}

@main
enum MarkdownPerfTests {
    private static var passed = 0
    private static var failed = 0

    private static func expect(_ cond: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if cond {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n", stderr)
        }
    }

    private static func expectEqual<T: Equatable>(
        _ actual: T,
        _ expected: T,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        if actual == expected {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr)
        }
    }

    private static func links(in attr: AttributedString) -> [String] {
        attr.runs.compactMap { $0.link?.absoluteString }
    }

    static func main() {
        let pal = Palette.light

        let hWords = "hello here have how help http https: http:/ https://example.com/docs?q=1."
        let hAttr = MarkdownText.buildInlineAttributed(hWords, palette: pal, baseColor: pal.text, colorTag: 1, useCache: false)
        expectEqual(String(hAttr.characters), hWords, "bare URL preserves trailing period and non-URL h-words")
        expectEqual(links(in: hAttr), ["https://example.com/docs?q=1"], "extracts single bare URL cleanly")

        let htmlSrc = "a < b and <b>bold</b> <a href=\"https://example.org/p\">click</a> <br/> <https://pebble.local/x> <i>open"
        let htmlAttr = MarkdownText.buildInlineAttributed(htmlSrc, palette: pal, baseColor: pal.text, colorTag: 1, useCache: false)
        expectEqual(links(in: htmlAttr), ["https://example.org/p", "https://pebble.local/x"], "handles anchor and autolink")
        expect(String(htmlAttr.characters).contains("\n"), "converts <br/> to newline")
        expect(String(htmlAttr.characters).contains("a < b"), "preserves plain < comparison")
        expect(String(htmlAttr.characters).contains("<i>open"), "preserves unclosed tag")

        let fnSrc = "claim[^1] and def[^2]: not ref"
        let fnAttr = MarkdownText.buildInlineAttributed(fnSrc, palette: pal, baseColor: pal.text, colorTag: 1, useCache: false)
        expectEqual(String(fnAttr.characters), "claim[1] and def[^2]: not ref", "parses footnote ref without matching def")

        let crlfBlocks = MarkdownText.parse("# Title\r\n\r\n- [x] done\r\n1. item\r\n---\r\n[^1]: note", useCache: false)
        expectEqual(crlfBlocks.count, 4, "parses CRLF markdown blocks")
        if case let .list(items) = crlfBlocks[1] {
            expectEqual(items.count, 2, "parses task and ordered list items")
        } else {
            expect(false, "expected list block")
        }

        let histMsg = "Historical cached message with **bold** and https://example.com/hist"
        _ = MarkdownText.parse(histMsg, useCache: true)
        _ = MarkdownText.buildInlineAttributed(histMsg, palette: pal, baseColor: pal.text, colorTag: 1, useCache: true)
        expect(MarkdownText.hasCachedBlocks(histMsg), "historical blocks entered parser cache")
        expect(MarkdownText.hasCachedInline(histMsg, palette: pal, colorTag: 1), "historical inline entered inline cache")

        for k in 0..<600 {
            let streamPrefix = "Streaming token burst \(k) hello here have how help https://example.com/s/\(k)"
            _ = MarkdownText.parse(streamPrefix, useCache: false)
            _ = MarkdownText.buildInlineAttributed(streamPrefix, palette: pal, baseColor: pal.text, colorTag: 1, useCache: false)
        }
        expect(MarkdownText.hasCachedBlocks(histMsg), "streaming parse with useCache=false did not evict parser cache")
        expect(MarkdownText.hasCachedInline(histMsg, palette: pal, colorTag: 1), "streaming inline with useCache=false did not evict inline cache")

        let sentence = "Here we have high-frequency hardware helpers handling huge histories where x < y and z < w, check https://example.com/a and `code` and **bold** text. "
        let longPara = String(repeating: sentence, count: 140)
        let t0 = CFAbsoluteTimeGetCurrent()
        for _ in 0..<10 {
            _ = MarkdownText.buildInlineAttributed(longPara, palette: pal, baseColor: pal.text, colorTag: 1, useCache: false)
        }
        let inlineElapsedMs = (CFAbsoluteTimeGetCurrent() - t0) * 1000.0
        expect(inlineElapsedMs < 1000.0, "10x 21KB h-word paragraph inline parse completed in \(String(format: "%.1f", inlineElapsedMs))ms (< 1000ms)")

        let tsSamples = [
            "2026-12-14T13:09:53Z",
            "2026-12-14T13:09:53.456Z",
            "2026-12-14T21:09:53+08:00",
            "2026-12-14T08:09:53.123-05:00",
        ]
        let expectedBase: Int64 = 1797253793000
        expectEqual(parseFastRFC3339EpochMs(tsSamples[0]), expectedBase, "parses Z timestamp")
        expectEqual(parseFastRFC3339EpochMs(tsSamples[1]), expectedBase + 456, "parses fractional Z timestamp")
        expectEqual(parseFastRFC3339EpochMs(tsSamples[2]), expectedBase, "parses +08:00 offset")
        expectEqual(parseFastRFC3339EpochMs(tsSamples[3]), expectedBase + 123, "parses -05:00 offset")

        let t1 = CFAbsoluteTimeGetCurrent()
        var acc: Int64 = 0
        for i in 0..<10_000 {
            acc &+= parseFastRFC3339EpochMs(tsSamples[i & 3]) ?? 0
        }
        let isoElapsedMs = (CFAbsoluteTimeGetCurrent() - t1) * 1000.0
        expect(acc != 0 && isoElapsedMs < 200.0, "10k RFC3339 parses completed in \(String(format: "%.2f", isoElapsedMs))ms (< 200ms)")

        let sseDecoder = JSONDecoder()
        let chunkJSON = Data(#"{"seq":42,"payload":{"botId":"b1","turnId":"t1","chunk":"hello ","segmentSeq":2,"interimKind":"prose","interimText":"hello world","startedAt":"2026-12-14T13:09:53.456Z","segments":[{"seq":1,"kind":"thought","text":"plan","createdAt":"2026-12-14T13:09:53Z"}]}}"#.utf8)
        let decodedChunk = SSEEventDecoder.decode(event: "turn_chunk", rawData: chunkJSON, decoder: sseDecoder)
        expectEqual(decodedChunk?.seq, 42, "SSE envelope seq decoded off MainActor")
        if case let .turnChunk(payload, rawSegs) = decodedChunk?.event {
            expectEqual(payload.botId, "b1", "turn_chunk botId decoded")
            expectEqual(payload.chunk, "hello ", "turn_chunk text decoded")
            expectEqual(payload.startedAt, expectedBase + 456, "turn_chunk flexible RFC3339 startedAt decoded")
            expect(rawSegs != nil, "turn_chunk preserves rawSegmentsData for deferred decode")
            let segs = rawSegs.flatMap { SSEEventDecoder.decodeTurnChunkSegments(from: $0) }
            expectEqual(segs?.count, 1, "deferred segment decode extracts segments")
            expectEqual(segs?.first?.text, "plan", "deferred segment text matches")
        } else {
            expect(false, "expected turnChunk event")
        }

        let noSegJSON = Data(#"{"seq":43,"payload":{"botId":"b1","turnId":"t1","chunk":"world"}}"#.utf8)
        if case let .turnChunk(_, rawSegs) = SSEEventDecoder.decode(event: "turn_chunk", rawData: noSegJSON, decoder: sseDecoder)?.event {
            expect(rawSegs == nil, "turn_chunk without segments skips rawSegmentsData retention")
        } else {
            expect(false, "expected turnChunk event without segments")
        }

        let previewSrc = "Check [docs](https://example.com) and ```swift\nlet x = 1\n``` **bold**"
        let p1 = plainPreview(previewSrc)
        let p2 = plainPreview(previewSrc)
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
        let groupedBlocks = MarkdownText.parse(proseAndCode, useCache: false)
        let segs = MarkdownText.groupRenderSegments(groupedBlocks)
        expectEqual(segs.count, 3, "prose blocks before and after code card group cleanly")
        if case let .prose(firstProse) = segs[0] {
            expectEqual(firstProse.count, 5, "heading+para+list+quote+footnote merge into one continuous selectable prose segment")
        } else {
            expect(false, "first segment should be .prose")
        }
        if case .widget(.code) = segs[1] {
            expect(true, "middle segment is code widget")
        } else {
            expect(false, "middle segment should be .widget(.code)")
        }
        if case let .prose(trailingProse) = segs[2] {
            expectEqual(trailingProse.count, 1, "trailing paragraph forms prose segment")
        } else {
            expect(false, "last segment should be .prose")
        }

        let tv = HubSelectableNSTextView.makeTextKit1()
        expect(tv.layoutManager != nil && tv.textContainer != nil, "HubSelectableNSTextView initializes TextKit 1 layoutManager")
        let multiLine = NSAttributedString(
            string: "First paragraph with enough words to wrap across multiple lines inside a narrow bubble.\n\n• Item one\n• Item two\n• Item three",
            attributes: [.font: NSFont.systemFont(ofSize: 14)]
        )
        tv.textStorage?.setAttributedString(multiLine)
        let measured = tv.measureSize(proposedWidth: 320)
        expect(measured.width > 100 && measured.width <= 320, "HubSelectableNSTextView measures width within proposal (\(measured.width))")
        expect(measured.height > 70, "HubSelectableNSTextView measures multi-line height accurately (\(measured.height))")
        tv.setSelectedRange(NSRange(location: 0, length: multiLine.length))
        expectEqual(tv.selectedRange().length, multiLine.length, "HubSelectableNSTextView selects continuously across paragraphs and list items")

        if failed > 0 {
            fputs("MarkdownPerfTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print(
            "MarkdownPerfTests: \(passed) passed, 0 failed " +
            "(10x 21KB inline: \(String(format: "%.1f", inlineElapsedMs))ms, 10k RFC3339: \(String(format: "%.2f", isoElapsedMs))ms)"
        )
    }
}
