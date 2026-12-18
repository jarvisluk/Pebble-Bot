import AppKit
import Foundation
import Observation
import SwiftUI

// Compile & run standalone from repo root:
//   swiftc -O -parse-as-library \
//     apps/apple/Tests/AppleClientPerfR14Tests.swift \
//     apps/apple/Pebble/Models.swift \
//     apps/apple/Pebble/Store/StoreHelpers.swift \
//     apps/apple/Pebble/Store/IntranetLoopbackProxy.swift \
//     apps/apple/Pebble/Markdown/MarkdownInline.swift \
//     apps/apple/Pebble/Markdown/MarkdownMath.swift \
//     apps/apple/Pebble/Markdown/WorkspaceLinkResolver.swift \
//     -o /tmp/apple_perf_r14_tests && /tmp/apple_perf_r14_tests

// MARK: - Minimal stubs for standalone compilation with `swiftc -O`
typealias PlatformImage = NSImage
func fastEpochMs(_ s: String?) -> Int64? { guard let s else { return nil }; return parseFastRFC3339EpochMs(s) }
struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String }
struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }
let zhStrings: [String: String] = ["today": "今天", "yesterday": "昨天", "codeTag": "[代码]", "mdDetails": "详情", "mdImageFallback": "[图片]", "mdImageFallbackAlt": "[图片: {alt}]"] // i18n:allow-cjk
let enStrings: [String: String] = ["today": "Today", "yesterday": "Yesterday", "codeTag": "[code]", "mdDetails": "Details", "mdImageFallback": "[Image]", "mdImageFallbackAlt": "[Image: {alt}]"]

struct Palette {
    let dark: Bool = true
    let text: Color = .white
    let text2: Color = .gray
    let mute: Color = .secondary
    let accent: Color = .blue
    let accentBg: Color = .blue.opacity(0.2)
    let s1: Color = .gray.opacity(0.1)
    let s2: Color = .gray.opacity(0.2)
    let s3: Color = .gray.opacity(0.3)
    let warnBg: Color = .yellow.opacity(0.2)
}
private struct PaletteKey: EnvironmentKey { static let defaultValue = Palette() }
extension EnvironmentValues {
    var palette: Palette {
        get { self[PaletteKey.self] }
        set { self[PaletteKey.self] = newValue }
    }
}
enum AppFont {
    static let body: CGFloat = 14
    static let bodyMono: CGFloat = 13
    static let caption: CGFloat = 11
    static let secondary: CGFloat = 13
    enum Role { case hero, title, cardTitle, body, secondary, caption }
    static func font(_ role: Role, weight: Font.Weight = .regular, design: Font.Design = .default) -> Font { .system(size: body, weight: weight, design: design) }
    static func scaledPointSize(_ role: Role, for size: DynamicTypeSize) -> CGFloat { body }
}
struct MarkdownText {
    enum TableAlign: Equatable { case left, center, right }
    struct ListItem: Equatable {
        let marker: String; let task: Bool; let checked: Bool; let indent: Int; let text: String
    }
    enum Block: Equatable {
        case heading(level: Int, text: String)
        case para(String)
        case code(lang: String, body: String)
        case list(items: [ListItem])
        case quote(level: Int, text: String)
        case rule
        case table(headers: [String], aligns: [TableAlign], rows: [[String]])
        case math(String)
        case image(alt: String, url: String)
        case details(summary: String, isOpen: Bool, body: [Block])
        case footnote(id: String, text: String)
    }
}

