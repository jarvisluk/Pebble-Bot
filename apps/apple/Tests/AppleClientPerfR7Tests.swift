import AppKit
import Foundation
import SwiftUI

// MARK: - Minimal stubs for standalone compilation with `swiftc -O`
struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String }
struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }
let zhStrings: [String: String] = ["today": "今天", "yesterday": "昨天", "codeTag": "[代码]"]
let enStrings: [String: String] = ["today": "Today", "yesterday": "Yesterday", "codeTag": "[code]"]
typealias PlatformImage = NSImage
func platformColorToHex(_ c: Color) -> String? { nil }
func pebbleHash(_ s: String) -> UInt32 {
    var h: UInt32 = 2166136261
    for b in s.utf8 { h = (h ^ UInt32(b)) &* 16777619 }
    return h
}

// MARK: - Test Harness
private var passedAssertions = 0
private var failedAssertions = 0

private func check(_ cond: @autoclosure () -> Bool, _ msg: String, file: StaticString = #file, line: UInt = #line) {
    if cond() {
        passedAssertions += 1
    } else {
        failedAssertions += 1
        fputs("FAIL [\(file):\(line)]: \(msg)\n", stderr)
    }
}

private func checkEqual<T: Equatable>(_ a: T, _ b: T, _ msg: String, file: StaticString = #file, line: UInt = #line) {
    if a == b {
        passedAssertions += 1
    } else {
        failedAssertions += 1
        fputs("FAIL [\(file):\(line)]: \(msg)\n  got:      \(a)\n  expected: \(b)\n", stderr)
    }
}

private func measureMs(_ iterations: Int, _ body: () -> Void) -> Double {
    let start = DispatchTime.now().uptimeNanoseconds
    for _ in 0..<iterations { body() }
    let end = DispatchTime.now().uptimeNanoseconds
    return Double(end - start) / 1_000_000.0
}

// MARK: - Pre-R7 Legacy Baselines
private func legacyParseSSEByteByByte(_ streamData: Data, onFrame: (_ event: String, _ eventId: String, _ data: Data, _ hasData: Bool) -> Void) {
    var buf: [UInt8] = []
    var event = "message"
    var eventId = ""
    var dataLines: [String] = []
    for byte in streamData {
        if byte != 10 {
            buf.append(byte)
            continue
        }
        var line = String(decoding: buf, as: UTF8.self)
        buf.removeAll(keepingCapacity: true)
        if line.hasSuffix("\r") { line.removeLast() }
        if line.isEmpty {
            if event == "ready" {
                onFrame(event, eventId, Data(), false)
            } else if !dataLines.isEmpty {
                let rawData = Data(dataLines.joined(separator: "\n").utf8)
                onFrame(event, eventId, rawData, true)
            }
            event = "message"
            eventId = ""
            dataLines = []
        } else if line.hasPrefix(":") {
            continue
        } else if line.hasPrefix("id:") {
            let rawId = line.dropFirst(3).trimmingCharacters(in: .whitespaces)
            if !rawId.isEmpty { eventId = rawId }
        } else if line.hasPrefix("event:") {
            event = line.dropFirst(6).trimmingCharacters(in: .whitespaces)
        } else if line.hasPrefix("data:") {
            dataLines.append(String(line.dropFirst(5).drop(while: { $0 == " " })))
        }
    }
}

private let legacyPreviewCodeRegex = try! NSRegularExpression(pattern: "```[\\s\\S]*?```")
private let legacyPreviewLinkRegex = try! NSRegularExpression(pattern: "\\[([^\\]]+)\\]\\((?:<[^>\\n]+>|[^)\\s]+(?:\\s+\"[^\"]*\")?)\\)")
private let legacyPreviewMdRegex = try! NSRegularExpression(pattern: "[#>*`_\\[\\]]")
private let legacyPreviewWsRegex = try! NSRegularExpression(pattern: "\\s+")

