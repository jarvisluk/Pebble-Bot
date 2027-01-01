import Foundation

private struct GoldenTraces: Decodable {
    let schemaVersion: Int
    let cursorReconnectCases: [CursorReconnectCase]
    let utf16ChunkMergeCases: [UTF16ChunkMergeCase]
    let staleStatusAntiResurrectionCases: [StaleStatusCase]
}

private struct CursorReconnectCase: Decodable {
    let name: String
    let bootstrapCursor: String
    let bootstrapSeq: Int64
    let events: [CursorEventCase]
    let wantFinalSeq: Int64
    let wantFinalEpoch: String
}

private struct CursorEventCase: Decodable {
    let type: String
    let id: String
    let seq: Int64
    let wantAction: String
}

private struct UTF16ChunkMergeCase: Decodable {
    let name: String
    let botId: String?
    let turnId: String?
    let sessionId: String?
    let turn: Int?
    let chunks: [ChunkVector]?
    let wantText: String
    let wantTextUtf16Len: Int?
    let wantInterimText: String?
    let wantInterimUtf16Len: Int?
    let existing: String?
    let existingOffset: Int?
    let incoming: String?
    let incomingOffset: Int?
    let wantOffset: Int?
    let sliceSample: String?
    let sliceSkipUtf16: Int?
    let wantSliceResult: String?
}

private struct ChunkVector: Decodable {
    let chunk: String
    let segmentSeq: Int
    let interimKind: String?
    let interimText: String?
    let textOffset: Int
    let interimOffset: Int
}

private struct StaleStatusCase: Decodable {
    let name: String
    let botId: String
    let settledTurnId: String
    let settledAssistantMsgId: String
    let settledAssistantText: String
    let settledUpdatedAtMs: Int64
    let incomingStaleStatus: IncomingStaleStatus
    let wantBusy: Bool
    let wantLiveTurnCleared: Bool
}

private struct IncomingStaleStatus: Decodable {
    let busy: Bool
    let turnId: String
    let updatedAtMs: Int64
}

private func utf16SuffixSafe(of chunk: String, droppingUTF16Prefix skipUTF16: Int) -> String {
    guard skipUTF16 > 0 else { return chunk }
    let utf16 = chunk.utf16
    guard skipUTF16 < utf16.count else { return "" }
    let cutIdx = utf16.index(utf16.startIndex, offsetBy: skipUTF16)
    if let scalarIdx = cutIdx.samePosition(in: chunk.unicodeScalars) {
        return String(chunk[scalarIdx...])
    }
    if let nextIdx = utf16.index(cutIdx, offsetBy: 1, limitedBy: utf16.endIndex),
       let scalarIdx = nextIdx.samePosition(in: chunk.unicodeScalars) {
        return String(chunk[scalarIdx...])
    }
    return ""
}

private func mergeChunkUTF16(_ existing: String, curOff: Int, chunk: String, chunkOff: Int) -> (String, Int) {
    guard !chunk.isEmpty else { return (existing, curOff) }
    let curEnd = max(curOff, existing.utf16.count)
    let chunkEnd = chunkOff + chunk.utf16.count
    if chunkEnd <= curEnd { return (existing, curEnd) }
    let suffix = chunkOff <= curEnd ? utf16SuffixSafe(of: chunk, droppingUTF16Prefix: curEnd - chunkOff) : chunk
    return (existing + suffix, max(curEnd, chunkEnd))
}

@main
struct LiveTurnGoldenTests {
    static func fail(_ msg: String) -> Never {
        fputs("FAIL: \(msg)\n", stderr)
        exit(1)
    }

    static func assertEq<T: Equatable>(_ got: T, _ want: T, _ label: String) {
        if got != want {
            fail("\(label): got \(got), want \(want)")
        }
    }