// Minimal stubs for WorkspaceLinkResolver's ViewModifier (not exercised in unit tests)
struct IntranetServiceCandidate: Identifiable {
    let id: String
    let target: String
    let port: Int
    let deviceName: String
    let title: String?
}
struct IntranetPickPrompt {
    let port: Int
    let path: String
    let botId: String
    let candidates: [IntranetServiceCandidate]
}
@MainActor @Observable
final class HubStore {
    var pendingIntranetPick: IntranetPickPrompt? = nil
    struct StubBot { var workspace: String? }
    func bot(for id: String) -> StubBot? { nil }
    func t(_ key: String, _ params: [String: String] = [:]) -> String { key }
    func showToast(_ msg: String) {}
    func routeLoopbackLink(_ loopback: ParsedLoopbackLink, botId: String, taskId: String?, messageRole: String?, originHost: String?, router: Router) {}
}
@MainActor @Observable
final class Router {
    var selected: String? = nil
    func openStage(botId: String, tab: StageTab, replaceNew: Bool) {}
}
enum StageStateOps {
    static func fileTab(path: String) -> StageTab { StageTab(id: "", kind: .file, rawKind: "file", title: "") }
    static func filesTab(title: String, path: String) -> StageTab { StageTab(id: "", kind: .files, rawKind: "files", title: title) }
    static func browserTab(target: String, port: Int, deviceName: String, title: String?, path: String, botId: String, defaultTitle: String) -> StageTab { StageTab(id: "", kind: .browser, rawKind: "browser", title: defaultTitle) }
    static func basename(of path: String) -> String { path }
}
func copyToClipboard(_ s: String) {}
let hubWebSocketSession: URLSession = .shared
final class HubWebSocketTaskDelegate: NSObject, URLSessionWebSocketDelegate, @unchecked Sendable {
    init(onOpen: @escaping () -> Void, onClose: @escaping (URLSessionWebSocketTask.CloseCode, Data?) -> Void) {}
}

// MARK: - Assertion & Timing Helpers
private var failures = 0
private func expect(_ cond: Bool, _ msg: String) {
    if !cond {
        failures += 1
        fputs("FAIL: \(msg)\n", stderr)
    }
}

private func benchMs(iterations: Int, _ body: () -> Void) -> Double {
    let t0 = CFAbsoluteTimeGetCurrent()
    for _ in 0..<iterations { body() }
    return (CFAbsoluteTimeGetCurrent() - t0) * 1000.0
}

// MARK: - Baselines (Pre-Round-14 implementations for parity & timing comparison)

private func baselineHHMM(_ d: Date) -> String {
    let sec = Int64(floor(d.timeIntervalSince1970))
    let tzOff = TimeZone.current.secondsFromGMT(for: d)
    let localSec = sec + Int64(tzOff)
    let secOfDay = ((localSec % 86_400) + 86_400) % 86_400
    let hour = Int(secOfDay / 3600)
    let minute = Int((secOfDay % 3600) / 60)
    let m10 = minute / 10
    let m1 = minute % 10
    if L.lang == "en" {
        let h12 = hour % 12 == 0 ? 12 : hour % 12
        return hour < 12 ? "\(h12):\(m10)\(m1) AM" : "\(h12):\(m10)\(m1) PM"
    }
    return "\(hour / 10)\(hour % 10):\(m10)\(m1)"
}

private func baselineFormatShortTime(_ iso: String?) -> String {
    guard let d = parseISO(iso) else { return "" }
    let cal = Calendar.current
    if cal.isDateInToday(d) { return baselineHHMM(d) }
    if cal.isDateInYesterday(d) { return L.t("yesterday") }
    let c = cal.dateComponents([.month, .day], from: d)
    return "\(c.month ?? 0)/\(c.day ?? 0)"
}

private func baselineFormatStamp(_ iso: String?) -> String {
    guard let d = parseISO(iso) else { return "" }
    let cal = Calendar.current
    let t = baselineHHMM(d)
    if cal.isDateInToday(d) { return "\(L.t("today")) \(t)" }
    if cal.isDateInYesterday(d) { return "\(L.t("yesterday")) \(t)" }
    let c = cal.dateComponents([.month, .day], from: d)
    return L.lang == "en" ? "\(c.month ?? 0)/\(c.day ?? 0) \(t)" : "\(c.month ?? 0)月\(c.day ?? 0)日 \(t)" // i18n:allow-cjk
}

private func baselineFormatDurationMs(_ ms: Double?) -> String {
    guard let ms, ms > 0 else { return "" }
    let sec = ms / 1000.0
    if sec < 60 { return String(format: "%.1fs", sec) }
    var mins = Int(sec / 60.0)
    var rem = Int((sec.truncatingRemainder(dividingBy: 60.0)).rounded())
    if rem == 60 { mins += 1; rem = 0 }
    return "\(mins)m \(rem)s"
}

private func baselineFormatTokenSpeed(outputTokens: Int?, durationMs: Double?) -> String {
    guard let out = outputTokens, out > 0, let ms = durationMs, ms > 0 else { return "" }
    let tps = Double(out) / (ms / 1000.0)
    guard tps.isFinite, tps >= 0.1 else { return "" }
    return tps >= 100.0 ? String(format: "%.0f", tps.rounded()) : String(format: "%.1f", tps)
}