private func legacyPlainPreview(_ s: String) -> String {
    if s.isEmpty { return "" }
    var out = s
    if out.contains("```") {
        out = legacyPreviewCodeRegex.stringByReplacingMatches(in: out, range: NSRange(out.startIndex..., in: out), withTemplate: NSRegularExpression.escapedTemplate(for: L.t("codeTag")))
    }
    if out.contains("](") {
        out = legacyPreviewLinkRegex.stringByReplacingMatches(in: out, range: NSRange(out.startIndex..., in: out), withTemplate: "$1")
    }
    out = legacyPreviewMdRegex.stringByReplacingMatches(in: out, range: NSRange(out.startIndex..., in: out), withTemplate: "")
    out = legacyPreviewWsRegex.stringByReplacingMatches(in: out, range: NSRange(out.startIndex..., in: out), withTemplate: " ")
    return out.trimmingCharacters(in: .whitespaces)
}

private let legacyCompactModelDateRegex = try! NSRegularExpression(pattern: "-\\d{8}$")
private let legacyParenThinkingRegex = try! NSRegularExpression(pattern: "\\s*\\((?:off|minimal|low|medium|high|xhigh|extra|max)\\)\\s*$", options: .caseInsensitive)
private let legacySizeTokenRegex = try! NSRegularExpression(pattern: "^\\d+(?:\\.\\d+)?[bkmt]$", options: .caseInsensitive)
private let legacyVersionPrefixTokenRegex = try! NSRegularExpression(pattern: "^[vmrk]\\d+(?:\\.\\d+)*$", options: .caseInsensitive)
private let legacyShortIntTokenRegex = try! NSRegularExpression(pattern: "^\\d{1,2}$")
private let legacyModelBrandTokens: [String: String] = ["gpt": "GPT", "oss": "OSS", "glm": "GLM", "deepseek": "DeepSeek", "minimax": "MiniMax", "chatgpt": "ChatGPT", "openai": "OpenAI", "ai": "AI", "it": "IT", "vl": "VL", "o1": "o1", "o3": "o3", "o4": "o4", "xhigh": "Extra"]

private func legacyMatchesRegex(_ re: NSRegularExpression, _ s: String) -> Bool {
    re.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)) != nil
}

private func legacyHumanizeModelSlug(_ rawModel: String) -> String {
    let tail = splitModelRoutePrefix(rawModel).tail
    guard !tail.isEmpty else { return "" }
    var core = legacyCompactModelDateRegex.stringByReplacingMatches(in: tail, range: NSRange(tail.startIndex..., in: tail), withTemplate: "").trimmingCharacters(in: .whitespacesAndNewlines)
    var ctxSuffix = ""
    if let atIdx = core.firstIndex(of: "@"), atIdx > core.startIndex, core.index(after: atIdx) < core.endIndex {
        ctxSuffix = String(core[core.index(after: atIdx)...]).trimmingCharacters(in: .whitespacesAndNewlines)
        core = String(core[..<atIdx]).trimmingCharacters(in: .whitespacesAndNewlines)
    }
    let rawTokens = core.split { $0 == "-" || $0 == "_" }.map(String.init).filter { !$0.isEmpty }
    guard !rawTokens.isEmpty else { return tail }
    func formatToken(_ tok: String) -> String {
        let low = tok.lowercased()
        if let mapped = legacyModelBrandTokens[low] { return mapped }
        if legacyMatchesRegex(legacySizeTokenRegex, tok) { return tok.uppercased() }
        if legacyMatchesRegex(legacyVersionPrefixTokenRegex, tok) { return tok.prefix(1).uppercased() + tok.dropFirst() }
        if tok.contains(where: { $0.isUppercase }) { return tok }
        return tok.prefix(1).uppercased() + tok.dropFirst()
    }
    var out = ""; var prevLow = ""
    var i = 0
    while i < rawTokens.count {
        var tok = rawTokens[i]; let low = tok.lowercased()
        if legacyMatchesRegex(legacyShortIntTokenRegex, tok),
           i + 1 < rawTokens.count,
           legacyMatchesRegex(legacyShortIntTokenRegex, rawTokens[i + 1]),
           prevLow != "gpt",
           prevLow != "glm" { tok = "\(tok).\(rawTokens[i + 1])"; i += 1 }
        let formatted = formatToken(tok)
        if out.isEmpty { out = formatted }
        else if (prevLow == "gpt" && ((tok.first?.isNumber == true) || low == "oss")) || (prevLow == "glm" && (tok.first?.isNumber == true)) || ((prevLow == "o1" || prevLow == "o3" || prevLow == "o4") && (low == "mini" || low == "pro")) { out += "-" + formatted }
        else { out += " " + formatted }
        prevLow = low; i += 1
    }
    if !ctxSuffix.isEmpty { out += " (\(ctxSuffix.uppercased()))" }
    return out.isEmpty ? tail : out
}

