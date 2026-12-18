import AppKit
import AVFoundation
import Foundation

// Compile & run standalone from repo root:
//   swiftc -O -parse-as-library \
//     apps/apple/Tests/AppleClientPerfR15Tests.swift \
//     apps/apple/Pebble/DesktopV2Protocol.swift \
//     apps/apple/Pebble/Vault/AutoFillProviderCore.swift \
//     apps/apple/Pebble/Models.swift \
//     apps/apple/Pebble/Store/SSEEventDecoder.swift \
//     -o /tmp/apple_perf_r15_tests && /tmp/apple_perf_r15_tests

// MARK: - Minimal stubs for standalone compilation of Models.swift & SSEEventDecoder.swift
typealias PlatformImage = NSImage
func parseISO(_ s: String) -> Date? { nil }
func formatISO(_ d: Date) -> String { "" }
struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String }
struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }

// MARK: - Assertion & Timing Helpers
private var failures = 0
private func expect(_ cond: Bool, _ msg: String) {
    if !cond {
        failures += 1
        fputs("FAIL: \(msg)\n", stderr)
    }
}

private func benchMs(iterations: Int, _ body: () -> Void) -> Double {
    let clock = ContinuousClock()
    // Warmup
    let warmup = max(1, min(iterations / 10, 50))
    for _ in 0..<warmup { body() }
    let t0 = clock.now
    for _ in 0..<iterations { body() }
    let d = t0.duration(to: clock.now)
    return Double(d.components.seconds) * 1000.0 + Double(d.components.attoseconds) / 1e15
}

// MARK: - Legacy ("Before") Reference Implementations for Before/After Benchmarks

private func legacyAppendUInt16BE(_ out: inout Data, _ v: UInt16) {
    var be = v.bigEndian
    withUnsafeBytes(of: &be) { out.append(contentsOf: $0) }
}
private func legacyAppendUInt32BE(_ out: inout Data, _ v: UInt32) {
    var be = v.bigEndian
    withUnsafeBytes(of: &be) { out.append(contentsOf: $0) }
}
private func legacyAppendUInt64BE(_ out: inout Data, _ v: UInt64) {
    var be = v.bigEndian
    withUnsafeBytes(of: &be) { out.append(contentsOf: $0) }
}

private func legacyEncodeV2Packet(_ packet: DesktopV2Packet) -> Data {
    let h = packet.header
    var hdr = Data(capacity: DesktopV2Wire.headerSize)
    hdr.append(h.ver); hdr.append(h.msgType.rawValue); hdr.append(h.codec.rawValue); hdr.append(h.flags.rawValue)
    legacyAppendUInt16BE(&hdr, h.streamEpoch); legacyAppendUInt16BE(&hdr, 0)
    legacyAppendUInt64BE(&hdr, h.ptsUs); legacyAppendUInt32BE(&hdr, h.seq)
    legacyAppendUInt32BE(&hdr, UInt32(packet.payload.count))
    legacyAppendUInt16BE(&hdr, h.width); legacyAppendUInt16BE(&hdr, h.height)
    legacyAppendUInt16BE(&hdr, h.logicalW); legacyAppendUInt16BE(&hdr, h.logicalH)
    legacyAppendUInt16BE(&hdr, UInt16(bitPattern: h.logicalX)); legacyAppendUInt16BE(&hdr, UInt16(bitPattern: h.logicalY))
    var out = Data(capacity: DesktopV2Wire.headerSize + packet.payload.count)
    out.append(hdr)
    out.append(packet.payload)
    return out
}

private func legacyIsLoopbackURL(_ rawURL: String) -> Bool {
    guard let comps = URLComponents(string: rawURL.trimmingCharacters(in: .whitespacesAndNewlines)),
          let host = comps.host?.trimmingCharacters(in: .whitespacesAndNewlines).lowercased(),
          !host.isEmpty else { return false }
    let clean = host.trimmingCharacters(in: CharacterSet(charactersIn: "[]"))
    return clean == "localhost" || clean == "::1" || clean == "127.0.0.1" || clean.hasPrefix("127.")
}