private func baselineFormatCostUSD4(_ v: Double) -> String {
    String(format: "$%.4f", v)
}

private func baselineRewriteHTTPHeaders(_ headerData: Data, localPort: Int, remotePort: Int) -> Data {
    guard let raw = String(data: headerData, encoding: .isoLatin1) else { return headerData }
    let lines = raw.components(separatedBy: "\r\n")
    guard lines.count >= 2 else { return headerData }
    let localA = "127.0.0.1:\(localPort)"
    let localB = "localhost:\(localPort)"
    let remoteHost = "localhost:\(remotePort)"
    var outLines: [String] = []
    outLines.reserveCapacity(lines.count)
    for (idx, line) in lines.enumerated() {
        if idx == 0 { outLines.append(line); continue }
        let lower = line.lowercased()
        if lower.hasPrefix("host:") || lower.hasPrefix("origin:") || lower.hasPrefix("referer:") {
            let replaced = line
                .replacingOccurrences(of: localA, with: remoteHost)
                .replacingOccurrences(of: localB, with: remoteHost)
            outLines.append(replaced)
        } else {
            outLines.append(line)
        }
    }
    let joined = outLines.joined(separator: "\r\n")
    return joined.data(using: .isoLatin1) ?? headerData
}

private let baselineTrailingPunct: Set<Character> = Set(".,;:!?。，；：！？、）】」』》\"'") // i18n:allow-cjk
private func baselineSplitTrailingPunct(_ url: String) -> (String, String) {
    var u = url
    var trailing = ""
    while let last = u.last {
        if baselineTrailingPunct.contains(last) {
            trailing = String(last) + trailing
            u.removeLast()
        } else if last == ")" {
            var opens = 0
            var closes = 0
            for b in u.utf8 {
                if b == 0x28 { opens &+= 1 }
                else if b == 0x29 { closes &+= 1 }
            }
            if closes > opens {
                trailing = ")" + trailing
                u.removeLast()
            } else {
                break
            }
        } else {
            break
        }
    }
    return (u, trailing)
}

private func baselineBotSlug(_ s: String) -> String {
    s.lowercased()
        .replacingOccurrences(of: "[^a-z0-9_-]+", with: "-", options: .regularExpression)
        .replacingOccurrences(of: "^-+|-+$", with: "", options: .regularExpression)
}

private func baselineIsValidBotId(_ s: String) -> Bool {
    s.range(of: "^[a-zA-Z0-9][a-zA-Z0-9_-]*$", options: .regularExpression) != nil
}

private func baselineStripNewlines(_ s: String) -> String {
    s.replacingOccurrences(of: "[\\r\\n]+", with: "", options: .regularExpression)
}

private func baselineOrderMessagesForDisplay(_ messages: [ChatMessage]) -> [ChatMessage] {
    var out: [ChatMessage] = []
    out.reserveCapacity(messages.count)
    for m in messages {
        out.append(m)
    }
    return out
}

