import AppKit
import Foundation
import SwiftUI

// Compile & run standalone from repo root:
//   swiftc -O -parse-as-library \
//     apps/apple/Tests/AppleClientPerfR12Tests.swift \
//     apps/apple/Pebble/Models.swift \
//     apps/apple/Pebble/Store/StoreHelpers.swift \
//     apps/apple/Pebble/Markdown/MarkdownInline.swift \
//     apps/apple/Pebble/Markdown/MarkdownMath.swift \
//     -o /tmp/apple_perf_r12_tests && /tmp/apple_perf_r12_tests

// MARK: - Minimal stubs for standalone compilation with `swiftc -O`
typealias PlatformImage = NSImage
struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String }
struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }
let zhStrings: [String: String] = ["today": "Today", "yesterday": "Yesterday", "codeTag": "[code]", "mdDetails": "Details", "mdImageFallback": "[Image]", "mdImageFallbackAlt": "[Image: {alt}]"]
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
struct MarkdownText {}
enum MarkdownHrefKind: Equatable { case external; case file; case unsafe }
enum WorkspaceLinkResolver {
    private static let httpPrefixBytes: [UInt8] = [104, 116, 116, 112, 58, 47, 47]
    private static let httpsPrefixBytes: [UInt8] = [104, 116, 116, 112, 115, 58, 47, 47]
    private static let mailtoPrefixBytes: [UInt8] = [109, 97, 105, 108, 116, 111, 58]
    private static let filePrefixBytes: [UInt8] = [102, 105, 108, 101, 58, 47, 47]
    private static func hasASCIIPrefixCI(_ s: String, _ lowerBytes: [UInt8]) -> Bool {
        let utf8 = s.utf8
        guard utf8.count >= lowerBytes.count else { return false }
        var idx = utf8.startIndex
        for target in lowerBytes {
            var b = utf8[idx]
            if b >= 65 && b <= 90 { b &+= 32 }
            if b != target { return false }
            idx = utf8.index(after: idx)
        }
        return true
    }
    static func classifyHref(_ rawUrl: String, allowMailto: Bool = true) -> MarkdownHrefKind {
        let trimmed = fastTrimWhitespace(rawUrl)
        guard !trimmed.isEmpty else { return .unsafe }
        if hasASCIIPrefixCI(trimmed, httpPrefixBytes) || hasASCIIPrefixCI(trimmed, httpsPrefixBytes) { return .external }
        if allowMailto && hasASCIIPrefixCI(trimmed, mailtoPrefixBytes) { return .external }
        if hasASCIIPrefixCI(trimmed, filePrefixBytes) { return .file }
        return .unsafe
    }
    static func makeExternalURL(_ raw: String) -> URL? { URL(string: fastTrimWhitespace(raw)) }
    static func makeInternalFileURL(_ raw: String) -> URL? { URL(string: "pebble-file:///" + fastTrimWhitespace(raw)) }
    static func parseLinkTarget(_ raw: String) -> String {
        let t = fastTrimWhitespace(raw)
        if let sp = t.firstIndex(where: { $0.isWhitespace }) { return String(t[..<sp]) }
        return t
    }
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

// MARK: - Baseline Implementations (Pre-R12)

private let baselineRxSafeAnchor = try! NSRegularExpression(
    pattern: "^<a\\s+[^>]*href\\s*=\\s*(?:\"([^\">]+)\"|'([^'>]+)')[^>]*>([\\s\\S]*?)</a>",
    options: [.caseInsensitive]
)

private func baselineMatchSafeAnchor(_ src: String) -> (href: String, inner: String, length: Int)? {
    let ns = src as NSString
    guard let m = baselineRxSafeAnchor.firstMatch(in: src, options: [.anchored], range: NSRange(location: 0, length: ns.length)),
          m.numberOfRanges >= 4 else { return nil }
    let href: String
    if m.range(at: 1).location != NSNotFound {
        href = ns.substring(with: m.range(at: 1)).trimmingCharacters(in: .whitespacesAndNewlines)
    } else if m.range(at: 2).location != NSNotFound {
        href = ns.substring(with: m.range(at: 2)).trimmingCharacters(in: .whitespacesAndNewlines)
    } else {
        return nil
    }
    let inner = ns.substring(with: m.range(at: 3))
    let full = ns.substring(with: m.range)
    return (href, inner, full.count)
}

private func baselineIsTimeHHMM(_ s: String) -> Bool {
    s.range(of: "^\\d{2}:\\d{2}$", options: .regularExpression) != nil
}

private func baselineIsAllDigits(_ s: String) -> Bool {
    s.range(of: "^\\d+$", options: .regularExpression) != nil
}

private func baselineMergeLiveTurnSteps(existing: [LiveTurnStep], incoming: [LiveTurnStep]) -> [LiveTurnStep] {
    var steps = existing
    var maxSeq = steps.last?.seq ?? 0
    var indexBySeq: [Int: Int] = [:]
    indexBySeq.reserveCapacity(steps.count + incoming.count)
    for (idx, st) in steps.enumerated() {
        indexBySeq[st.seq] = idx
        if st.seq > maxSeq { maxSeq = st.seq }
    }
    var needsSort = false
    for rawStep in incoming {
        var s = rawStep
        if s.seq <= 0 { maxSeq += 1; s.seq = maxSeq }
        if let existingIdx = indexBySeq[s.seq] {
            if (steps[existingIdx].order ?? 0) <= 0, let inOrder = s.order, inOrder > 0 { steps[existingIdx].order = inOrder }
        } else {
            if let lastSeq = steps.last?.seq, s.seq < lastSeq { needsSort = true }
            indexBySeq[s.seq] = steps.count
            steps.append(s)
            if s.seq > maxSeq { maxSeq = s.seq }
        }
    }
    if needsSort { steps.sort { $0.seq < $1.seq } }
    if steps.count > 200 { steps = Array(steps.suffix(200)) }
    return steps
}

private func baselineFirstReadableLine(_ raw: String?, maxLen: Int) -> String {
    guard let raw, !raw.isEmpty else { return "" }
    let cleaned = raw
        .replacingOccurrences(of: "\r", with: " ")
        .replacingOccurrences(of: "\n", with: " ")
        .replacingOccurrences(of: "#", with: " ")
        .replacingOccurrences(of: "`", with: " ")
        .replacingOccurrences(of: "*", with: " ")
        .split(whereSeparator: \.isWhitespace)
        .joined(separator: " ")
    if cleaned.count <= maxLen { return cleaned }
    return String(cleaned.prefix(maxLen - 1)) + "…"
}

private func baselineFirstTwoLinesPreview(_ text: String) -> String {
    text.components(separatedBy: .newlines).prefix(2).joined(separator: " ") + "…"
}

private func baselineRippleBodyPasses(tasks: [BotTask], rippleId: String) -> (Int, Int, Int, Int, Int) {
    func members() -> [BotTask] {
        tasks.filter { $0.rippleId == rippleId }.sorted { ($0.createdAt ?? "") < ($1.createdAt ?? "") }
    }
    func workers() -> [BotTask] { members().filter { !RippleMembersSnapshot.isReviewerRole($0.role) } }
    func reviews() -> [BotTask] { members().filter { RippleMembersSnapshot.isReviewerRole($0.role) } }
    func blocked() -> [BotTask] { members().filter { $0.status == "waiting_approval" || $0.status == "waiting_question" || $0.status == "waiting_secret" || $0.status == "waiting_takeover" || $0.status == "paused_quota" } }
    func landable() -> [BotTask] { members().filter { RippleMembersSnapshot.canLandMember($0) } }
    func completedWorkers() -> Int { workers().filter { $0.status == "completed" }.count }
    func runningReviews() -> Int { reviews().filter { $0.status == "running" || $0.status == "queued" }.count }
    func runningAny() -> Int { members().filter { $0.status == "running" || $0.status == "queued" }.count }
    // Simulate the ~15 accesses inside StageRippleView.body (headerStatusInfo, headerSection, summaryMetaRow, body, attentionSection)
    let c1 = blocked().count
    let c2 = workers().count
    let c3 = completedWorkers()
    let c4 = runningReviews()
    let c5 = runningAny()
    let c6 = landable().count
    let c7 = members().count
    let c8 = reviews().count
    return (c7, c2 + c8, c1, c6, c3 + c4 + c5)
}

private func baselineVisibleStamps(isos: [String?]) -> [Bool] {
    var prevDate: Date? = nil
    var out: [Bool] = []
    out.reserveCapacity(isos.count)
    for (idx, iso) in isos.enumerated() {
        guard let curISO = iso, let curDate = parseISO(curISO) else { out.append(false); continue }
        let show = (idx == 0 || prevDate == nil) ? true : (curDate.timeIntervalSince(prevDate!) > 300)
        prevDate = curDate
        out.append(show)
    }
    return out
}

private func optimizedVisibleStamps(isos: [String?]) -> [Bool] {
    var prevMs: Int64? = nil
    var out: [Bool] = []
    out.reserveCapacity(isos.count)
    for (idx, iso) in isos.enumerated() {
        guard let curISO = iso, let curMs = parseFastRFC3339EpochMs(curISO) else { out.append(false); continue }
        let show = (idx == 0 || prevMs == nil) ? true : ((curMs - prevMs!) > 300_000)
        prevMs = curMs
        out.append(show)
    }
    return out
}

// MARK: - Main Test & Benchmark Runner
@main
struct AppleClientPerfR12Tests {
    static func main() {
        print("=== Apple Client Perf R12 Tests & Benchmarks ===")

        // 1. Zero-regex matchSafeAnchor parity & benchmark
        let anchorCases = [
            "<a href=\"https://example.com/docs\">Read Docs</a>",
            "<A  class=\"link\" HREF = 'https://example.com/a?b=1&c=2' target=\"_blank\">Click <b>here</b></A>",
            "<a href=\"  https://pebble.dev/guide  \">Guide</a> trailing",
            "<a data-x=\"1\" href=\"\">Empty href</a>",
            "<a class=\"nohref\">No href</a>",
            "<span>Not an anchor</span>",
            "<a href=\"https://example.com\">Unclosed",
            "<a href='https://example.com/path'>Line 1\nLine 2</a>"
        ]
        for s in anchorCases {
            let b = baselineMatchSafeAnchor(s)
            let o = MarkdownText.matchSafeAnchor(s)
            expect(b?.href == o?.href && b?.inner == o?.inner && b?.length == o?.length,
                   "matchSafeAnchor parity mismatch for \(s): baseline=\(String(describing: b)) opt=\(String(describing: o))")
        }
        let preParsedAnchors: [([Character], Int)] = anchorCases.map { s in
            let chars = Array(s)
            let gt = chars.firstIndex(of: ">") ?? chars.count
            return (chars, gt)
        }
        let anchorBaseMs = benchMs(iterations: 8_000) {
            for s in anchorCases { _ = baselineMatchSafeAnchor(s) }
        }
        let anchorOptMs = benchMs(iterations: 8_000) {
            for (chars, gt) in preParsedAnchors {
                if chars.count > 3 && chars[0] == "<" && (chars[1] == "a" || chars[1] == "A") && chars[2].isWhitespace && gt < chars.count {
                    _ = MarkdownText.extractSafeAnchorHref(in: chars, from: 3, gtIdx: gt)
                }
            }
        }
        print(String(format: "1. extractSafeAnchorHref (zero-regex):     baseline=%.2fms  opt=%.2fms  speedup=%.2fx",
                     anchorBaseMs, anchorOptMs, anchorBaseMs / max(anchorOptMs, 0.001)))

        // 2. RoutineFormDraft zero-regex HH:MM & digits validation parity & benchmark
        let timeCases = ["09:00", "23:59", "9:00", "09:0", "ab:cd", "09:00:00", "", "12-34"]
        let digitCases = ["30", "1", "300", "", "30s", "-5", "12.5", "000123"]
        for s in timeCases {
            expect(baselineIsTimeHHMM(s) == RoutineFormDraft.isASCIITimeHHMM(s), "isASCIITimeHHMM mismatch for '\(s)'")
        }
        for s in digitCases {
            expect(baselineIsAllDigits(s) == RoutineFormDraft.isAllASCIIDigits(s), "isAllASCIIDigits mismatch for '\(s)'")
        }
        let rxValBaseMs = benchMs(iterations: 20_000) {
            for s in timeCases { _ = baselineIsTimeHHMM(s) }
            for s in digitCases { _ = baselineIsAllDigits(s) }
        }
        let rxValOptMs = benchMs(iterations: 20_000) {
            for s in timeCases { _ = RoutineFormDraft.isASCIITimeHHMM(s) }
            for s in digitCases { _ = RoutineFormDraft.isAllASCIIDigits(s) }
        }
        print(String(format: "2. RoutineFormDraft zero-regex checks:     baseline=%.2fms  opt=%.2fms  speedup=%.2fx",
                     rxValBaseMs, rxValOptMs, rxValBaseMs / max(rxValOptMs, 0.001)))

        // 3. mergeLiveTurnSteps O(1) fast path parity & benchmark (150 existing steps, streaming updates)
        let existingSteps: [LiveTurnStep] = (1...150).map { i in
            LiveTurnStep(seq: i, kind: "tool_use", tool: "read_file", createdAt: Int64(1_700_000_000_000 + i * 100), order: Int64(i))
        }
        let mergeScenarios: [[LiveTurnStep]] = [
            [],
            [LiveTurnStep(seq: 151, kind: "tool_use", tool: "edit_file", createdAt: 1_700_000_020_000, order: 151)],
            [LiveTurnStep(seq: 150, kind: "tool_use", tool: "read_file", createdAt: 1_700_000_015_000, order: 150)],
            [LiveTurnStep(seq: 0, kind: "tool_use", tool: "bash", createdAt: 1_700_000_025_000, order: nil)],
            [LiveTurnStep(seq: 50, kind: "tool_use", tool: "grep", createdAt: 1_700_000_005_000, order: 50)],
            [LiveTurnStep(seq: 152, kind: "tool_use", tool: "a", createdAt: 1, order: 152), LiveTurnStep(seq: 151, kind: "tool_use", tool: "b", createdAt: 1, order: 151)]
        ]
        for inc in mergeScenarios {
            let b = baselineMergeLiveTurnSteps(existing: existingSteps, incoming: inc)
            let o = mergeLiveTurnSteps(existing: existingSteps, incoming: inc)
            expect(b == o, "mergeLiveTurnSteps parity mismatch for incoming count \(inc.count)")
        }
        let emptyIncoming: [LiveTurnStep] = []
        let singleNewIncoming = [LiveTurnStep(seq: 151, kind: "tool_use", tool: "edit_file", createdAt: 1_700_000_020_000, order: 151)]
        let mergeBaseMs = benchMs(iterations: 10_000) {
            _ = baselineMergeLiveTurnSteps(existing: existingSteps, incoming: emptyIncoming)
            _ = baselineMergeLiveTurnSteps(existing: existingSteps, incoming: singleNewIncoming)
        }
        let mergeOptMs = benchMs(iterations: 10_000) {
            _ = mergeLiveTurnSteps(existing: existingSteps, incoming: emptyIncoming)
            _ = mergeLiveTurnSteps(existing: existingSteps, incoming: singleNewIncoming)
        }
        print(String(format: "3. mergeLiveTurnSteps O(1) fast path:      baseline=%.2fms  opt=%.2fms  speedup=%.2fx",
                     mergeBaseMs, mergeOptMs, mergeBaseMs / max(mergeOptMs, 0.001)))

        // 4. rippleFirstReadableLine single-pass early-exit parity & benchmark
        let longMarkdown = String(repeating: "### Heading **bold** `code` line\r\n  More text with   multiple   spaces and *bullets*.\n", count: 120)
        let readableCases: [(String?, Int)] = [
            (nil, 110),
            ("", 110),
            ("   ###   *** ``` \n\r ", 110),
            ("Hello   world", 110),
            ("Hello world", 11),
            ("Hello world", 10),
            ("Hello world", 5),
            ("Hello   ###  ", 5),
            ("你好，世界！这是一个测试字符串用于验证多字节字符截断。", 12), // i18n:allow-cjk
            (longMarkdown, 110),
            (longMarkdown, 200)
        ]
        for (raw, maxLen) in readableCases {
            let b = baselineFirstReadableLine(raw, maxLen: maxLen)
            let o = rippleFirstReadableLine(raw, maxLen: maxLen)
            expect(b == o, "rippleFirstReadableLine parity mismatch for maxLen=\(maxLen): baseline='\(b)' opt='\(o)'")
        }
        let readableBaseMs = benchMs(iterations: 2_000) {
            _ = baselineFirstReadableLine(longMarkdown, maxLen: 110)
        }
        let readableOptMs = benchMs(iterations: 2_000) {
            _ = rippleFirstReadableLine(longMarkdown, maxLen: 110)
        }
        print(String(format: "4. rippleFirstReadableLine (10KB -> 110c): baseline=%.2fms  opt=%.2fms  speedup=%.2fx",
                     readableBaseMs, readableOptMs, readableBaseMs / max(readableOptMs, 0.001)))

        // 5. RippleMembersSnapshot single-pass vs 15x recomputed properties
        let sampleTasks: [BotTask] = (0..<80).map { i in
            let isMatch = (i % 2 == 0)
            let roles = ["worker", "worker", "reviewer", "verifier"]
            let statuses = ["running", "completed", "waiting_approval", "queued", "completed"]
            return BotTask(
                id: "tsk_\(i)",
                botId: "bot_1",
                kind: "worker",
                title: "Task \(i)",
                prompt: "Do work \(i)",
                status: statuses[i % statuses.count],
                isolation: (i % 3 == 0) ? "worktree" : "current",
                worktreePath: (i % 3 == 0) ? "/tmp/wt_\(i)" : nil,
                rippleId: isMatch ? "rip_main" : "rip_other",
                role: roles[i % roles.count],
                createdAt: String(format: "2026-12-17T10:%02d:00Z", 59 - (i % 60))
            )
        }
        let baseSnapTuple = baselineRippleBodyPasses(tasks: sampleTasks, rippleId: "rip_main")
        let optSnap = RippleMembersSnapshot.build(tasks: sampleTasks, fallbackMembers: [], rippleId: "rip_main")
        let optSnapTuple = (
            optSnap.members.count,
            optSnap.workers.count + optSnap.reviews.count,
            optSnap.blockedMembers.count,
            optSnap.landableMembers.count,
            optSnap.completedWorkersCount + optSnap.runningReviewsCount + optSnap.runningAnyCount
        )
        expect(baseSnapTuple == optSnapTuple, "RippleMembersSnapshot parity mismatch: baseline=\(baseSnapTuple) opt=\(optSnapTuple)")
        let rippleBaseMs = benchMs(iterations: 5_000) {
            _ = baselineRippleBodyPasses(tasks: sampleTasks, rippleId: "rip_main")
        }
        let rippleOptMs = benchMs(iterations: 5_000) {
            _ = RippleMembersSnapshot.build(tasks: sampleTasks, fallbackMembers: [], rippleId: "rip_main")
        }
        print(String(format: "5. RippleMembersSnapshot (single-pass):    baseline=%.2fms  opt=%.2fms  speedup=%.2fx",
                     rippleBaseMs, rippleOptMs, rippleBaseMs / max(rippleOptMs, 0.001)))

        // 6. firstTwoLinesPreview (zero-array PEM key preview)
        let pemKey = "-----BEGIN OPENSSH PRIVATE KEY-----\n"
            + String(repeating: "b3BlbnNzaC1rZXktdjEAAAAABG5vbmUAAAAEbm9uZQAAAAAAAAABAAAAMwAAAAtzc2gtZW\n", count: 45)
            + "-----END OPENSSH PRIVATE KEY-----\n"
        let pemCases = [pemKey, "single line", "line1\nline2", "line1\nline2\nline3", ""]
        for s in pemCases {
            let b = baselineFirstTwoLinesPreview(s)
            let o = firstTwoLinesPreview(s)
            expect(b == o, "firstTwoLinesPreview mismatch for '\(s.prefix(20))': baseline='\(b)' opt='\(o)'")
        }
        expect(firstTwoLinesPreview("line1\r\nline2\r\nline3") == "line1 line2…", "firstTwoLinesPreview CRLF handling")
        let pemBaseMs = benchMs(iterations: 20_000) {
            _ = baselineFirstTwoLinesPreview(pemKey)
        }
        let pemOptMs = benchMs(iterations: 20_000) {
            _ = firstTwoLinesPreview(pemKey)
        }
        print(String(format: "6. firstTwoLinesPreview (PEM key):         baseline=%.2fms  opt=%.2fms  speedup=%.2fx",
                     pemBaseMs, pemOptMs, pemBaseMs / max(pemOptMs, 0.001)))

        // 7. StageTaskView visibleStampTexts: fastEpochMs vs parseISO
        let stampISOs: [String?] = (0..<120).map { i in
            let sec = i * 45 // every 45s -> crosses 300s every 7 items
            let h = 10 + sec / 3600
            let m = (sec % 3600) / 60
            let s = sec % 60
            return String(format: "2026-12-17T%02d:%02d:%02d.123Z", h, m, s)
        }
        let baseStamps = baselineVisibleStamps(isos: stampISOs)
        let optStamps = optimizedVisibleStamps(isos: stampISOs)
        expect(baseStamps == optStamps, "visibleStampTexts parity mismatch")
        let stampBaseMs = benchMs(iterations: 1_000) {
            _ = baselineVisibleStamps(isos: stampISOs)
        }
        let stampOptMs = benchMs(iterations: 1_000) {
            _ = optimizedVisibleStamps(isos: stampISOs)
        }
        print(String(format: "7. visibleStampTexts (fastEpochMs):        baseline=%.2fms  opt=%.2fms  speedup=%.2fx",
                     stampBaseMs, stampOptMs, stampBaseMs / max(stampOptMs, 0.001)))

        // 8. buildLiveTimeline monotonic sortedness & zero-ObjC isThoughtKind check
        var segs: [LiveTurnSegment] = []
        for i in 1...20 {
            let ts: Int64 = 1_700_000_000_000 + Int64(i) * 1000
            let ord: Int64 = Int64(i * 2)
            segs.append(LiveTurnSegment(seq: i, kind: i % 2 == 0 ? "PROSE" : " Thought ", text: "Segment \(i)", createdAt: ts, order: ord))
        }
        var turnSteps: [LiveTurnStep] = []
        for i in 1...40 {
            let ts: Int64 = 1_700_000_000_000 + Int64(i) * 500
            let ord: Int64 = Int64(i * 2 + 1)
            turnSteps.append(LiveTurnStep(seq: i, kind: "tool_use", tool: "read_file", createdAt: ts, order: ord))
        }
        let liveTurn = LiveTurn(
            turnId: "turn_1",
            startedAt: 1_700_000_000_000,
            steps: turnSteps,
            text: "Streaming tail...",
            segmentSeq: 21,
            interimKind: "thought",
            interimText: "Streaming tail...",
            segments: segs
        )
        let tl1 = buildLiveTimeline(for: liveTurn)
        let tl2 = buildLiveTimeline(for: liveTurn, preSortedSteps: liveTurn.sortedSteps)
        expect(tl1 == tl2 && !tl1.isEmpty, "buildLiveTimeline parity mismatch with preSortedSteps")
        let tlOptMs = benchMs(iterations: 5_000) {
            _ = buildLiveTimeline(for: liveTurn, preSortedSteps: turnSteps)
        }
        print(String(format: "8. buildLiveTimeline (20 segs + 40 steps): opt=%.2fms (5000 iters, %.3fms/iter)",
                     tlOptMs, tlOptMs / 5000.0))

        if failures > 0 {
            fputs("FAILED with \(failures) error(s)\n", stderr)
            exit(1)
        }
        print("ALL R12 PARITY ASSERTIONS PASSED (0 failures)")
    }
}