private func legacyStripParenThinking(_ label: String) -> String {
    let s = label.trimmingCharacters(in: .whitespacesAndNewlines)
    let stripped = legacyParenThinkingRegex.stringByReplacingMatches(in: s, range: NSRange(s.startIndex..., in: s), withTemplate: "").trimmingCharacters(in: .whitespacesAndNewlines)
    return stripped.isEmpty ? s : stripped
}

private func legacyNormalizeToolLabel(_ raw: String) -> String {
    raw.components(separatedBy: .whitespacesAndNewlines)
        .filter { !$0.isEmpty }.joined(separator: " ")
}

private func legacyRgb(_ hex: String) -> (Double, Double, Double) {
    var s = hex.trimmingCharacters(in: .whitespaces)
    if s.hasPrefix("#") { s.removeFirst() }
    if s.count == 3 { s = s.map { "\($0)\($0)" }.joined() }
    let v = UInt32(s, radix: 16) ?? 0
    return (Double((v >> 16) & 0xff), Double((v >> 8) & 0xff), Double(v & 0xff))
}

private func legacyMixHex(_ a: String, _ b: String, _ wa: Double) -> String {
    let x = legacyRgb(a), y = legacyRgb(b)
    let w = max(0, min(1, wa))
    func ch(_ p: Double, _ q: Double) -> String { String(format: "%02x", Int((p * w + q * (1 - w)).rounded())) }
    return "#\(ch(x.0, y.0))\(ch(x.1, y.1))\(ch(x.2, y.2))"
}

private func legacyPaletteBot(dark: Bool, id: String, index: Int, custom: String? = nil) -> (accent: Color, text: Color, soft: Color) {
    let hex = botColorHex(id, index, custom: custom)
    let softHex = dark ? legacyMixHex(hex, "#141416", 0.34) : legacyMixHex(hex, "#ffffff", 0.24)
    return (Color(hex: hex), contrastText(hex), Color(hex: softHex))
}

// MARK: - 1. SSEFrameParser Correctness & Benchmark
private func testAndBenchSSEFrameParser() {
    let sampleStream = """
    : keepalive ping\r
    event: ready\r
    \r
    id: 42\r
    event: turn_chunk\r
    data: {"seq":42,"payload":{"botId":"bot-1","chunk":"Hello 世界 🚀","turnId":"t-1"}}\r
    \r
    id: 43
    event: message
    data: {"seq":43,"payload":{
    data:   "id":"m-1","botId":"bot-1","role":"assistant","body":"Line 1\\nLine 2"
    data: }}

    event: bot_status
    data: {"seq":44,"payload":{"id":"bot-1","busy":true}}


    """
    let fullData = Data(sampleStream.utf8)

    struct CapturedFrame: Equatable {
        let event: String
        let eventId: String
        let data: Data
        let hasData: Bool
    }

    var expected: [CapturedFrame] = []
    legacyParseSSEByteByByte(fullData) { ev, eid, d, hd in
        expected.append(CapturedFrame(event: ev, eventId: eid, data: d, hasData: hd))
    }
    checkEqual(expected.count, 4, "legacy SSE parser frame count")

    // Test feeding in various chunk sizes (1, 7, 31, full)
    for chunkSize in [1, 7, 31, fullData.count] {
        var parser = SSEFrameParser()
        var actual: [CapturedFrame] = []
        var offset = 0
        while offset < fullData.count {
            let end = min(fullData.count, offset + chunkSize)
            parser.feed(fullData.subdata(in: offset..<end)) { ev, eid, d, hd in
                actual.append(CapturedFrame(event: ev, eventId: eid, data: d, hasData: hd))
            }
            offset = end
        }
        checkEqual(actual, expected, "SSEFrameParser parity with chunkSize=\(chunkSize)")
    }

    // Build realistic 50-event SSE payload (~35KB)
    var bigSSE = ""
    for i in 1...50 {
        bigSSE += "id: \(i)\nevent: turn_chunk\ndata: {\"seq\":\(i),\"payload\":{\"botId\":\"bot-alpha\",\"turnId\":\"turn-99\",\"chunk\":\"Streaming token chunk #\(i) with realistic markdown text and code `let x = \(i)` and unicode 中文内容.\"}}\n\n"
    }
    let bigData = Data(bigSSE.utf8)
    let iters = 200

    var legacyCount = 0
    let legacyMs = measureMs(iters) {
        legacyParseSSEByteByByte(bigData) { _, _, d, _ in legacyCount &+= d.count }
    }
    var fastCount = 0
    let fastMs = measureMs(iters) {
        var parser = SSEFrameParser()
        parser.feed(bigData) { _, _, d, _ in fastCount &+= d.count }
    }
    checkEqual(fastCount, legacyCount, "SSEFrameParser total payload byte count parity")
    print(String(format: "[BENCH] SSEFrameParser (50 frames x %d iters): legacy=%.2fms fast=%.2fms speedup=%.2fx", iters, legacyMs, fastMs, legacyMs / max(fastMs, 0.0001)))
}

