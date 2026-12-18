import AppKit
import Foundation
import Observation
import SwiftUI

// Compile & run standalone from repo root:
//   swiftc -O -parse-as-library \
//     apps/apple/Tests/AppleClientPerfR18Tests.swift \
//     apps/apple/Pebble/Models.swift \
//     apps/apple/Pebble/Strings.swift \
//     apps/apple/Pebble/PebbleCore.swift \
//     apps/apple/Pebble/Theme.swift \
//     apps/apple/Pebble/Stage/StageState.swift \
//     apps/apple/Pebble/Stage/PebbleMotion.swift \
//     apps/apple/Pebble/Store/StoreHelpers.swift \
//     apps/apple/Pebble/Markdown.swift \
//     apps/apple/Pebble/Markdown/MarkdownParser.swift \
//     apps/apple/Pebble/Markdown/MarkdownInline.swift \
//     apps/apple/Pebble/Markdown/MarkdownBlocks.swift \
//     apps/apple/Pebble/Markdown/MarkdownMath.swift \
//     apps/apple/Pebble/Markdown/WorkspaceLinkResolver.swift \
//     apps/apple/Pebble/PlatformMarkdownSelection.swift \
//     apps/apple/Pebble/Stage/DesktopGridClient.swift \
//     -o /tmp/apple_perf_r18_tests && /tmp/apple_perf_r18_tests

// MARK: - Minimal stubs for standalone compilation
typealias PlatformImage = NSImage
func platformColorToHex(_ c: Color) -> String? { nil }
let platformIsTouch = false
let platformMinHitTarget: CGFloat = 28
func copyToClipboard(_ text: String) {}
func readClipboardString() -> String { "" }
let hubWebSocketSession: URLSession = .shared
func decodePlatformImageSync(from data: Data) -> PlatformImage? { NSImage(data: data) }
enum DesktopSessionTiming {
    static let fastProbeTimeoutMs = 1500
    static let wsConnectTimeoutMs = 5000
    static let pingIntervalMs = 5000
    static let pongTimeoutMs = 15000
    static func backoffDelayMs(attempt: Int) -> Int { min(500 * (1 << min(attempt, 5)), 10_000) }
}
final class HubWebSocketTaskDelegate: NSObject, URLSessionWebSocketDelegate, @unchecked Sendable {
    init(onOpen: @escaping @Sendable () -> Void, onClose: (@escaping @Sendable (URLSessionWebSocketTask.CloseCode, Data?) -> Void) = { _, _ in }) {}
}
struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String }
struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }
struct IntranetDevicePickPrompt {
    struct Candidate: Identifiable { var id: String; var target: String; var port: Int; var deviceName: String; var title: String? }
    var botId: String; var port: Int; var path: String; var candidates: [Candidate]
}
func fastEpochMs(_ iso: String?) -> Int64? {
    guard let iso, !iso.isEmpty else { return nil }
    if let ms = parseFastRFC3339EpochMs(iso) { return ms }
    if let d = parseISO(iso) { return Int64((d.timeIntervalSince1970 * 1000.0).rounded()) }
    return nil
}
@Observable
final class HubStore {
    var bots: [BotStatus] = []
    var pendingIntranetPick: IntranetDevicePickPrompt? = nil
    func bot(for id: String) -> BotStatus? { bots.first { $0.id == id } }
    func t(_ key: String, _ vars: [String: Any] = [:]) -> String { L.t(key, vars) }
    func showToast(_ msg: String) {}
    func routeLoopbackLink(_ loopback: ParsedLoopbackLink, botId: String, taskId: String?, messageRole: String?, originHost: String?, router: Router) {}
}
@Observable
final class Router {
    var selected: String? = nil
    func openStage(botId: String, tab: StageTab, replaceNew: Bool) {}
}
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
struct SelectableText: View {
    let attributed: AttributedString
    let font: Font
    let lineSpacing: CGFloat
    var onOpenLink: ((URL) -> Void)? = nil
    var body: some View { Text(attributed) }
}
private struct HubCompactKey: EnvironmentKey { static let defaultValue = false }
extension EnvironmentValues {
    var hubCompact: Bool {
        get { self[HubCompactKey.self] }
        set { self[HubCompactKey.self] = newValue }
    }
}