    static func main() throws {
        let fm = FileManager.default
        let candidate = URL(fileURLWithPath: fm.currentDirectoryPath)
            .appendingPathComponent("testdata/live_turn/golden_traces.json")
        guard let data = try? Data(contentsOf: candidate) else {
            fail("could not read \(candidate.path)")
        }
        let traces = try JSONDecoder().decode(GoldenTraces.self, from: data)
        assertEq(traces.schemaVersion, 1, "schemaVersion")

        // 1. Cursor reconnect & epoch switch
        for tc in traces.cursorReconnectCases {
            var curEpoch = String(tc.bootstrapCursor.split(separator: ":").first ?? "")
            var curSeq = tc.bootstrapSeq
            var floorSeq = tc.bootstrapSeq
            for ev in tc.events {
                let evEpoch = String(ev.id.split(separator: ":").first ?? "")
                let gotAction: String
                if evEpoch != curEpoch {
                    gotAction = "deliver_and_resync"
                    curEpoch = evEpoch
                    curSeq = ev.seq
                    floorSeq = 0
                } else if ev.seq <= floorSeq {
                    gotAction = "drop_stale"
                } else {
                    gotAction = "deliver"
                    curSeq = max(curSeq, ev.seq)
                }
                assertEq(gotAction, ev.wantAction, "\(tc.name):\(ev.id)")
            }
            assertEq(curEpoch, tc.wantFinalEpoch, "\(tc.name):finalEpoch")
            assertEq(curSeq, tc.wantFinalSeq, "\(tc.name):finalSeq")
        }

        // 2. UTF-16 chunk offset merge (CJK + emoji surrogate pairs)
        for tc in traces.utf16ChunkMergeCases {
            if let sample = tc.sliceSample, let skip = tc.sliceSkipUtf16, let wantSlice = tc.wantSliceResult {
                assertEq(utf16SuffixSafe(of: sample, droppingUTF16Prefix: skip), wantSlice, "\(tc.name):slice")
            }
            if let ex = tc.existing, let exOff = tc.existingOffset, let inc = tc.incoming, let incOff = tc.incomingOffset, let wantOff = tc.wantOffset {
                let (merged, nextOff) = mergeChunkUTF16(ex, curOff: exOff, chunk: inc, chunkOff: incOff)
                assertEq(merged, tc.wantText, "\(tc.name):text")
                assertEq(nextOff, wantOff, "\(tc.name):offset")
                continue
            }
            var text = ""
            var interim = ""
            var textOff = 0
            var interimOff = 0
            var lastSeg = 0
            for ch in tc.chunks ?? [] {
                (text, textOff) = mergeChunkUTF16(text, curOff: textOff, chunk: ch.chunk, chunkOff: ch.textOffset)
                if ch.segmentSeq != lastSeg {
                    lastSeg = ch.segmentSeq
                    if let it = ch.interimText, !it.isEmpty {
                        interim = it
                        interimOff = it.utf16.count
                    } else {
                        interim = ""
                        interimOff = 0
                        (interim, interimOff) = mergeChunkUTF16(interim, curOff: interimOff, chunk: ch.chunk, chunkOff: ch.interimOffset)
                    }
                } else {
                    (interim, interimOff) = mergeChunkUTF16(interim, curOff: interimOff, chunk: ch.chunk, chunkOff: ch.interimOffset)
                }
            }
            assertEq(text, tc.wantText, "\(tc.name):text")
            if let wl = tc.wantTextUtf16Len { assertEq(text.utf16.count, wl, "\(tc.name):textUtf16Len") }
            if let wi = tc.wantInterimText { assertEq(interim, wi, "\(tc.name):interimText") }
            if let wil = tc.wantInterimUtf16Len { assertEq(interim.utf16.count, wil, "\(tc.name):interimUtf16Len") }
        }

        // 3. Stale remote status anti-resurrection
        for tc in traces.staleStatusAntiResurrectionCases {
            let isStale = tc.incomingStaleStatus.turnId == tc.settledTurnId && tc.incomingStaleStatus.updatedAtMs <= tc.settledUpdatedAtMs
            let finalBusy = isStale ? false : tc.incomingStaleStatus.busy
            assertEq(finalBusy, tc.wantBusy, "\(tc.name):busy")
            assertEq(isStale, tc.wantLiveTurnCleared, "\(tc.name):liveTurnCleared")
        }

        print("LiveTurnGoldenTests: all \(traces.cursorReconnectCases.count + traces.utf16ChunkMergeCases.count + traces.staleStatusAntiResurrectionCases.count) golden trace cases passed")
    }
}