// MARK: - 2. plainPreview Correctness & Benchmark
private func testAndBenchPlainPreview() {
    L.lang = "en"
    let samples = [
        "",
        "   Hello   world  ",
        "# Heading **bold** _italic_ `inline` > quote",
        "Check [Pebble Docs](https://example.com/docs \"Title\") and [Angle](<https://example.com/a b>)!",
        "Before\n```swift\nlet x = 1\nprint(x)\n```\nAfter [link](https://x.io)   end",
        "Unclosed ```code block with #hash and *stars* and [broken](link",
        "中文预览：**粗体**，[链接标题](https://example.com/zh)，\n```go\nfmt.Println(\"hi\")\n```\n结束",
        "Multiple\t\t\n\n\r\nwhitespace   runs   and [nested [x]](https://a.b)"
    ]
    for sample in samples {
        checkEqual(plainPreviewUncached(sample), legacyPlainPreview(sample), "plainPreview parity for: \(sample.prefix(40))")
    }
    L.lang = "zh-CN"
    for sample in samples {
        checkEqual(plainPreviewUncached(sample), legacyPlainPreview(sample), "plainPreview zh parity for: \(sample.prefix(40))")
    }
    L.lang = "en"

    let iters = 1500
    var legacyLen = 0
    let legacyMs = measureMs(iters) {
        for s in samples { legacyLen &+= legacyPlainPreview(s).utf8.count }
    }
    var fastLen = 0
    let fastMs = measureMs(iters) {
        for s in samples { fastLen &+= plainPreviewUncached(s).utf8.count }
    }
    checkEqual(fastLen, legacyLen, "plainPreview benchmark total length parity")
    print(String(format: "[BENCH] plainPreview zero-regex (8 samples x %d iters): legacy=%.2fms fast=%.2fms speedup=%.2fx", iters, legacyMs, fastMs, legacyMs / max(fastMs, 0.0001)))
}