// MARK: - Timing & Assertion Helpers
private var passedTests = 0
private var failedTests = 0

private func expect(_ condition: Bool, _ message: String, file: StaticString = #file, line: UInt = #line) {
    if condition {
        passedTests += 1
    } else {
        failedTests += 1
        print("FAIL [\(file):\(line)]: \(message)")
    }
}

@inline(never)
private func benchMs(iterations: Int, warmup: Int = 3, _ body: () -> Void) -> Double {
    for _ in 0..<warmup { body() }
    let t0 = DispatchTime.now().uptimeNanoseconds
    for _ in 0..<iterations { body() }
    let t1 = DispatchTime.now().uptimeNanoseconds
    return Double(t1 - t0) / 1_000_000.0
}

private func formatRow(_ name: String, beforeMs: Double, afterMs: Double) -> String {
    let speedup = afterMs > 0 ? beforeMs / afterMs : 0
    return String(format: "| %-44s | %8.2f ms | %8.2f ms | %7.2fx |", (name as NSString).utf8String!, beforeMs, afterMs, speedup)
}

// MARK: - Legacy "Before" Reference Implementations (exact pre-R18 behavior)

private final class LegacyMathAttrBox: NSObject {
    let attr: AttributedString
    init(_ attr: AttributedString) { self.attr = attr }
}
private final class LegacyMathRenderCacheKey: NSObject {
    let source: String; let baseSize: Double; let colorDesc: String
    private let cachedHash: Int
    init(source: String, baseSize: CGFloat, colorDesc: String) {
        self.source = source; self.baseSize = Double(baseSize); self.colorDesc = colorDesc
        var h = Hasher(); h.combine(source); h.combine(Double(baseSize)); h.combine(colorDesc)
        self.cachedHash = h.finalize()
    }
    override var hash: Int { cachedHash }
    override func isEqual(_ object: Any?) -> Bool {
        guard let o = object as? LegacyMathRenderCacheKey else { return false }
        return baseSize == o.baseSize && colorDesc == o.colorDesc && source == o.source
    }
}
private let legacyMathCache: NSCache<LegacyMathRenderCacheKey, LegacyMathAttrBox> = {
    let c = NSCache<LegacyMathRenderCacheKey, LegacyMathAttrBox>(); c.countLimit = 1024; return c
}()
private func legacyMathCacheLookup(_ source: String, baseColor: Color, baseSize: CGFloat) -> AttributedString {
    let key = LegacyMathRenderCacheKey(source: source, baseSize: baseSize, colorDesc: baseColor.description)
    if let hit = legacyMathCache.object(forKey: key) { return hit.attr }
    let built = MarkdownText.renderMathAttributed(source, baseColor: baseColor, baseSize: baseSize)
    legacyMathCache.setObject(LegacyMathAttrBox(built), forKey: key)
    return built
}

private func legacyMakePlainNSAttr(text: String, font: NSFont, fg: NSColor) -> (NSAttributedString, String) {
    let para = NSMutableParagraphStyle(); para.lineSpacing = 3
    let ns = NSAttributedString(string: text, attributes: [.font: font, .foregroundColor: fg, .paragraphStyle: para])
    let key = "\(text.utf8.count):\(text.hashValue):plain"
    return (ns, key)
}

private let legacyRunnableShellLangs: Set<String> = ["bash", "sh", "zsh", "shell", "console", "fish", "powershell", "pwsh", "cmd"]
private func legacyIsRunnableShellLang(_ lang: String) -> Bool {
    let token = lang.trimmingCharacters(in: .whitespacesAndNewlines).split(whereSeparator: { $0.isWhitespace })
        .first
        .map { String($0).lowercased() } ?? ""
    return legacyRunnableShellLangs.contains(token)
}

private func legacyMakeInternalFileURL(_ rawHref: String) -> URL? {
    var comps = URLComponents(); comps.scheme = WorkspaceLinkResolver.internalScheme; comps.host = "open"
    comps.queryItems = [URLQueryItem(name: "href", value: rawHref)]
    return comps.url
}
private func legacyExtractInternalFileHref(_ url: URL) -> String? {
    guard url.scheme?.lowercased() == WorkspaceLinkResolver.internalScheme else { return nil }
    guard let comps = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return nil }
    return comps.queryItems?.first(where: { $0.name == "href" })?.value
}

