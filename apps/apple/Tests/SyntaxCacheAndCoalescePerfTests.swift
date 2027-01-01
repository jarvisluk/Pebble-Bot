import Foundation
import SwiftUI

#if os(macOS)
import AppKit
typealias PlatformColor = NSColor
typealias PlatformImage = NSImage
#else
import UIKit
typealias PlatformColor = UIColor
typealias PlatformImage = UIImage
#endif

struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }
struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String }
func platformColorToHex(_ c: Color) -> String? { nil }
let enStrings: [String: String] = [:]
let zhStrings: [String: String] = [:]

@main
struct SyntaxCacheAndCoalescePerfTests {
    static func expect(_ condition: Bool, _ message: String) {
        if !condition {
            fputs("FAIL: \(message)\n", stderr)
            exit(1)
        }
    }

    static func main() {
        let palette = Palette.dark
        SyntaxHighlighter.clearCache()

        // 1. Collision safety: identical 32-byte prefix, identical 32-byte suffix, identical length, different middle.
        let prefix = "// " + String(repeating: "a", count: 32) + "\n"
        let suffix = "\n// " + String(repeating: "z", count: 32)
        let codeA = prefix + "let alpha = computeValue(x: 1)" + suffix
        let codeB = prefix + "let omega = computeValue(x: 2)" + suffix
        expect(codeA.utf8.count == codeB.utf8.count, "collision inputs must have identical byte length")
        expect(String(codeA.utf8.prefix(32)) == String(codeB.utf8.prefix(32)), "collision inputs must share 32B prefix")
        expect(String(codeA.utf8.suffix(32)) == String(codeB.utf8.suffix(32)), "collision inputs must share 32B suffix")

        let hiA1 = SyntaxHighlighter.highlight(codeA, language: "swift", palette: palette)
        let hiB = SyntaxHighlighter.highlight(codeB, language: "swift", palette: palette)
        let hiA2 = SyntaxHighlighter.highlight(codeA, language: "swift", palette: palette)

        let textA1 = String(hiA1.characters)
        let textB = String(hiB.characters)
        let textA2 = String(hiA2.characters)
        expect(textA1 == codeA, "highlighted codeA text mismatch")
        expect(textB == codeB, "highlighted codeB text mismatch (possible cache key collision)")
        expect(textA1 != textB, "distinct middle content must not collide in SyntaxHighlighter cache")
        expect(textA2 == codeA, "repeated cache hit for codeA must preserve exact text")

        // 2. Large-block cache hit test (20KB)
        let baseLine = "let value = computeTotal(items: items, taxRate: 0.08) // calc line\n"
        let largeCode = String(repeating: baseLine, count: 300)
        _ = SyntaxHighlighter.highlight(largeCode, language: "swift", palette: palette)
        let t0 = CFAbsoluteTimeGetCurrent()
        var syntaxGuard = 0
        for _ in 0..<2000 {
            syntaxGuard += SyntaxHighlighter.highlight(largeCode, language: "swift", palette: palette).characters.count
        }
        let syntaxMs = (CFAbsoluteTimeGetCurrent() - t0) * 1000.0
        expect(syntaxGuard == largeCode.count * 2000, "large block cache hit guard mismatch")

        // 2b. Multi-byte delimiter scanning (findASCII memchr fast path) correctness
        let htmlCommentSample = "<div><!-- - -- --- end --><span>ok</span></div>"
        let cCommentSample = "int x = 1; /* * / ** end */ int y = 2;"
        let pyDocSample = "s = \"\"\"\" \"\" end \"\"\"\ny = 1"
        expect(String(SyntaxHighlighter.highlight(htmlCommentSample, language: "html", palette: palette).characters) == htmlCommentSample, "HTML comment scan preserves exact text")
        expect(String(SyntaxHighlighter.highlight(cCommentSample, language: "c", palette: palette).characters) == cCommentSample, "C block comment scan preserves exact text")
        expect(String(SyntaxHighlighter.highlight(pyDocSample, language: "python", palette: palette).characters) == pyDocSample, "Python triple-quote scan preserves exact text")

        // 3. SSEEventDecoder.coalesceDecodedEvents: turnChunk text, metadata, and needsResync OR semantics
        let turnItems: [(event: DecodedSSEEvent, needsResync: Bool)] = [
            (
                event: .turnChunk(
                    SSETurnChunkPayload(botId: "b1", chunk: "Hello", segmentSeq: 0, turnId: "t1", startedAt: 0, sessionId: "", turn: 0),
                    rawSegmentsData: nil
                ),
                needsResync: false
            ),
            (
                event: .turnChunk(
                    SSETurnChunkPayload(botId: "b1", chunk: ", ", segmentSeq: 0, interimKind: "prose", interimOrder: 2, turnId: "t1", startedAt: 1234, sessionId: "s1", turn: 7),
                    rawSegmentsData: nil
                ),
                needsResync: true
            ),
            (
                event: .turnChunk(
                    SSETurnChunkPayload(botId: "b1", chunk: "world!", segmentSeq: 0, interimOrder: 1, turnId: "t1"),
                    rawSegmentsData: nil
                ),
                needsResync: false
            ),
            // Different segmentSeq must NOT merge
            (
                event: .turnChunk(
                    SSETurnChunkPayload(botId: "b1", chunk: "seg1", segmentSeq: 1, turnId: "t1"),
                    rawSegmentsData: nil
                ),
                needsResync: false
            ),
        ]
        let coalescedTurns = SSEEventDecoder.coalesceDecodedEvents(turnItems)
        expect(coalescedTurns.count == 2, "expected 2 coalesced turnChunk events, got \(coalescedTurns.count)")
        expect(coalescedTurns[0].needsResync == true, "turnChunk needsResync OR semantics failed")
        expect(coalescedTurns[1].needsResync == false, "separate turnChunk needsResync should be false")
        if case let .turnChunk(p0, _) = coalescedTurns[0].event {
            expect(p0.chunk == "Hello, world!", "turnChunk merged text mismatch: \(p0.chunk ?? "nil")")
            expect(p0.startedAt == 1234, "turnChunk startedAt merge mismatch")
            expect(p0.sessionId == "s1", "turnChunk sessionId merge mismatch")
            expect(p0.turn == 7, "turnChunk turn merge mismatch")
            expect(p0.interimKind == "prose", "turnChunk interimKind merge mismatch")
            expect(p0.interimOrder == 2, "turnChunk interimOrder max merge mismatch")
        } else {
            expect(false, "expected .turnChunk at index 0")
        }

        // 3b. Offset-aware turnChunk coalescing: contiguous UTF-16 offsets coalesce preserving start offset;
        // overlapping/duplicate offsets must NOT blindly concatenate before offset dedup runs.
        let offsetTurnItems: [(event: DecodedSSEEvent, needsResync: Bool)] = [
            (
                event: .turnChunk(
                    SSETurnChunkPayload(botId: "b1", chunk: "A\u{1F600}", segmentSeq: 1, turnId: "t2", textOffset: 0, interimOffset: 0),
                    rawSegmentsData: nil
                ),
                needsResync: false
            ),
            (
                event: .turnChunk(
                    SSETurnChunkPayload(botId: "b1", chunk: "BC", segmentSeq: 1, turnId: "t2", textOffset: 3, interimOffset: 3),
                    rawSegmentsData: nil
                ),
                needsResync: false
            ),
            (
                event: .turnChunk(
                    SSETurnChunkPayload(botId: "b1", chunk: "BC!", segmentSeq: 1, turnId: "t2", textOffset: 3, interimOffset: 3),
                    rawSegmentsData: nil
                ),
                needsResync: false
            ),
        ]
        let coalescedOffsetTurns = SSEEventDecoder.coalesceDecodedEvents(offsetTurnItems)
        expect(coalescedOffsetTurns.count == 2, "contiguous offset chunks coalesce while overlapping chunk stays separate (got \(coalescedOffsetTurns.count))")
        if case let .turnChunk(p0, _) = coalescedOffsetTurns[0].event,
           case let .turnChunk(p1, _) = coalescedOffsetTurns[1].event {
            expect(p0.chunk == "A\u{1F600}BC", "contiguous UTF-16 offset chunks merged text mismatch")
            expect(p0.textOffset == 0 && p0.interimOffset == 0, "merged chunk keeps start UTF-16 offset")
            expect(p1.chunk == "BC!" && p1.textOffset == 3 && p1.interimOffset == 3, "overlapping chunk preserved intact for offset dedup")
        } else {
            expect(false, "expected two .turnChunk events in offset coalescing check")
        }

        // 4. SSEEventDecoder.coalesceDecodedEvents: taskChunk text, separation, and needsResync OR semantics
        let taskItems: [(event: DecodedSSEEvent, needsResync: Bool)] = [
            (event: .taskChunk(taskId: "tk1", chunk: "part1-"), needsResync: false),
            (event: .taskChunk(taskId: "tk1", chunk: "part2-"), needsResync: true),
            (event: .taskChunk(taskId: "tk1", chunk: "part3"), needsResync: false),
            (event: .taskChunk(taskId: "tk2", chunk: "other"), needsResync: false),
        ]
        let coalescedTasks = SSEEventDecoder.coalesceDecodedEvents(taskItems)
        expect(coalescedTasks.count == 2, "expected 2 coalesced taskChunk events, got \(coalescedTasks.count)")
        expect(coalescedTasks[0].needsResync == true, "taskChunk needsResync OR semantics failed")
        expect(coalescedTasks[1].needsResync == false, "separate taskChunk needsResync should be false")
        if case let .taskChunk(id0, ch0) = coalescedTasks[0].event {
            expect(id0 == "tk1" && ch0 == "part1-part2-part3", "taskChunk merged text mismatch: \(id0):\(ch0)")
        } else {
            expect(false, "expected .taskChunk at index 0")
        }

        // 5. Larger taskChunk & turnChunk coalescing smoke test (verifies no data loss across 200 chunks)
        var manyTask: [(event: DecodedSSEEvent, needsResync: Bool)] = []
        var expectedTask = ""
        for i in 0..<200 {
            let piece = "c\(i)-"
            expectedTask.append(piece)
            manyTask.append((event: .taskChunk(taskId: "tk-big", chunk: piece), needsResync: false))
        }
        let coalescedManyTask = SSEEventDecoder.coalesceDecodedEvents(manyTask)
        expect(coalescedManyTask.count == 1, "expected 1 coalesced large taskChunk")
        if case let .taskChunk(_, ch) = coalescedManyTask[0].event {
            expect(ch == expectedTask, "large taskChunk text mismatch")
        } else {
            expect(false, "expected .taskChunk for large merge")
        }

        print(String(format: "PASS SyntaxCacheAndCoalescePerfTests (20K_2000x_ms=%.2f)", syntaxMs))
    }
}