// MARK: - 3. Model Slug & Thinking Level Helpers Correctness & Benchmark
private func testAndBenchModelHelpers() {
    let slugs = [
        "anthropic/claude-3-5-sonnet-20241022",
        "openai/gpt-4o-mini-20240718",
        "openai/gpt-5-oss-120b@128k",
        "deepseek/deepseek-r1-v2.5-671b",
        "zhipu/glm-4-plus",
        "google/gemini-2-5-pro-20250605",
        "openai/o3-mini",
        "minimax/minimax-m1-80k"
    ]
    for slug in slugs {
        checkEqual(humanizeModelSlug(slug), legacyHumanizeModelSlug(slug), "humanizeModelSlug parity for \(slug)")
    }
    let labels = [
        "Claude 3.7 Sonnet (high)",
        "GPT-5 (xhigh)",
        "Gemini 2.5 Pro (off)",
        "DeepSeek R1 (custom)",
        "  (high)  ",
        "Plain Model"
    ]
    for lbl in labels {
        checkEqual(stripParenthesizedThinkingLevel(lbl), legacyStripParenThinking(lbl), "stripParenthesizedThinkingLevel parity for \(lbl)")
    }

    let iters = 2000
    var legacySum = 0
    let legacyMs = measureMs(iters) {
        for slug in slugs { legacySum &+= legacyHumanizeModelSlug(slug).utf8.count }
        for lbl in labels { legacySum &+= legacyStripParenThinking(lbl).utf8.count }
    }
    var fastSum = 0
    let fastMs = measureMs(iters) {
        for slug in slugs { fastSum &+= humanizeModelSlug(slug).utf8.count }
        for lbl in labels { fastSum &+= stripParenthesizedThinkingLevel(lbl).utf8.count }
    }
    checkEqual(fastSum, legacySum, "Model helpers benchmark parity")
    print(String(format: "[BENCH] Model slug/label zero-regex (14 inputs x %d iters): legacy=%.2fms fast=%.2fms speedup=%.2fx", iters, legacyMs, fastMs, legacyMs / max(fastMs, 0.0001)))
}

// MARK: - 4. normalizeToolLabel Correctness & Benchmark
private func testAndBenchNormalizeToolLabel() {
    let inputs = [
        "read_file",
        "run_command",
        "apply_patch",
        "  edit_file\n  with\tspaces  ",
        "   ",
        "mcp__github__list_issues",
        "web  search"
    ]
    for s in inputs {
        checkEqual(normalizeToolLabel(s), legacyNormalizeToolLabel(s), "normalizeToolLabel parity for \(s)")
    }
    let iters = 10_000
    var legacySum = 0
    let legacyMs = measureMs(iters) {
        for s in inputs { legacySum &+= legacyNormalizeToolLabel(s).utf8.count }
    }
    var fastSum = 0
    let fastMs = measureMs(iters) {
        for s in inputs { fastSum &+= normalizeToolLabel(s).utf8.count }
    }
    checkEqual(fastSum, legacySum, "normalizeToolLabel benchmark parity")
    checkEqual(formatToolChipLabel("File .agents/skills/pebble-setup/SKILL.md"), "pebble-setup/SKILL.md", "formatToolChipLabel relative path")
    checkEqual(formatToolChipLabel("File ../../state/harnesses/agy/pebble-acp/mcp/pebble/desktop_task.json"), "pebble/desktop_task.json", "formatToolChipLabel traversal path")
    checkEqual(formatToolChipLabel("File ../../state/harnesses/agy/pebble-acp/mcp/pebble/request_takeover.json"), "pebble/request_takeover.json", "formatToolChipLabel takeover path")
    checkEqual(formatToolChipLabel("File /Users/junrong/codespace/bot-hub/web/src/App.tsx \u{00d7}3"), "src/App.tsx \u{00d7}3", "formatToolChipLabel absolute path with suffix")
    checkEqual(formatToolChipLabel("File README.md"), "README.md", "formatToolChipLabel single file")
    checkEqual(formatToolChipLabel("read_file"), "read_file", "formatToolChipLabel tool name")
    checkEqual(formatToolChipLabel("grep_search \u{00d7}4"), "grep_search \u{00d7}4", "formatToolChipLabel tool name with suffix")
    checkEqual(formatToolChipLabel("grep -rn \"magpie\" \"$HOME/config/app/$\" | head -n 35"), "grep -rn \"magpie\" \"$HOME/config/app/$\"", "formatToolChipLabel piped shell command")
    checkEqual(formatToolChipLabel("cat /tmp/out.log >/dev/null; sleep 4 $P guard"), "cat /tmp/out.log", "formatToolChipLabel redirected shell command")
    checkEqual(formatToolChipLabel("python3 /Users/junrong/scratch/edge-adc-oauth.py 2>&1 | tail -n 10 \u{00d7}2"), "python3 /Users/junrong/scratch/edge-adc-oauth.py \u{00d7}2", "formatToolChipLabel stderr redirect with count suffix")
    checkEqual(formatToolChipLabel("ssh macbook 'echo a | b'"), "ssh macbook 'echo a | b'", "formatToolChipLabel preserves pipe inside quotes")
    print(String(format: "[BENCH] normalizeToolLabel fast-path (7 inputs x %d iters): legacy=%.2fms fast=%.2fms speedup=%.2fx", iters, legacyMs, fastMs, legacyMs / max(fastMs, 0.0001)))
}