private func legacyCursorParse(_ raw: String?) -> DesktopCursorShape {
    let clean = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    switch clean {
    case "pointer", "hand", "pointinghand", "pointing-hand": return .pointer
    case "text", "ibeam", "i-beam": return .text
    case "grab", "openhand", "open-hand": return .grab
    case "grabbing", "closedhand", "closed-hand": return .grabbing
    case "ew-resize", "col-resize", "resize-ew", "e-resize", "w-resize": return .ewResize
    case "ns-resize", "row-resize", "resize-ns", "n-resize", "s-resize": return .nsResize
    case "nesw-resize": return .neswResize
    case "nwse-resize": return .nwseResize
    case "move", "all-scroll": return .move
    case "crosshair": return .crosshair
    case "not-allowed", "no-drop", "forbidden": return .notAllowed
    case "wait": return .wait
    case "progress": return .progress
    case "none", "hidden": return .none
    default: return .default
    }
}

private func legacyEncodeBase64URL(_ data: Data) -> String {
    data.base64EncodedString()
        .replacingOccurrences(of: "+", with: "-")
        .replacingOccurrences(of: "/", with: "_")
        .replacingOccurrences(of: "=", with: "")
}

private func legacyDecodeBase64URL(_ raw: String) -> Data? {
    var s = raw
        .replacingOccurrences(of: "-", with: "+")
        .replacingOccurrences(of: "_", with: "/")
    let rem = s.count % 4
    if rem > 0 {
        s.append(String(repeating: "=", count: 4 - rem))
    }
    return Data(base64Encoded: s)
}

private let legacyQueryAllowedChars: CharacterSet = {
    var allowed = CharacterSet.alphanumerics
    allowed.insert(charactersIn: "-_.!~*'()")
    return allowed
}()
private func legacyEnc(_ s: String) -> String {
    s.addingPercentEncoding(withAllowedCharacters: legacyQueryAllowedChars) ?? s
}

private let fastQueryAllowedASCII: [Bool] = {
    var t = [Bool](repeating: false, count: 128)
    for b in UInt8(ascii: "0")...UInt8(ascii: "9") { t[Int(b)] = true }
    for b in UInt8(ascii: "A")...UInt8(ascii: "Z") { t[Int(b)] = true }
    for b in UInt8(ascii: "a")...UInt8(ascii: "z") { t[Int(b)] = true }
    for b in "-_.!~*'()".utf8 { t[Int(b)] = true }
    return t
}()
private let fastHexUpper: [UInt8] = Array("0123456789ABCDEF".utf8)
private func fastEnc(_ s: String) -> String {
    let utf8 = s.utf8
    var needsEncode = false
    for b in utf8 {
        if b >= 128 {
            return s.addingPercentEncoding(withAllowedCharacters: legacyQueryAllowedChars) ?? s
        }
        if !fastQueryAllowedASCII[Int(b)] { needsEncode = true }
    }
    if !needsEncode { return s }
    var out: [UInt8] = []
    out.reserveCapacity(utf8.count + 16)
    for b in utf8 {
        if fastQueryAllowedASCII[Int(b)] {
            out.append(b)
        } else {
            out.append(0x25)
            out.append(fastHexUpper[Int(b >> 4)])
            out.append(fastHexUpper[Int(b & 0x0F)])
        }
    }
    return String(decoding: out, as: UTF8.self)
}