// MARK: - Main Test Runner
@main
struct AppleClientPerfR14Tests {
    static func main() {
        var sink = 0

        // 1. Calendar-free formatShortTime & formatStamp
        do {
            let now = Date()
            let fmt = ISO8601DateFormatter()
            fmt.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
            let samples: [String] = [
                fmt.string(from: now),
                fmt.string(from: now.addingTimeInterval(-3600)),
                fmt.string(from: now.addingTimeInterval(-86_400)),
                "2026-01-01T00:00:00.000Z",
                "2026-02-28T23:59:59.000Z",
                "2024-02-29T12:34:56.000Z",
                "2026-07-04T15:20:00.000Z",
                "2025-12-31T23:59:59.000Z"
            ]
            for lang in ["en", "zh"] {
                L.lang = lang
                for iso in samples {
                    let bShort = baselineFormatShortTime(iso)
                    let oShort = formatShortTime(iso)
                    expect(bShort == oShort, "formatShortTime(\(lang), \(iso)) mismatch: '\(bShort)' vs '\(oShort)'")
                    let bStamp = baselineFormatStamp(iso)
                    let oStamp = formatStamp(iso)
                    expect(bStamp == oStamp, "formatStamp(\(lang), \(iso)) mismatch: '\(bStamp)' vs '\(oStamp)'")
                }
            }
            L.lang = "en"
            let bMs = benchMs(iterations: 4_000) {
                for iso in samples {
                    sink &+= baselineFormatShortTime(iso).utf8.count
                    sink &+= baselineFormatStamp(iso).utf8.count
                }
            }
            let oMs = benchMs(iterations: 4_000) {
                for iso in samples {
                    sink &+= formatShortTime(iso).utf8.count
                    sink &+= formatStamp(iso).utf8.count
                }
            }
            print(String(format: "[1] formatShortTime+formatStamp (32k pairs): before=%.2fms after=%.2fms speedup=%.2fx", bMs, oMs, bMs / max(0.001, oMs)))
        }

        // 2. Zero-String(format:) numeric formatters
        do {
            let durations: [Double] = [120, 999, 1500, 12345, 59940, 60000, 125400, 3661000]
            let tokenPairs: [(Int, Double)] = [(10, 500), (150, 2300), (1200, 8000), (5000, 12000), (42, 1000)]
            let costs: [Double] = [0.0001, 0.0042, 0.1234, 1.5, 12.9999, 0.00005]
            for d in durations {
                expect(baselineFormatDurationMs(d) == formatDurationMs(d), "formatDurationMs(\(d)) mismatch: '\(baselineFormatDurationMs(d))' vs '\(formatDurationMs(d))'")
            }
            for (tok, ms) in tokenPairs {
                expect(baselineFormatTokenSpeed(outputTokens: tok, durationMs: ms) == formatTokenSpeed(outputTokens: tok, durationMs: ms), "formatTokenSpeed(\(tok),\(ms)) mismatch")
            }
            expect(formatTokenSpeed(outputTokens: 250, durationMs: 10_000, generationDurationMs: 2_500) == "100", "formatTokenSpeed prefers generationDurationMs >= 100")
            expect(formatTokenSpeed(outputTokens: 250, durationMs: 10_000, generationDurationMs: 5_000) == "50.0", "formatTokenSpeed prefers generationDurationMs < 100")
            expect(formatTokenSpeed(outputTokens: 250, durationMs: 10_000, generationDurationMs: nil) == "25.0", "formatTokenSpeed falls back to durationMs when generationDurationMs is nil")
            expect(formatTokenSpeed(outputTokens: 250, durationMs: 10_000, generationDurationMs: 0) == "25.0", "formatTokenSpeed falls back to durationMs when generationDurationMs is 0")
            expect(formatTokenSpeed(outputTokens: 250, durationMs: 10_000, generationDurationMs: -100) == "25.0", "formatTokenSpeed falls back to durationMs when generationDurationMs is negative")
            expect(formatTokenSpeed(outputTokens: 1, durationMs: 1_000, generationDurationMs: 20_000) == "", "formatTokenSpeed hides < 0.1 tok/s with generationDurationMs")
            for c in costs {
                expect(baselineFormatCostUSD4(c) == formatCostUSD4(c), "formatCostUSD4(\(c)) mismatch: '\(baselineFormatCostUSD4(c))' vs '\(formatCostUSD4(c))'")
            }
            let bMs = benchMs(iterations: 20_000) {
                for d in durations { sink &+= baselineFormatDurationMs(d).utf8.count }
                for (tok, ms) in tokenPairs { sink &+= baselineFormatTokenSpeed(outputTokens: tok, durationMs: ms).utf8.count }
                for c in costs { sink &+= baselineFormatCostUSD4(c).utf8.count }
            }
            let oMs = benchMs(iterations: 20_000) {
                for d in durations { sink &+= formatDurationMs(d).utf8.count }
                for (tok, ms) in tokenPairs { sink &+= formatTokenSpeed(outputTokens: tok, durationMs: ms).utf8.count }
                for c in costs { sink &+= formatCostUSD4(c).utf8.count }
            }
            print(String(format: "[2] Fixed-point numeric formatters (380k calls): before=%.2fms after=%.2fms speedup=%.2fx", bMs, oMs, bMs / max(0.001, oMs)))
        }

        // 3. IntranetLoopbackProxy.rewriteHTTPRequestHeaders
        do {
            let req1 = Data("GET /api/v1/stream HTTP/1.1\r\nHost: 127.0.0.1:54321\r\nOrigin: http://localhost:54321\r\nReferer: http://127.0.0.1:54321/app/index.html\r\nUser-Agent: Pebble/1.0\r\nAccept: */*\r\nConnection: keep-alive\r\n\r\n".utf8)
            let req2 = Data("POST /rpc HTTP/1.1\r\nHost: example.com\r\nContent-Type: application/json\r\nContent-Length: 42\r\n\r\n".utf8)
            let req3 = Data("GET / HTTP/1.1\r\nhost: LOCALHOST:54321\r\nORIGIN: http://127.0.0.1:54321/a\r\n\r\n".utf8)
            let req4 = Data("SINGLE_LINE_NO_CRLF".utf8)
            for (idx, req) in [req1, req2, req3, req4].enumerated() {
                let b = baselineRewriteHTTPHeaders(req, localPort: 54321, remotePort: 3000)
                let o = IntranetLoopbackProxy.rewriteHTTPRequestHeaders(req, localPort: 54321, remotePort: 3000)
                expect(b == o, "rewriteHTTPRequestHeaders[\(idx)] mismatch:\n\(String(decoding: b, as: UTF8.self))\nvs\n\(String(decoding: o, as: UTF8.self))")
            }
            let bMs = benchMs(iterations: 20_000) {
                sink &+= baselineRewriteHTTPHeaders(req1, localPort: 54321, remotePort: 3000).count
                sink &+= baselineRewriteHTTPHeaders(req2, localPort: 54321, remotePort: 3000).count
            }
            let oMs = benchMs(iterations: 20_000) {
                sink &+= IntranetLoopbackProxy.rewriteHTTPRequestHeaders(req1, localPort: 54321, remotePort: 3000).count
                sink &+= IntranetLoopbackProxy.rewriteHTTPRequestHeaders(req2, localPort: 54321, remotePort: 3000).count
            }
            print(String(format: "[3] IntranetLoopbackProxy.rewriteHTTPRequestHeaders (40k reqs): before=%.2fms after=%.2fms speedup=%.2fx", bMs, oMs, bMs / max(0.001, oMs)))
        }

        // 4. MarkdownText.splitTrailingPunct
        do {
            let urls = [
                "https://example.com/docs/guide",
                "https://en.wikipedia.org/wiki/Swift_(programming_language))))!.,",
                "https://example.com/path/to/page?a=1&b=2).",
                "https://example.com/a(b(c)))).;:!?",
                "https://example.com/zh/page）。，" // i18n:allow-cjk
            ]
            for u in urls {
                let b = baselineSplitTrailingPunct(u)
                let o = MarkdownText.splitTrailingPunct(u)
                expect(b.0 == o.0 && b.1 == o.1, "splitTrailingPunct('\(u)') mismatch: \(b) vs \(o)")
            }
            let bMs = benchMs(iterations: 40_000) {
                for u in urls {
                    let r = baselineSplitTrailingPunct(u)
                    sink &+= r.0.utf8.count &+ r.1.utf8.count
                }
            }
            let oMs = benchMs(iterations: 40_000) {
                for u in urls {
                    let r = MarkdownText.splitTrailingPunct(u)
                    sink &+= r.0.utf8.count &+ r.1.utf8.count
                }
            }
            print(String(format: "[4] MarkdownText.splitTrailingPunct (200k urls): before=%.2fms after=%.2fms speedup=%.2fx", bMs, oMs, bMs / max(0.001, oMs)))
        }

        // 5. Zero-regex fastBotSlug, isValidBotId, fastStripNewlines
        do {
            let names = [
                "My Awesome Bot!",
                "  ---Research_Agent 2.0---  ",
                "a--b  c",
                "Hello 世界 Bot", // i18n:allow-cjk
                "already-clean_id123",
                "!!!"
            ]
            for s in names {
                let b = baselineBotSlug(s)
                let o = fastBotSlug(s)
                expect(b == o, "fastBotSlug('\(s)') mismatch: '\(b)' vs '\(o)'")
            }
            let ids = ["", "abc", "Bot_1-2", "-bad", "_bad", "bad space", "A0", "bad!id"]
            for id in ids {
                expect(baselineIsValidBotId(id) == isValidBotId(id), "isValidBotId('\(id)') mismatch")
            }
            let clips = [
                "https://pebble.app/invite/abc123",
                "https://pebble.app/invite/abc\r\n123\n456\r789",
                "\n\r\n"
            ]
            for c in clips {
                expect(baselineStripNewlines(c) == fastStripNewlines(c), "fastStripNewlines mismatch")
            }
            let bMs = benchMs(iterations: 10_000) {
                for s in names { sink &+= baselineBotSlug(s).utf8.count }
                for id in ids { sink &+= baselineIsValidBotId(id) ? 1 : 0 }
                for c in clips { sink &+= baselineStripNewlines(c).utf8.count }
            }
            let oMs = benchMs(iterations: 10_000) {
                for s in names { sink &+= fastBotSlug(s).utf8.count }
                for id in ids { sink &+= isValidBotId(id) ? 1 : 0 }
                for c in clips { sink &+= fastStripNewlines(c).utf8.count }
            }
            print(String(format: "[5] Zero-regex slug/botId/stripNewlines (170k ops): before=%.2fms after=%.2fms speedup=%.2fx", bMs, oMs, bMs / max(0.001, oMs)))
        }

        // 6. orderMessagesForDisplay zero-copy fast path
        do {
            let messages: [ChatMessage] = (0..<500).map { i in
                ChatMessage(id: "m\(i)", role: i % 2 == 0 ? "user" : "assistant", text: "Message body \(i)", createdAt: "2026-04-01T10:00:00Z")
            }
            let ordered = orderMessagesForDisplay(messages)
            expect(ordered.count == messages.count && ordered.first?.id == "m0" && ordered.last?.id == "m499", "orderMessagesForDisplay no-agent_reply parity")
            // Also verify ordering when agent_reply IS present
            let withAgentReply: [ChatMessage] = [
                ChatMessage(id: "u1", sessionId: "s1", turn: 1, role: "user", text: "hi", createdAt: "2026-04-01T10:00:00Z"),
                ChatMessage(id: "a1", sessionId: "s1", turn: 1, role: "assistant", text: "reply", createdAt: "2026-04-01T10:00:01Z"),
                ChatMessage(id: "ar1", sessionId: "s1", turn: 1, role: "agent_reply", text: "internal", createdAt: "2026-04-01T10:00:02Z")
            ]
            let reordered = orderMessagesForDisplay(withAgentReply)
            expect(reordered.map(\.id) == ["u1", "ar1", "a1"], "orderMessagesForDisplay with agent_reply parity: \(reordered.map(\.id))")
            let bMs = benchMs(iterations: 5_000) {
                sink &+= baselineOrderMessagesForDisplay(messages).count
            }
            let oMs = benchMs(iterations: 5_000) {
                sink &+= orderMessagesForDisplay(messages).count
            }
            print(String(format: "[6] orderMessagesForDisplay 500-msg fast path (5k calls): before=%.2fms after=%.2fms speedup=%.2fx", bMs, oMs, bMs / max(0.001, oMs)))
        }

        // 7. WorkspaceLinkResolver fast paths
        do {
            let r1 = WorkspaceLinkResolver.parseLinkTarget("  FILE:///Users/me/ws/src/main.swift \"Main\" ")
            expect(r1 == "FILE:///Users/me/ws/src/main.swift", "parseLinkTarget file:// parity: '\(r1)'")
            let r2 = WorkspaceLinkResolver.resolve("src/./components/../app.swift", botId: "b1", botWorkspace: "/Users/me/ws")
            expect(r2 == .file("src/app.swift"), "resolve relative path parity: \(String(describing: r2))")
            let r3 = WorkspaceLinkResolver.resolve("FILE:///Users/me/ws/docs/readme.md", botId: "b1", botWorkspace: "/Users/me/ws")
            expect(r3 == .file("docs/readme.md"), "resolve FILE:// workspace path parity: \(String(describing: r3))")
            let r4 = WorkspaceLinkResolver.resolve("file:///C:/Users/me/workspaces/b1/notes.txt", botId: "b1", botWorkspace: nil)
            expect(r4 == .file("notes.txt"), "resolve Windows drive file:// parity: \(String(describing: r4))")
            let oMs = benchMs(iterations: 10_000) {
                if case .file(let p) = WorkspaceLinkResolver.resolve("src/components/App.swift", botId: "b1", botWorkspace: "/Users/me/ws") {
                    sink &+= p.utf8.count
                }
                if case .file(let p) = WorkspaceLinkResolver.resolve("file:///Users/me/ws/docs/readme.md", botId: "b1", botWorkspace: "/Users/me/ws") {
                    sink &+= p.utf8.count
                }
            }
            print(String(format: "[7] WorkspaceLinkResolver.resolve (20k calls): after=%.2fms", oMs))
        }

        if failures > 0 {
            fputs("FAILED with \(failures) error(s)\n", stderr)
            exit(1)
        }
        print("ALL R14 APPLE PERF PARITY TESTS PASSED (sink=\(sink))")
    }
}