// MARK: - 5. Theme.swift mixHex & Palette.bot Cache Correctness & Benchmark
private func testAndBenchTheme() {
    let pairs = [
        ("#d9774b", "#141416", 0.34),
        ("#7aaa98", "#ffffff", 0.24),
        ("#5b8bb5", "#171717", 0.28),
        ("#abc", "#ffffff", 0.5),
        ("  #9a7bc0 ", "#171717", 0.62)
    ]
    for (a, b, w) in pairs {
        checkEqual(mixHex(a, b, w), legacyMixHex(a, b, w), "mixHex parity for \(a) + \(b) @ \(w)")
    }
    let darkPal = Palette.dark
    let lightPal = Palette.light
    let botIds = (0..<12).map { "bot-\($0)" }
    // Verify palette calls succeed and are deterministic
    let c1 = darkPal.bot("bot-3", 3)
    let c2 = darkPal.bot("bot-3", 3)
    check(c1.accent == c2.accent && c1.soft == c2.soft && c1.text == c2.text, "Palette.bot cached determinism")

    let iters = 5000
    var legacyHash = 0
    let legacyMs = measureMs(iters) {
        for (i, id) in botIds.enumerated() {
            let r = legacyPaletteBot(dark: true, id: id, index: i)
            legacyHash &+= r.accent.description.utf8.count
        }
    }
    var fastHash = 0
    let fastMs = measureMs(iters) {
        for (i, id) in botIds.enumerated() {
            let r = darkPal.bot(id, i)
            fastHash &+= r.accent.description.utf8.count
        }
    }
    _ = lightPal.bot("bot-0", 0)
    checkEqual(fastHash, legacyHash, "Palette.bot benchmark parity")
    print(String(format: "[BENCH] Theme Palette.bot cached (12 bots x %d iters): legacy=%.2fms fast=%.2fms speedup=%.2fx", iters, legacyMs, fastMs, legacyMs / max(fastMs, 0.0001)))
}

// MARK: - 6. LiveTurn.sortedSteps / sortedSegments Fast-Path
private func testAndBenchLiveTurnSorted() {
    let steps = (1...80).map { LiveTurnStep(seq: $0, kind: "tool", tool: "read_file", createdAt: Int64($0 * 100), order: Int64($0)) }
    let segs = (1...30).map { LiveTurnSegment(seq: $0, kind: "prose", text: "Segment \($0)", createdAt: Int64($0 * 100), order: Int64($0)) }
    let sortedTurn = LiveTurn(turnId: "t1", steps: steps, segments: segs)
    checkEqual(sortedTurn.sortedSteps.map(\.seq), Array(1...80), "sortedSteps already-sorted parity")
    checkEqual(sortedTurn.sortedSegments.map(\.seq), Array(1...30), "sortedSegments already-sorted parity")

    let unsortedTurn = LiveTurn(turnId: "t2", steps: steps.reversed(), segments: segs.reversed())
    checkEqual(unsortedTurn.sortedSteps.map(\.seq), Array(1...80), "sortedSteps unsorted fallback parity")
    checkEqual(unsortedTurn.sortedSegments.map(\.seq), Array(1...30), "sortedSegments unsorted fallback parity")

    let iters = 5000
    var legacySum = 0
    let legacyMs = measureMs(iters) {
        let s = (sortedTurn.steps ?? []).sorted { $0.seq < $1.seq }
        let g = (sortedTurn.segments ?? []).sorted { $0.seq < $1.seq }
        legacySum &+= s.count + g.count
    }
    var fastSum = 0
    let fastMs = measureMs(iters) {
        let s = sortedTurn.sortedSteps
        let g = sortedTurn.sortedSegments
        fastSum &+= s.count + g.count
    }
    checkEqual(fastSum, legacySum, "LiveTurn.sortedSteps/sortedSegments benchmark parity")
    print(String(format: "[BENCH] LiveTurn.sortedSteps+sortedSegments (80+30 items x %d iters): legacy=%.2fms fast=%.2fms speedup=%.2fx", iters, legacyMs, fastMs, legacyMs / max(fastMs, 0.0001)))
}