@main
struct AppleClientPerfR15Tests {
    static func main() {
        var rows: [(name: String, beforeMs: Double, afterMs: Double)] = []

        // 1. DesktopV2Packet + DesktopV2AudioHeader single-buffer encoding
        do {
            let hdr = DesktopV2FrameHeader(
                ver: 2, msgType: .videoFrame, codec: .h264, flags: [.key],
                streamEpoch: 7, reserved: 0, ptsUs: 123_456_789, seq: 42,
                payloadLen: 4096, width: 1920, height: 1080,
                logicalW: 1920, logicalH: 1080, logicalX: -120, logicalY: 40
            )
            let payload = Data(repeating: 0xAB, count: 4096)
            let pkt = DesktopV2Packet(header: hdr, payload: payload)
            let legacy = legacyEncodeV2Packet(pkt)
            let fast = pkt.encode()
            expect(legacy == fast, "DesktopV2Packet.encode parity mismatch")
            let parsed = try? DesktopV2Packet.parse(fast)
            expect(parsed?.header.seq == 42 && parsed?.header.logicalX == -120 && parsed?.payload.count == 4096, "DesktopV2Packet round-trip failed")

            let audioHdr = DesktopV2AudioHeader(channels: 2, sampleRate: 48_000, ptsUs: 987_654)
            let pcm = Data(repeating: 0x11, count: 1920)
            let audioEncoded = audioHdr.encode(pcmPayload: pcm)
            let audioParsed = try? DesktopV2AudioHeader.parse(audioEncoded)
            expect(audioParsed?.header == audioHdr && audioParsed?.pcmPayload.count == 1920, "DesktopV2AudioHeader round-trip failed")

            var sink = 0
            let before = benchMs(iterations: 20_000) {
                let d = legacyEncodeV2Packet(pkt)
                sink &+= d.count
            }
            let after = benchMs(iterations: 20_000) {
                let d = pkt.encode()
                sink &+= d.count
            }
            expect(sink > 0, "sink")
            rows.append(("DesktopV2Packet.encode (4KB x20k)", before, after))
        }

        // 2. DesktopTargetResolver.isLoopbackURL zero-alloc UTF-8 fast path
        do {
            let urls = [
                "http://127.0.0.1:8080/api/desktop",
                "https://localhost:3000/ws",
                "http://LOCALHOST:9090",
                "http://[::1]:8080/path",
                "http://127.0.1.5:443",
                "https://hub.example.com:8443/api",
                "http://100.64.0.1:8080",
                "  http://user:pass@127.0.0.1:8080/x  ",
                "not-a-url",
                ""
            ]
            for u in urls {
                expect(
                    DesktopTargetResolver.isLoopbackURL(u) == legacyIsLoopbackURL(u),
                    "isLoopbackURL parity mismatch for '\(u)'"
                )
            }
            var sink = 0
            let before = benchMs(iterations: 25_000) {
                for u in urls { if legacyIsLoopbackURL(u) { sink &+= 1 } }
            }
            let after = benchMs(iterations: 25_000) {
                for u in urls { if DesktopTargetResolver.isLoopbackURL(u) { sink &+= 1 } }
            }
            expect(sink > 0, "sink")
            rows.append(("isLoopbackURL (10 URLs x25k)", before, after))
        }

        // 3. DesktopCursorShape.parse zero-alloc ASCII fast path
        do {
            let cursors: [String?] = [
                "pointer", "text", "grab", "grabbing", "ew-resize", "ns-resize",
                "move", "crosshair", "not-allowed", "default", "  POINTER ", "I-Beam", nil
            ]
            for c in cursors {
                expect(DesktopCursorShape.parse(c) == legacyCursorParse(c), "DesktopCursorShape.parse mismatch for \(String(describing: c))")
            }
            let hotCursors: [String?] = ["pointer", "text", "default", "ew-resize", "grab", "crosshair"]
            var sink = 0
            let before = benchMs(iterations: 50_000) {
                for c in hotCursors { if legacyCursorParse(c) != .default { sink &+= 1 } }
            }
            let after = benchMs(iterations: 50_000) {
                for c in hotCursors { if DesktopCursorShape.parse(c) != .default { sink &+= 1 } }
            }
            expect(sink > 0, "sink")
            rows.append(("DesktopCursorShape.parse (6x50k)", before, after))
        }

        // 4. AutoFillProviderCore single-pass Base64URL encode & decode
        do {
            let samples = [
                Data([0xFB, 0xFF, 0xBF, 0x3E, 0x3F, 0x00, 0x01, 0x02]),
                Data("host:mac-mini-01:virtual:display-2".utf8),
                Data((0..<128).map { UInt8($0) }),
                Data()
            ]
            for d in samples {
                let encLegacy = legacyEncodeBase64URL(d)
                let encFast = AutoFillProviderCore.encodeBase64URL(d)
                expect(encLegacy == encFast, "encodeBase64URL mismatch: \(encLegacy) vs \(encFast)")
                let decLegacy = legacyDecodeBase64URL(encFast)
                let decFast = AutoFillProviderCore.decodeBase64URL(encFast)
                expect(decLegacy == decFast && decFast == d, "decodeBase64URL round-trip mismatch")
            }
            let challenge = Data((0..<64).map { UInt8(($0 * 37) & 0xFF) })
            let encodedChallenge = AutoFillProviderCore.encodeBase64URL(challenge)
            var sink = 0
            let before = benchMs(iterations: 20_000) {
                let s = legacyEncodeBase64URL(challenge)
                let d = legacyDecodeBase64URL(encodedChallenge)
                sink &+= s.utf8.count + (d?.count ?? 0)
            }
            let after = benchMs(iterations: 20_000) {
                let s = AutoFillProviderCore.encodeBase64URL(challenge)
                let d = AutoFillProviderCore.decodeBase64URL(encodedChallenge)
                sink &+= s.utf8.count + (d?.count ?? 0)
            }
            expect(sink > 0, "sink")
            rows.append(("Base64URL encode+decode (x20k)", before, after))
        }

        // 5. URL query percent-encoder enc(_:) ASCII fast path
        do {
            let inputs = [
                "bot_01J9XK2M3P",
                "claude-code",
                "host:mac-mini:virtual:1",
                "/Users/zippy/my project/file name (1).swift",
                "a+b=c&d/e?f#g%20",
                "日本語パス/test" // i18n:allow-cjk
            ]
            for s in inputs {
                expect(fastEnc(s) == legacyEnc(s), "enc parity mismatch for '\(s)': \(fastEnc(s)) vs \(legacyEnc(s))")
            }
            let hotInputs = ["bot_01J9XK2M3P", "claude-code", "host:mac-mini:virtual:1", "task_998123", "/src/app/main.swift"]
            var sink = 0
            let before = benchMs(iterations: 40_000) {
                for s in hotInputs { sink &+= legacyEnc(s).utf8.count }
            }
            let after = benchMs(iterations: 40_000) {
                for s in hotInputs { sink &+= fastEnc(s).utf8.count }
            }
            expect(sink > 0, "sink")
            rows.append(("API.enc percent-encode (5x40k)", before, after))
        }

        // 6. Real-time AVAudioPCMBuffer pooling vs per-packet allocation
        do {
            let fmt = AVAudioFormat(commonFormat: .pcmFormatFloat32, sampleRate: 48_000, channels: 2, interleaved: false)!
            let frameCount: AVAudioFrameCount = 960 // 20ms @ 48kHz (50 Hz)
            var sink = 0
            let before = benchMs(iterations: 10_000) {
                if let buf = AVAudioPCMBuffer(pcmFormat: fmt, frameCapacity: frameCount) {
                    buf.frameLength = frameCount
                    sink &+= Int(buf.frameLength)
                }
            }
            var pool: [AVAudioPCMBuffer] = []
            let after = benchMs(iterations: 10_000) {
                let buf: AVAudioPCMBuffer
                if let idx = pool.lastIndex(where: { $0.frameCapacity >= frameCount }) {
                    buf = pool.remove(at: idx)
                } else {
                    buf = AVAudioPCMBuffer(pcmFormat: fmt, frameCapacity: frameCount)!
                }
                buf.frameLength = frameCount
                sink &+= Int(buf.frameLength)
                if pool.count < 8 { pool.append(buf) }
            }
            expect(sink > 0, "sink")
            rows.append(("AVAudioPCMBuffer pool (10k pkts)", before, after))
        }

        // 7. DesktopGridClient zero-copy JPEG slice vs full Data copy (128KB frame)
        do {
            var frame = Data(count: 7 + 131_072)
            frame[0] = 0x10; frame[1] = 0x02
            var sink = 0
            let before = benchMs(iterations: 10_000) {
                let payload = Data(frame[(frame.startIndex + 7)..<frame.endIndex])
                sink &+= payload.count
            }
            let after = benchMs(iterations: 10_000) {
                let payload = frame[(frame.startIndex + 7)..<frame.endIndex]
                sink &+= payload.count
            }
            expect(sink > 0, "sink")
            rows.append(("Grid JPEG zero-copy slice (128KB x10k)", before, after))
        }

        // 8. SharedJSONCodec pooled decode vs fresh JSONDecoder()
        do {
            struct SampleNode: Codable { var id: String; var name: String; var tier: String; var weight: Int }
            let jsonData = Data(#"{"id":"node-1","name":"Mac Mini","tier":"primary","weight":100}"#.utf8)
            var sink = 0
            let before = benchMs(iterations: 10_000) {
                let dec = JSONDecoder()
                if let n = try? dec.decode(SampleNode.self, from: jsonData) { sink &+= n.weight }
            }
            let after = benchMs(iterations: 10_000) {
                if let n = try? SharedJSONCodec.decode(SampleNode.self, from: jsonData) { sink &+= n.weight }
            }
            expect(sink > 0, "sink")
            rows.append(("SharedJSONCodec.decode (x10k)", before, after))
        }

        print("=== Apple Client Perf Round-15 Benchmarks ===")
        for r in rows {
            let speedup = r.afterMs > 0 ? (r.beforeMs / r.afterMs) : 0
            print(String(format: "%-40s | before: %7.2f ms | after: %7.2f ms | speedup: %6.2fx",
                         (r.name as NSString).utf8String!, r.beforeMs, r.afterMs, speedup))
        }
        if failures > 0 {
            fputs("FAILED with \(failures) assertion failure(s)\n", stderr)
            exit(1)
        }
        print("ALL ROUND-15 TESTS PASSED (0 failures)")
    }
}