private func legacyParseGridTextEvent(_ text: String) -> DesktopGridClient.GridTextEvent {
    guard let data = text.data(using: .utf8),
          let json = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
          let type = json["type"] as? String else { return .none }
    if type == "subscribed", let list = json["targets"] as? [String] { return .subscribed(list) }
    if type == "target_state", let target = json["target"] as? String, let st = json["state"] as? String { return .targetState(target: target, state: st) }
    if type == "error", let code = json["code"] as? String, code == "screen_recording_denied" { return .permissionDenied }
    if type == "pong" { return .pong }
    return .none
}
private func legacyEncodeSubscribeJSON(targets: [String], maxDim: Int, maxFps: Double) -> String? {
    guard let data = try? JSONSerialization.data(withJSONObject: ["type": "subscribe", "targets": targets, "maxDim": maxDim, "maxFps": maxFps]),
          let text = String(data: data, encoding: .utf8) else { return nil }
    return text
}

private func legacyCombineDeltaMessages(existing: [ChatMessage], delta: [ChatMessage], limit: Int = 200) -> [ChatMessage] {
    if delta.isEmpty { return existing }
    var seen = Set<String>(minimumCapacity: existing.count + delta.count)
    for m in existing where !m.id.isEmpty { seen.insert(m.id) }
    var uniqueDelta: [ChatMessage] = []
    uniqueDelta.reserveCapacity(delta.count)
    for m in delta {
        if !m.id.isEmpty && !seen.insert(m.id).inserted { continue }
        uniqueDelta.append(m)
    }
    if uniqueDelta.isEmpty {
        return existing.count > limit ? Array(existing.suffix(limit)) : existing
    }
    let total = existing.count + uniqueDelta.count
    let keepCount = min(total, limit)
    let dropFromExisting = max(0, total - limit)
    var out: [ChatMessage] = []
    out.reserveCapacity(keepCount)
    if dropFromExisting < existing.count {
        out.append(contentsOf: existing[dropFromExisting...])
        out.append(contentsOf: uniqueDelta)
    } else {
        let dropFromDelta = dropFromExisting - existing.count
        if dropFromDelta < uniqueDelta.count {
            out.append(contentsOf: uniqueDelta[dropFromDelta...])
        }
    }
    return out
}