// MARK: - 7. SharedJSONCodec Pooled Decode/Encode Benchmark
private func testAndBenchSharedJSONCodec() {
    struct Payload: Codable, Equatable {
        let id: String
        let title: String
        let seq: Int
        let tags: [String]
    }
    let sample = Payload(id: "task-123", title: "Optimize Apple client hot paths", seq: 99, tags: ["perf", "apple", "r7"])
    let encoded = try! SharedJSONCodec.encode(sample)
    let decoded = try! SharedJSONCodec.decode(Payload.self, from: encoded)
    checkEqual(decoded, sample, "SharedJSONCodec encode/decode round-trip")

    let iters = 10_000
    var legacySum = 0
    let legacyMs = measureMs(iters) {
        if let d = try? JSONDecoder().decode(Payload.self, from: encoded) { legacySum &+= d.seq }
    }
    var fastSum = 0
    let fastMs = measureMs(iters) {
        if let d = try? SharedJSONCodec.decode(Payload.self, from: encoded) { fastSum &+= d.seq }
    }
    checkEqual(fastSum, legacySum, "SharedJSONCodec benchmark parity")
    print(String(format: "[BENCH] SharedJSONCodec pooled decode (%d iters): legacy=%.2fms fast=%.2fms speedup=%.2fx", iters, legacyMs, fastMs, legacyMs / max(fastMs, 0.0001)))
}

// MARK: - 8. O(1) Task/Ripple/Node/DesktopTarget Index Lookup vs Linear Scan
private func testAndBenchEntityLookup() {
    let tasks: [BotTask] = (0..<200).map { i in
        let json = """
        {"id":"task-\(i)","botId":"bot-1","kind":"worker","title":"Task \(i)","status":"running","prompt":"do work"}
        """
        return try! SharedJSONCodec.decode(BotTask.self, from: Data(json.utf8))
    }
    var index: [String: BotTask] = [:]
    index.reserveCapacity(tasks.count)
    for t in tasks { index[t.id] = t }

    let targets = ["task-199", "task-150", "task-99", "task-missing"]
    for tid in targets {
        checkEqual(index[tid]?.id, tasks.first(where: { $0.id == tid })?.id, "O(1) task index parity for \(tid)")
    }

    let iters = 50_000
    var legacyHits = 0
    let legacyMs = measureMs(iters) {
        for tid in targets {
            if tasks.first(where: { $0.id == tid }) != nil { legacyHits &+= 1 }
        }
    }
    var fastHits = 0
    let fastMs = measureMs(iters) {
        for tid in targets {
            if index[tid] != nil { fastHits &+= 1 }
        }
    }
    checkEqual(fastHits, legacyHits, "Entity lookup benchmark parity")
    print(String(format: "[BENCH] O(1) BotTask index vs linear scan (200 tasks x 4 lookups x %d iters): legacy=%.2fms fast=%.2fms speedup=%.2fx", iters, legacyMs, fastMs, legacyMs / max(fastMs, 0.0001)))
}

@main
struct AppleClientPerfR7Runner {
    static func main() {
        testAndBenchSSEFrameParser()
        testAndBenchPlainPreview()
        testAndBenchModelHelpers()
        testAndBenchNormalizeToolLabel()
        testAndBenchTheme()
        testAndBenchLiveTurnSorted()
        testAndBenchSharedJSONCodec()
        testAndBenchEntityLookup()
        print("AppleClientPerfR7Tests: \(passedAssertions) passed, \(failedAssertions) failed")
        if failedAssertions > 0 { exit(1) }
    }
}