private func legacyBuildTaskStreamItems(task: BotTask, events: [BotTaskEvent]) -> [TaskStreamItem] {
    var items: [TaskStreamItem] = []
    var pendingSteps: [TaskStepEntry] = []
    var hasAssistantMsg = false
    func field(_ p: JSONValue?, _ k: String) -> String? {
        guard case let .object(d) = p else { return nil }; return d[k]?.stringValue
    }
    func flushSteps() {
        guard !pendingSteps.isEmpty else { return }
        let tools = pendingSteps.compactMap(\.toolName)
        let gid = "steps_\(pendingSteps.first!.id)"
        items.append(.steps(id: gid, tools: tools, entries: pendingSteps, createdAt: pendingSteps.first?.createdAt))
        pendingSteps = []
    }
    let trimmedPrompt = task.prompt.trimmingCharacters(in: .whitespacesAndNewlines)
    let firstMsg = events.first(where: { $0.eventType == "message" })
    let firstIsDupPrompt: Bool = {
        guard let fm = firstMsg else { return false }
        let role = field(fm.payload, "role") ?? ""
        let txt = (field(fm.payload, "text") ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return role == "user" && txt == trimmedPrompt
    }()
    if !trimmedPrompt.isEmpty && !firstIsDupPrompt {
        items.append(.user(id: "prompt_\(task.id)", text: trimmedPrompt, media: [], createdAt: task.createdAt, delegated: true, steered: false, botReadAt: ""))
    }
    for ev in events {
        if ev.eventType == "chunk" { continue }
        if ev.eventType == "message" {
            flushSteps()
            let role = field(ev.payload, "role") ?? "assistant"
            let txt = (field(ev.payload, "text") ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            guard !txt.isEmpty else { continue }
            if role == "user" {
                let isSteered = (field(ev.payload, "intent") ?? "") == "steer"
                let readAt = (field(ev.payload, "botReadAt") ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                items.append(.user(id: "msg_\(ev.seq)", text: txt, media: [], createdAt: ev.createdAt, delegated: false, steered: isSteered, botReadAt: readAt))
            } else {
                hasAssistantMsg = true
                items.append(.assistant(id: "msg_\(ev.seq)", text: txt, media: [], createdAt: ev.createdAt))
            }
            continue
        }
        if ev.eventType == "error" {
            flushSteps()
            let msg = field(ev.payload, "error") ?? "opFailed"
            items.append(.error(id: "err_\(ev.seq)", text: msg, createdAt: ev.createdAt))
            continue
        }
        let tool = ev.eventType == "tool_use" ? (field(ev.payload, "tool") ?? "tool") : nil
        let txt = ev.eventType == "tool_use" ? "Tool: \(tool!)" : ev.eventType
        pendingSteps.append(TaskStepEntry(id: "\(ev.seq)", toolName: tool, text: txt, createdAt: ev.createdAt))
    }
    flushSteps()
    if !hasAssistantMsg, let out = task.output?.trimmingCharacters(in: .whitespacesAndNewlines), !out.isEmpty {
        items.append(.assistant(id: "out_\(task.id)", text: out, media: [], createdAt: task.finishedAt ?? task.startedAt))
    }
    return items
}

// MARK: - Main Entrypoint
@main
struct AppleClientPerfR18Tests {
    @MainActor
    static func main() {
        print("Running Round-18 Apple Thin-Shell Performance & Correctness Tests...\n")
        var rows: [String] = []

        // 1. MarkdownMath cache lookup & complex rendering
        do {
            resetMathRenderCacheForTesting()
            let formulas = [
                #"\frac{-b \pm \sqrt{b^2 - 4ac}}{2a}"#,
                #"\sum_{i=1}^{n} x_i^2 = \mathbf{A}\cdot\vec{v}"#,
                #"\sqrt[3]{x^2 + y^2} \leq \frac{\alpha + \beta}{\gamma}"#,
                #"E = mc^2 + \hbar \omega"#,
            ]
            let color = Color.primary
            for f in formulas {
                let a = MarkdownText.renderMathAttributed(f, baseColor: color, baseSize: 15)
                let b = legacyMathCacheLookup(f, baseColor: color, baseSize: 15)
                expect(String(a.characters) == String(b.characters), "MarkdownMath output mismatch for \(f)")
            }
            var sink = 0
            let beforeMs = benchMs(iterations: 4_000) {
                for f in formulas {
                    sink &+= legacyMathCacheLookup(f, baseColor: color, baseSize: 15).characters.count
                }
            }
            let afterMs = benchMs(iterations: 4_000) {
                for f in formulas {
                    sink &+= MarkdownText.renderMathAttributed(f, baseColor: color, baseSize: 15).characters.count
                }
            }
            expect(sink > 0, "MarkdownMath sink")
            rows.append(formatRow("1. MarkdownMath cache lookup (16k hits)", beforeMs: beforeMs, afterMs: afterMs))
        }

        // 2. PlatformMarkdownSelection plain text cache + list/quote paragraph style caching
        do {
            resetMacPlainAttrCacheForTesting()
            let font = NSFont.systemFont(ofSize: 14)
            let fgNS = NSColor.labelColor
            let fgSwift = Color.primary
            let messages = (0..<24).map { i in
                "User bubble message #\(i): please check the deployment logs and verify all worker metrics."
            }
            let (firstAttr, firstKey) = cachedMacPlainRenderPair(text: messages[0], dark: true, fontRole: .body, monospaced: false, fg: fgSwift, isDefaultColor: true)
            let (_, secondKey) = cachedMacPlainRenderPair(text: messages[0], dark: true, fontRole: .body, monospaced: false, fg: fgSwift, isDefaultColor: true)
            expect(firstAttr.string == messages[0] && firstKey == secondKey, "cachedMacPlainRenderPair content")
            expect(macPlainAttrCacheCountForTesting() == 1, "cachedMacPlainRenderPair stored entry")
            var sink = 0
            let beforeMs = benchMs(iterations: 1_500) {
                for m in messages {
                    let (ns, k) = legacyMakePlainNSAttr(text: m, font: font, fg: fgNS)
                    sink &+= ns.length &+ k.utf8.count
                }
            }
            let afterMs = benchMs(iterations: 1_500) {
                for m in messages {
                    let (ns, k) = cachedMacPlainRenderPair(text: m, dark: true, fontRole: .body, monospaced: false, fg: fgSwift, isDefaultColor: true)
                    sink &+= ns.length &+ k.hashValue
                }
            }
            expect(sink > 0, "PlatformMarkdownSelection sink")
            rows.append(formatRow("2. MacPlainText NSAttr cache (36k renders)", beforeMs: beforeMs, afterMs: afterMs))
        }

        // 3. StageTaskView TaskStreamItemsCache (re-render hit + incremental tail append)
        do {
            TaskStreamItemsCache.shared.resetForTesting()
            let taskJSON = #"{"id":"task-r18","botId":"bot-1","kind":"sub_bot","prompt":"Audit and optimize hot paths","status":"running","createdAt":"2026-12-18T00:00:00Z","startedAt":"2026-12-18T00:00:01Z"}"#
            let task = try! JSONDecoder().decode(BotTask.self, from: Data(taskJSON.utf8))
            var events: [BotTaskEvent] = []
            for i in 1...180 {
                let seq = Int64(i)
                if i % 15 == 0 {
                    events.append(BotTaskEvent(seq: seq, taskId: task.id, botId: task.botId, eventType: "message", payload: .object(["role": .string("assistant"), "text": .string("Completed milestone \(i)")]), createdAt: "2026-12-18T00:01:00Z"))
                } else if i % 4 == 0 {
                    events.append(BotTaskEvent(seq: seq, taskId: task.id, botId: task.botId, eventType: "chunk", payload: .object(["delta": .string("stream token")]), createdAt: "2026-12-18T00:01:00Z"))
                } else {
                    events.append(BotTaskEvent(seq: seq, taskId: task.id, botId: task.botId, eventType: "tool_use", payload: .object(["tool": .string("read_file")]), createdAt: "2026-12-18T00:01:00Z"))
                }
            }
            let tr: (String) -> String = { $0 == "taskEvent_tool_use" ? "Tool" : $0 }
            let st: (String) -> String = { $0 }
            let pl: (TaskPlacementView) -> String? = { _ in nil }

            let expected = legacyBuildTaskStreamItems(task: task, events: events)
            let actual = TaskStreamItemsCache.shared.items(task: task, events: events, lang: "en", nodesSig: 1, translate: tr, statusText: st, placementDetail: pl)
            expect(actual == expected, "TaskStreamItemsCache initial build matches legacy (\(actual.count) vs \(expected.count))")

            // Verify incremental append (chunk, tool_use, message, error) matches full rebuild
            var incEvents = events
            let tailEvents: [BotTaskEvent] = [
                BotTaskEvent(seq: 181, taskId: task.id, botId: task.botId, eventType: "chunk", payload: .object(["delta": .string("abc")]), createdAt: "2026-12-18T00:02:00Z"),
                BotTaskEvent(seq: 182, taskId: task.id, botId: task.botId, eventType: "tool_use", payload: .object(["tool": .string("edit_file")]), createdAt: "2026-12-18T00:02:01Z"),
                BotTaskEvent(seq: 183, taskId: task.id, botId: task.botId, eventType: "message", payload: .object(["role": .string("assistant"), "text": .string("All done!")]), createdAt: "2026-12-18T00:02:02Z"),
                BotTaskEvent(seq: 184, taskId: task.id, botId: task.botId, eventType: "error", payload: .object(["error": .string("minor warning")]), createdAt: "2026-12-18T00:02:03Z"),
            ]
            for ev in tailEvents {
                incEvents.append(ev)
                let incItems = TaskStreamItemsCache.shared.items(task: task, events: incEvents, lang: "en", nodesSig: 1, translate: tr, statusText: st, placementDetail: pl)
                let refItems = legacyBuildTaskStreamItems(task: task, events: incEvents)
                expect(incItems == refItems, "TaskStreamItemsCache incremental append matches full rebuild at seq \(ev.seq)")
            }

            var sink = 0
            let beforeMs = benchMs(iterations: 1_500) {
                sink &+= legacyBuildTaskStreamItems(task: task, events: incEvents).count
            }
            let afterMs = benchMs(iterations: 1_500) {
                sink &+= TaskStreamItemsCache.shared.items(task: task, events: incEvents, lang: "en", nodesSig: 1, translate: tr, statusText: st, placementDetail: pl).count
            }
            expect(sink > 0, "TaskStreamItemsCache sink")
            rows.append(formatRow("3. StageTaskView streamItems cache (1.5k)", beforeMs: beforeMs, afterMs: afterMs))
        }

        // 4. MarkdownBlocks isRunnableShellLang zero-alloc UTF-8 matcher
        do {
            let samples = [
                "swift", "typescript", "python", "json", "yaml", "go", "rust", "markdown",
                "bash", "SH", "  zsh -x ", "shell", "console", "fish", "PowerShell", "pwsh", "CMD",
                "javascript", "dockerfile", "sql", "", "   ", "bash title=\"run.sh\"", "cpp",
            ]
            for s in samples {
                expect(isRunnableShellLang(s) == legacyIsRunnableShellLang(s), "isRunnableShellLang mismatch for '\(s)'")
            }
            var sink = 0
            let beforeMs = benchMs(iterations: 10_000) {
                for s in samples { if legacyIsRunnableShellLang(s) { sink &+= 1 } }
            }
            let afterMs = benchMs(iterations: 10_000) {
                for s in samples { if isRunnableShellLang(s) { sink &+= 1 } }
            }
            expect(sink > 0, "isRunnableShellLang sink")
            rows.append(formatRow("4. isRunnableShellLang UTF-8 (240k calls)", beforeMs: beforeMs, afterMs: afterMs))
        }

        // 5. WorkspaceLinkResolver makeInternalFileURL + extractInternalFileHref
        do {
            let hrefs = [
                "apps/apple/Pebble/Markdown/MarkdownMath.swift",
                "internal/hub/server.go",
                "docs/design spec 2026.md",
                "notes/中文文档.md",
                "a/b?x=1&y=2#top",
                "src/components/App.tsx",
            ]
            for h in hrefs {
                let uNew = WorkspaceLinkResolver.makeInternalFileURL(h)
                let uOld = legacyMakeInternalFileURL(h)
                expect(uNew != nil && uOld != nil, "makeInternalFileURL non-nil for \(h)")
                if let uNew, let uOld {
                    let decNew = WorkspaceLinkResolver.extractInternalFileHref(uNew)
                    let decOld = legacyExtractInternalFileHref(uOld)
                    let decCross = WorkspaceLinkResolver.extractInternalFileHref(uOld)
                    expect(decNew == h, "round-trip new->new failed for \(h): got \(String(describing: decNew))")
                    expect(decNew == decOld && decCross == h, "round-trip cross-compat failed for \(h)")
                }
            }
            var sink = 0
            let beforeMs = benchMs(iterations: 8_000) {
                for h in hrefs {
                    if let u = legacyMakeInternalFileURL(h), let d = legacyExtractInternalFileHref(u) {
                        sink &+= d.utf8.count
                    }
                }
            }
            let afterMs = benchMs(iterations: 8_000) {
                for h in hrefs {
                    if let u = WorkspaceLinkResolver.makeInternalFileURL(h), let d = WorkspaceLinkResolver.extractInternalFileHref(u) {
                        sink &+= d.utf8.count
                    }
                }
            }
            expect(sink > 0, "WorkspaceLinkResolver sink")
            rows.append(formatRow("5. WorkspaceLink internal URL (48k roundtrip)", beforeMs: beforeMs, afterMs: afterMs))
        }

        // 6. DesktopGridClient parseTextEvent + encodeSubscribeJSON
        do {
            let frames = [
                #"{"type":"pong"}"#,
                #"{"type":"target_state","target":"display:0","state":"live"}"#,
                #"{"type":"subscribed","targets":["display:0","display:1","win:42"]}"#,
                #"{"type":"error","code":"screen_recording_denied"}"#,
                #"{"type":"error","code":"other_error"}"#,
                #"{"type":"unknown","foo":"bar"}"#,
            ]
            for f in frames {
                let a = DesktopGridClient.parseTextEvent(f)
                let b = legacyParseGridTextEvent(f)
                expect(a == b, "DesktopGridClient.parseTextEvent mismatch for \(f): \(a) vs \(b)")
            }
            let targets = ["display:0", "display:1", "win:42", "win:99"]
            let encNew = DesktopGridClient.encodeSubscribeJSON(targets: targets, maxDim: 640, maxFps: 2.0)
            let encOld = legacyEncodeSubscribeJSON(targets: targets, maxDim: 640, maxFps: 2.0)
            expect(encNew != nil && encOld != nil, "encodeSubscribeJSON non-nil")
            if let encNew, let d = encNew.data(using: .utf8),
               let obj = try? JSONSerialization.jsonObject(with: d) as? [String: Any] {
                expect((obj["type"] as? String) == "subscribe", "encodeSubscribeJSON type")
                expect((obj["targets"] as? [String]) == targets, "encodeSubscribeJSON targets")
                expect((obj["maxDim"] as? Int) == 640, "encodeSubscribeJSON maxDim")
            } else {
                expect(false, "encodeSubscribeJSON valid JSON")
            }
            var sink = 0
            let beforeMs = benchMs(iterations: 5_000) {
                for f in frames {
                    if legacyParseGridTextEvent(f) != .none { sink &+= 1 }
                }
                sink &+= legacyEncodeSubscribeJSON(targets: targets, maxDim: 640, maxFps: 2.0)?.utf8.count ?? 0
            }
            let afterMs = benchMs(iterations: 5_000) {
                for f in frames {
                    if DesktopGridClient.parseTextEvent(f) != .none { sink &+= 1 }
                }
                sink &+= DesktopGridClient.encodeSubscribeJSON(targets: targets, maxDim: 640, maxFps: 2.0)?.utf8.count ?? 0
            }
            expect(sink > 0, "DesktopGridClient sink")
            rows.append(formatRow("6. DesktopGridClient JSON fast path (35k)", beforeMs: beforeMs, afterMs: afterMs))
        }

        // 7. HubStore combineDeltaMessagesList small-delta fast path
        do {
            let existing = (0..<200).map { i in
                ChatMessage(id: "msg_\(i)", role: i % 2 == 0 ? "user" : "assistant", text: "Message \(i)", createdAt: "2026-12-18T00:00:00Z")
            }
            let delta = [
                ChatMessage(id: "msg_199", role: "assistant", text: "Message 199", createdAt: "2026-12-18T00:00:00Z"),
                ChatMessage(id: "msg_200", role: "user", text: "New 200", createdAt: "2026-12-18T00:01:00Z"),
                ChatMessage(id: "msg_201", role: "assistant", text: "New 201", createdAt: "2026-12-18T00:01:01Z"),
                ChatMessage(id: "msg_200", role: "user", text: "Dup 200", createdAt: "2026-12-18T00:01:00Z"),
            ]
            let a = combineDeltaMessagesList(existing: existing, delta: delta, limit: 200)
            let b = legacyCombineDeltaMessages(existing: existing, delta: delta, limit: 200)
            expect(a == b && a.count == 200 && a.last?.id == "msg_201" && a.first?.id == "msg_2", "combineDeltaMessagesList matches legacy")

            var sink = 0
            let beforeMs = benchMs(iterations: 5_000) {
                sink &+= legacyCombineDeltaMessages(existing: existing, delta: delta, limit: 200).count
            }
            let afterMs = benchMs(iterations: 5_000) {
                sink &+= combineDeltaMessagesList(existing: existing, delta: delta, limit: 200).count
            }
            expect(sink > 0, "combineDeltaMessagesList sink")
            rows.append(formatRow("7. combineDeltaMessagesList small-delta (5k)", beforeMs: beforeMs, afterMs: afterMs))
        }

        print("| Benchmark                                    |      Before |       After |  Speedup |")
        print("|----------------------------------------------|-------------|-------------|----------|")
        for r in rows { print(r) }
        print("\nAssertions: \(passedTests) passed, \(failedTests) failed")
        if failedTests > 0 { exit(1) }
    }
}
