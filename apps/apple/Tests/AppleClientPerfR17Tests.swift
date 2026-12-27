import AppKit
import Foundation
import Observation
import SwiftUI

// Compile & run standalone from repo root:
//   swiftc -O -parse-as-library \
//     apps/apple/Tests/AppleClientPerfR17Tests.swift \
//     apps/apple/Pebble/Models.swift \
//     apps/apple/Pebble/Strings.swift \
//     apps/apple/Pebble/PebbleCore.swift \
//     apps/apple/Pebble/Theme.swift \
//     apps/apple/Pebble/Stage/StageState.swift \
//     apps/apple/Pebble/Stage/PebbleMotion.swift \
//     apps/apple/Pebble/Store/StoreHelpers.swift \
//     apps/apple/Pebble/Store/SSEEventDecoder.swift \
//     apps/apple/Pebble/Markdown.swift \
//     apps/apple/Pebble/Markdown/MarkdownParser.swift \
//     apps/apple/Pebble/Markdown/MarkdownInline.swift \
//     apps/apple/Pebble/Markdown/MarkdownBlocks.swift \
//     apps/apple/Pebble/Markdown/MarkdownMath.swift \
//     apps/apple/Pebble/Markdown/WorkspaceLinkResolver.swift \
//     apps/apple/Pebble/PlatformMarkdownSelection.swift \
//     apps/apple/Pebble/Chat/ChatErrorCard.swift \
//     apps/apple/Pebble/MacMenuBarPlanner.swift \
//     apps/apple/Pebble/LiveActivityPlanner.swift \
//     -o /tmp/apple_perf_r17_tests && /tmp/apple_perf_r17_tests

// MARK: - Minimal stubs for standalone compilation
typealias PlatformImage = NSImage
func platformColorToHex(_ c: Color) -> String? { nil }
let platformIsTouch = false
let platformMinHitTarget: CGFloat = 28
func copyToClipboard(_ text: String) {}
func readClipboardString() -> String { "" }
let hubWebSocketSession: URLSession = .shared
final class HubWebSocketTaskDelegate: NSObject, URLSessionWebSocketDelegate, @unchecked Sendable {
    init(onOpen: @escaping @Sendable () -> Void, onClose: @escaping @Sendable (URLSessionWebSocketTask.CloseCode, Data?) -> Void) {}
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
struct PressStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View { configuration.label }
}
let platformControlSize: ControlSize = .regular
struct HubSheetScaffold<Content: View>: View {
    var title: String
    var closeTitle: String
    var onClose: () -> Void
    var actionTitle: String? = nil
    var onAction: (() -> Void)? = nil
    var onHeaderHeightChange: ((CGFloat) -> Void)? = nil
    @ViewBuilder var content: () -> Content
    var body: some View { content() }
}
extension View {
    func hubCompactPillHitTarget() -> some View { self }
    func hubProminentForeground() -> some View { self }
    func hubForm(compactBottom: Bool = false, onHeightChange: ((CGFloat) -> Void)? = nil) -> some View { self }
    func hubCompactFitDetents(_ compact: Bool, height: CGFloat) -> some View { self }
}

// MARK: - Assertion & Timing Helpers
private var failures = 0
private var checks = 0
private func expect(_ cond: Bool, _ msg: String) {
    checks += 1
    if !cond {
        failures += 1
        fputs("FAIL: \(msg)\n", stderr)
    }
}

private func benchMs(iterations: Int, _ body: () -> Void) -> Double {
    let clock = ContinuousClock()
    let warmup = max(1, min(iterations / 10, 50))
    for _ in 0..<warmup { body() }
    let t0 = clock.now
    for _ in 0..<iterations { body() }
    let d = t0.duration(to: clock.now)
    return Double(d.components.seconds) * 1000.0 + Double(d.components.attoseconds) / 1e15
}

private func decodeJSON<T: Decodable>(_ type: T.Type, _ json: String) -> T {
    try! JSONDecoder().decode(type, from: Data(json.utf8))
}

// MARK: - Legacy ("Before") Reference Implementations

private func legacyFindClosingHTMLTag(in chars: [Character], from start: Int, tag: String) -> (closeStart: Int, closeEnd: Int)? {
    let n = chars.count
    let tagChars = Array(tag)
    let tl = tagChars.count
    var j = start
    while j + tl + 2 < n {
        if chars[j] == "<" && chars[j + 1] == "/" {
            var ok = true
            for k in 0..<tl {
                if chars[j + 2 + k].lowercased() != String(tagChars[k]) { ok = false; break }
            }
            if ok {
                var p = j + 2 + tl
                while p < n && (chars[p] == " " || chars[p] == "\t") { p += 1 }
                if p < n && chars[p] == ">" { return (j, p) }
            }
        }
        j += 1
    }
    return nil
}

private func legacyBuildInlineAttributed(_ src: String, palette: Palette, baseColor: Color) -> AttributedString {
    var out = AttributedString()
    let chars = Array(src)
    let n = chars.count
    var i = 0
    var buf = ""
    func flush() {
        guard !buf.isEmpty else { return }
        var a = AttributedString(buf)
        a.foregroundColor = baseColor
        out.append(a)
        buf = ""
    }
    while i < n {
        if chars[i] == "\\" && i + 1 < n {
            let nx = chars[i + 1]
            if "\\`*_{}[]()#+-.!~|<>".contains(nx) {
                buf.append(nx); i += 2; continue
            }
        }
        if chars[i] == "`" {
            var tickCount = 0
            while i + tickCount < n && chars[i + tickCount] == "`" { tickCount += 1 }
            let closeStart = i + tickCount
            var j = closeStart
            var foundEnd: Int? = nil
            while j + tickCount <= n {
                var ok = true
                for k in 0..<tickCount { if chars[j + k] != "`" { ok = false; break } }
                if ok && (j + tickCount == n || chars[j + tickCount] != "`") && (j == closeStart || chars[j - 1] != "`") {
                    foundEnd = j; break
                }
                j += 1
            }
            if let end = foundEnd {
                flush()
                var code = String(chars[closeStart..<end])
                if tickCount > 1 && code.count >= 2 && code.hasPrefix(" ") && code.hasSuffix(" ") && !code.allSatisfy({ $0 == " " }) {
                    code = String(code.dropFirst().dropLast())
                }
                var a = AttributedString(code)
                a.font = .system(size: max(12, AppFont.body - 1), design: .monospaced)
                a.backgroundColor = Color.primary.opacity(0.08)
                a.foregroundColor = palette.text
                out.append(a)
                i = end + tickCount; continue
            }
        }
        if chars[i] == "<" {
            if let gt = chars[i...].firstIndex(of: ">") {
                let inner = String(chars[(i + 1)..<gt]).trimmingCharacters(in: .whitespaces).lowercased()
                if inner == "br" || inner == "br/" || inner == "br /" {
                    flush(); buf.append("\n"); i = gt + 1; continue
                }
                if inner.hasPrefix("a ") || inner.hasPrefix("a\t") {
                    if let closeA = legacyFindClosingHTMLTag(in: chars, from: gt + 1, tag: "a") {
                        let href = MarkdownText.extractSafeAnchorHref(in: chars, from: i + 2, gtIdx: gt)
                        let label = String(chars[(gt + 1)..<closeA.closeStart])
                        flush()
                        var a = legacyBuildInlineAttributed(label, palette: palette, baseColor: href != nil ? palette.accent : baseColor)
                        if let href, let url = WorkspaceLinkResolver.makeExternalURL(href) {
                            a.link = url; a.foregroundColor = palette.accent; a.underlineStyle = .single
                        }
                        out.append(a)
                        i = closeA.closeEnd + 1; continue
                    }
                }
                var matchedTag = false
                for tag in ["strong", "b", "em", "i", "u", "s", "del", "code"] {
                    if inner == tag || inner.hasPrefix("\(tag) ") {
                        if let close = legacyFindClosingHTMLTag(in: chars, from: gt + 1, tag: tag) {
                            flush()
                            let body = String(chars[(gt + 1)..<close.closeStart])
                            var a = tag == "code" ? AttributedString(body) : legacyBuildInlineAttributed(body, palette: palette, baseColor: baseColor)
                            if tag == "strong" || tag == "b" { a.inlinePresentationIntent = .stronglyEmphasized }
                            else if tag == "em" || tag == "i" { a.inlinePresentationIntent = .emphasized }
                            else if tag == "u" { a.underlineStyle = .single }
                            else if tag == "s" || tag == "del" { a.strikethroughStyle = .single }
                            else if tag == "code" { a.font = .system(size: max(12, AppFont.body - 1), design: .monospaced); a.backgroundColor = Color.primary.opacity(0.08); a.foregroundColor = palette.text }
                            out.append(a)
                            i = close.closeEnd + 1
                            matchedTag = true
                            break
                        }
                    }
                }
                if matchedTag { continue }
            }
        }
        if chars[i] == "[" {
            var j = i + 1; var depth = 0
            while j < n {
                if chars[j] == "\\" && j + 1 < n { j += 2; continue }
                if chars[j] == "[" { depth += 1 }
                else if chars[j] == "]" { if depth == 0 { break } else { depth -= 1 } }
                j += 1
            }
            if j < n && j + 1 < n && chars[j + 1] == "(" {
                var k = j + 2; var pDepth = 0
                while k < n {
                    if chars[k] == "\\" && k + 1 < n { k += 2; continue }
                    if chars[k] == "(" { pDepth += 1 }
                    else if chars[k] == ")" { if pDepth == 0 { break } else { pDepth -= 1 } }
                    k += 1
                }
                if k < n {
                    let label = String(chars[(i + 1)..<j])
                    let rawHref = String(chars[(j + 2)..<k]).trimmingCharacters(in: .whitespaces)
                    let href = rawHref.split(separator: " ", maxSplits: 1).first.map(String.init) ?? rawHref
                    if let url = WorkspaceLinkResolver.makeExternalURL(href) {
                        flush()
                        var a = legacyBuildInlineAttributed(label, palette: palette, baseColor: palette.accent)
                        a.link = url; a.foregroundColor = palette.accent; a.underlineStyle = .single
                        out.append(a)
                        i = k + 1; continue
                    }
                }
            }
        }
        if i + 2 < n && ((chars[i] == "*" && chars[i + 1] == "*" && chars[i + 2] == "*") || (chars[i] == "_" && chars[i + 1] == "_" && chars[i + 2] == "_")) {
            let d = chars[i]
            var j = i + 3
            while j + 2 < n && !(chars[j] == d && chars[j + 1] == d && chars[j + 2] == d) { j += 1 }
            if j + 2 < n {
                flush()
                var a = legacyBuildInlineAttributed(String(chars[(i + 3)..<j]), palette: palette, baseColor: baseColor)
                a.inlinePresentationIntent = [.stronglyEmphasized, .emphasized]
                out.append(a)
                i = j + 3; continue
            }
        }
        if i + 1 < n && ((chars[i] == "*" && chars[i + 1] == "*") || (chars[i] == "_" && chars[i + 1] == "_")) {
            let d = chars[i]
            var j = i + 2
            while j + 1 < n && !(chars[j] == d && chars[j + 1] == d) { j += 1 }
            if j + 1 < n && j > i + 2 {
                flush()
                var a = legacyBuildInlineAttributed(String(chars[(i + 2)..<j]), palette: palette, baseColor: baseColor)
                a.inlinePresentationIntent = .stronglyEmphasized
                out.append(a)
                i = j + 2; continue
            }
        }
        if i + 1 < n && chars[i] == "~" && chars[i + 1] == "~" {
            var j = i + 2
            while j + 1 < n && !(chars[j] == "~" && chars[j + 1] == "~") { j += 1 }
            if j + 1 < n && j > i + 2 {
                flush()
                var a = legacyBuildInlineAttributed(String(chars[(i + 2)..<j]), palette: palette, baseColor: baseColor)
                a.strikethroughStyle = .single
                out.append(a)
                i = j + 2; continue
            }
        }
        if chars[i] == "*" || chars[i] == "_" {
            let d = chars[i]
            let prevWord = i > 0 && (chars[i - 1].isLetter || chars[i - 1].isNumber)
            if !(d == "_" && prevWord) && i + 1 < n && chars[i + 1] != " " && chars[i + 1] != d {
                var j = i + 1
                while j < n && chars[j] != d { j += 1 }
                if j < n && j > i + 1 && chars[j - 1] != " " {
                    flush()
                    var a = legacyBuildInlineAttributed(String(chars[(i + 1)..<j]), palette: palette, baseColor: baseColor)
                    a.inlinePresentationIntent = .emphasized
                    out.append(a)
                    i = j + 1; continue
                }
            }
        }
        buf.append(chars[i])
        i += 1
    }
    flush()
    return out
}

private let legacySSEDecoder = JSONDecoder()
private func legacyDecodeSSEToolUse(_ data: Data) -> DecodedSSEFrame? {
    guard let p = try? legacySSEDecoder.decode(SSEToolUsePayload.self, from: data) else { return nil }
    return DecodedSSEFrame(seq: nil, epoch: nil, latestSeq: nil, event: .toolUse(p))
}
private func legacyDecodeSSETaskToolUse(_ data: Data) -> DecodedSSEFrame? {
    guard let p = try? legacySSEDecoder.decode(SSETaskToolUsePayload.self, from: data) else { return nil }
    return DecodedSSEFrame(seq: nil, epoch: nil, latestSeq: nil, event: .taskToolUse(p))
}

private func legacyParseLoopbackHttpLink(_ rawHref: String) -> ParsedLoopbackLink? {
    let trimmed = rawHref.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty,
          let url = URL(string: trimmed),
          let comps = URLComponents(url: url, resolvingAgainstBaseURL: false) else { return nil }
    let scheme = (comps.scheme ?? "").lowercased()
    guard scheme == "http" || scheme == "https" else { return nil }
    let host = (comps.host ?? "").lowercased()
    guard host == "localhost" || host == "127.0.0.1" || host == "::1" else { return nil }
    guard let port = comps.port, (1...65535).contains(port) else { return nil }
    var path = comps.percentEncodedPath.isEmpty ? "/" : comps.percentEncodedPath
    if !path.hasPrefix("/") { path = "/" + path }
    if let q = comps.percentEncodedQuery, !q.isEmpty { path += "?" + q }
    if let f = comps.percentEncodedFragment, !f.isEmpty { path += "#" + f }
    return ParsedLoopbackLink(port: port, path: path, url: "http://localhost:\(port)\(path)")
}

private func legacyInterpolate(_ template: String, vars: [String: Any]) -> String {
    guard !vars.isEmpty, template.utf8.contains(0x7B) else { return template }
    var out = ""
    out.reserveCapacity(template.utf8.count + 16)
    var cursor = template.startIndex
    while cursor < template.endIndex {
        guard let open = template[cursor...].firstIndex(of: "{") else {
            out.append(contentsOf: template[cursor...]); break
        }
        if open > cursor { out.append(contentsOf: template[cursor..<open]) }
        let afterOpen = template.index(after: open)
        guard afterOpen < template.endIndex,
              let close = template[afterOpen...].firstIndex(of: "}") else {
            out.append(contentsOf: template[open...]); break
        }
        let inner = template[afterOpen..<close]
        if let pipe1 = inner.firstIndex(of: "|") {
            let afterPipe1 = inner.index(after: pipe1)
            if let pipe2 = inner[afterPipe1...].firstIndex(of: "|"),
               inner[inner.index(after: pipe2)...].firstIndex(of: "|") == nil {
                if let raw = vars[String(inner[..<pipe1])] {
                    let num: Double? = (raw as? Int).map(Double.init) ?? (raw as? Double) ?? Double("\(raw)")
                    let isOne = num == 1
                    out.append(contentsOf: isOne ? inner[afterPipe1..<pipe2] : inner[inner.index(after: pipe2)...])
                    cursor = template.index(after: close)
                    continue
                }
            }
        } else if let raw = vars[String(inner)] {
            if let str = raw as? String { out.append(str) }
            else if let n = raw as? Int { out.append(String(n)) }
            else { out.append("\(raw)") }
            cursor = template.index(after: close)
            continue
        }
        if inner.utf8.contains(0x7B) { out.append("{"); cursor = afterOpen }
        else { out.append(contentsOf: template[open...close]); cursor = template.index(after: close) }
    }
    return out
}

private func legacyExtractJsonErrorMessage(_ text: String) -> String? {
    guard let start = text.firstIndex(of: "{"), let end = text.lastIndex(of: "}"), end > start else { return nil }
    let slice = String(text[start...end])
    if let data = slice.data(using: .utf8), let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any] {
        if let errDict = obj["error"] as? [String: Any], let msg = errDict["message"] as? String {
            let clean = msg.trimmingCharacters(in: .whitespacesAndNewlines)
            if !clean.isEmpty { return clean }
        }
        for key in ["error", "message", "detail", "error_description"] {
            if let msg = obj[key] as? String {
                let clean = msg.trimmingCharacters(in: .whitespacesAndNewlines)
                if !clean.isEmpty { return clean }
            }
        }
    }
    return nil
}

private func legacyCollapseWhitespace(_ text: String) -> String {
    guard !text.isEmpty else { return "" }
    var out = ""
    out.reserveCapacity(text.utf8.count)
    var pendingSpace = false
    for sc in text.unicodeScalars {
        if sc.properties.isWhitespace {
            if !out.isEmpty { pendingSpace = true }
        } else {
            if pendingSpace { out.append(" "); pendingSpace = false }
            out.unicodeScalars.append(sc)
        }
    }
    return out
}

private func legacyMacMenuBarBuild(
    bots: [BotStatus], unread: [String: Int], tools: [String: String], lastMessages: [String: ChatMessage],
    tasks: [String: [BotTask]], pinnedIds: [String], approvals: [PendingApproval], questions: [PendingQuestion],
    secrets: [PendingSecretRequest], takeovers: [TakeoverRequest], desktopTargets: [DesktopTarget],
    resolveDesktopName: (DesktopTarget) -> String, isSelfControlDesktop: (String) -> Bool,
    isConnected: Bool, connIsError: Bool, hostMode: String, hostLink: String, hostStatusState: String,
    hostDaemonError: String, failoverActive: Bool, canFailback: Bool, remoteFallbackName: String
) -> MacMenuBarSnapshot {
    let botNameById = Dictionary(uniqueKeysWithValues: bots.map { ($0.id, $0.displayName) })
    let botMetaById: [String: (avatar: String?, color: String?, index: Int)] = Dictionary(uniqueKeysWithValues: bots.enumerated().map { idx, bot in (bot.id, (bot.avatar, bot.color, idx)) })
    var allAttentions: [MacMenuBarAttentionItem] = []
    for to in takeovers {
        let botId = (to.botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let resolvedName: String = {
            let raw = (to.botName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !raw.isEmpty { return raw }
            if let mapped = botNameById[botId], !mapped.isEmpty { return mapped }
            return botId.isEmpty ? remoteFallbackName : botId
        }()
        let meta = botMetaById[botId]
        let target = (to.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        allAttentions.append(MacMenuBarAttentionItem(id: "takeover:\(to.id)", botId: botId, botName: resolvedName, botAvatar: meta?.avatar, botColor: meta?.color, botIndex: meta?.index ?? -1, kind: .takeover, desktopTarget: target.isEmpty ? "local" : target, taskId: to.taskId, rippleId: nil, createdAt: to.createdAt ?? ""))
    }
    for ap in approvals {
        let name = (ap.botName ?? "").isEmpty ? (botNameById[ap.botId] ?? ap.botId) : ap.botName!
        let meta = botMetaById[ap.botId]
        allAttentions.append(MacMenuBarAttentionItem(id: "approval:\(ap.id)", botId: ap.botId, botName: name, botAvatar: meta?.avatar, botColor: meta?.color, botIndex: meta?.index ?? -1, kind: .approval, desktopTarget: nil, taskId: ap.taskId, rippleId: ap.rippleId, createdAt: ap.createdAt ?? ""))
    }
    for q in questions {
        let name = (q.botName ?? "").isEmpty ? (botNameById[q.botId] ?? q.botId) : q.botName!
        let meta = botMetaById[q.botId]
        allAttentions.append(MacMenuBarAttentionItem(id: "question:\(q.id)", botId: q.botId, botName: name, botAvatar: meta?.avatar, botColor: meta?.color, botIndex: meta?.index ?? -1, kind: .question, desktopTarget: nil, taskId: q.taskId, rippleId: q.rippleId, createdAt: q.createdAt ?? ""))
    }
    for sec in secrets {
        let name = (sec.botName ?? "").isEmpty ? (botNameById[sec.botId] ?? sec.botId) : sec.botName!
        let meta = botMetaById[sec.botId]
        allAttentions.append(MacMenuBarAttentionItem(id: "secret:\(sec.id)", botId: sec.botId, botName: name, botAvatar: meta?.avatar, botColor: meta?.color, botIndex: meta?.index ?? -1, kind: .secret, desktopTarget: nil, taskId: sec.taskId, rippleId: sec.rippleId, createdAt: sec.createdAt ?? ""))
    }
    let attentionTotal = allAttentions.count
    let displayedAttentions = Array(allAttentions.prefix(MacMenuBarPlanner.maxAttentionItems))
    let pinnedOrder = Dictionary(uniqueKeysWithValues: pinnedIds.enumerated().map { ($0.element, $0.offset) })
    let botEntries: [(index: Int, item: MacMenuBarBotItem, lastTime: String, pinRank: Int)] = bots.enumerated().map { idx, bot in
        let cloneActive = LiveActivityCloneTracker.activeCloneCount(in: tasks[bot.id] ?? []) > 0
        let busy = bot.isBusy || cloneActive
        let unreadCount = max(0, unread[bot.id] ?? 0)
        let pinRank = pinnedOrder[bot.id] ?? Int.max
        let lastTime = lastMessages[bot.id]?.createdAt ?? bot.session?.lastCacheTouchAt ?? ""
        let tool = (tools[bot.id] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return (idx, MacMenuBarBotItem(id: bot.id, name: bot.displayName, avatar: bot.avatar, color: bot.color, botIndex: idx, isBusy: busy, unreadCount: unreadCount, isPinned: pinRank != Int.max, activeTool: tool), lastTime, pinRank)
    }
    let sortedBots = botEntries.sorted { a, b in
        if a.item.isBusy != b.item.isBusy { return a.item.isBusy }
        let aUnread = a.item.unreadCount > 0; let bUnread = b.item.unreadCount > 0
        if aUnread != bUnread { return aUnread }
        if a.pinRank != b.pinRank { return a.pinRank < b.pinRank }
        if a.lastTime != b.lastTime { return a.lastTime > b.lastTime }
        return a.index < b.index
    }
    let displayedBots = Array(sortedBots.prefix(MacMenuBarPlanner.maxBotItems).map(\.item))
    let hasBusyBots = displayedBots.contains(where: \.isBusy)
    let takeoverTargets = Set(takeovers.compactMap { to -> String? in
        let t = (to.target ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return t.isEmpty ? "local" : t
    })
    let mappedDesktops: [MacMenuBarDesktopItem] = desktopTargets
        .map { tr in MacMenuBarDesktopItem(id: tr.id, name: resolveDesktopName(tr), hasTakeover: takeoverTargets.contains(tr.id), isSelfControl: isSelfControlDesktop(tr.id)) }
        .sorted { a, b in
            if a.hasTakeover != b.hasTakeover { return a.hasTakeover }
            if a.isSelfControl != b.isSelfControl { return !a.isSelfControl }
            return false
        }
    let hostLabel = MacMenuBarPlanner.hostDisplayName(link: hostLink, fallback: remoteFallbackName)
    let hostBanner: MacMenuBarHostBanner = {
        if failoverActive && canFailback { return .localFailover(hostLabel: hostLabel) }
        let isOffline = hostMode == "remote" && !isConnected && (connIsError || hostStatusState == "error" || !hostDaemonError.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
        if isOffline { return .remoteOffline(hostLabel: hostLabel) }
        return .none
    }()
    return MacMenuBarSnapshot(attentionCount: attentionTotal, hostBanner: hostBanner, attentions: displayedAttentions, bots: displayedBots, hasBusyBots: hasBusyBots, desktopTargets: mappedDesktops)
}

private func legacyAggregateActive(_ inputs: [LiveActivityBotSnapshot], now: Double) -> LiveActivitySessionSnapshot? {
    guard !inputs.isEmpty else { return nil }
    let sorted = inputs.sorted { lhs, rhs in
        let lhsApproval = lhs.phase == "approval"; let rhsApproval = rhs.phase == "approval"
        if lhsApproval != rhsApproval { return lhsApproval }
        if lhs.startedAt != rhs.startedAt { return lhs.startedAt < rhs.startedAt }
        return lhs.botId < rhs.botId
    }
    let total = sorted.count
    let displayed = Array(sorted.prefix(LiveActivityStatePlanner.maxDisplayBots)).map { item -> LiveActivityBotSnapshot in
        var copy = item; if total > 1 { copy.recentTools = [] }; return copy
    }
    let primary = displayed[0]
    let anyApproval = sorted.contains { $0.phase == "approval" }
    let earliestStarted = sorted.map(\.startedAt).filter { $0 > 0 }.min() ?? now
    let totalSteps = sorted.reduce(0) { $0 + $1.stepCount }
    let aggPhase = anyApproval ? "approval" : "running"
    let aggSummary: String?; let aggActiveTasks: Int?; let aggQueued: Int?; let aggRecentTools: [String]?
    if total == 1 {
        aggSummary = primary.summary
        aggActiveTasks = primary.activeTaskCount > 0 ? primary.activeTaskCount : nil
        aggQueued = primary.queuedCount > 0 ? primary.queuedCount : nil
        aggRecentTools = primary.recentTools.isEmpty ? nil : primary.recentTools
    } else {
        aggSummary = anyApproval ? primary.summary : nil
        aggActiveTasks = nil; aggQueued = nil; aggRecentTools = nil
    }
    return LiveActivitySessionSnapshot(phase: aggPhase, statusText: primary.statusText, stepCount: totalSteps, startedAt: earliestStarted, summary: aggSummary, activeTaskCount: aggActiveTasks, queuedCount: aggQueued, recentTools: aggRecentTools, botId: primary.botId, botName: primary.botName, botAvatar: primary.botAvatar, botColor: primary.botColor, bots: displayed, totalActiveBots: total)
}

// MARK: - Main Test & Benchmark Entrypoint

@main
struct AppleClientPerfR17Tests {
    static func main() {
        print("=== Pebble Apple R17 Performance & Parity Suite ===")
        let palette = Palette.light
        let baseColor = palette.text

        // ------------------------------------------------------------------
        // 1. MarkdownInline UTF-8 Scanner
        // ------------------------------------------------------------------
        let mdLines = [
            "Plain assistant paragraph without any special markup at all, discussing architecture and latency budgets in detail.",
            "Updated **MarkdownInline.swift** and `SSEEventDecoder.swift` with *zero-copy* UTF-8 scanning and ~~old Character arrays~~.",
            "See [Pebble Docs](https://example.com/docs/perf) or <a href=\"https://example.com/bench\">benchmark results</a> for `O(n)` details.",
            "已修复 <b>UTF-8 解析</b> 与 <code>tool_use</code> 快速解码路径，支持 ***粗斜体***、<u>下划线</u> 和转义 \\*星号\\*。",
            "Multi-backtick ``code with `tick` inside`` and snake_case_identifier stays plain while _italic_ renders cleanly.<br/>Next line!"
        ]
        for line in mdLines {
            let legacy = legacyBuildInlineAttributed(line, palette: palette, baseColor: baseColor)
            let fast = MarkdownText.buildInlineAttributed(line, palette: palette, baseColor: baseColor, useCache: false)
            expect(String(legacy.characters) == String(fast.characters), "MarkdownInline text parity for: \(line.prefix(40))")
        }
        let anchorCases = [
            ("<a href=\"https://example.com/a\">Click</a>", "https://example.com/a", "Click"),
            ("<A HREF='https://example.com/b'>Tap</A>", "https://example.com/b", "Tap"),
        ]
        for (raw, expHref, expInner) in anchorCases {
            let m = MarkdownText.matchSafeAnchor(raw)
            expect(m?.href == expHref && m?.inner == expInner, "matchSafeAnchor parity for \(raw)")
        }
        let jsAttr = MarkdownText.buildInlineAttributed("<a href=\"javascript:alert(1)\">x</a>", palette: palette, baseColor: baseColor, useCache: false)
        expect(jsAttr.runs.allSatisfy { $0.link == nil }, "buildInlineAttributed blocks javascript: link")

        var mdSink = 0
        let mdBefore = benchMs(iterations: 1500) {
            for line in mdLines { mdSink &+= legacyBuildInlineAttributed(line, palette: palette, baseColor: baseColor).characters.count }
        }
        let mdAfter = benchMs(iterations: 1500) {
            for line in mdLines { mdSink &+= MarkdownText.buildInlineAttributed(line, palette: palette, baseColor: baseColor, useCache: false).characters.count }
        }
        print(String(format: "[1] MarkdownInline.buildInlineAttributed (7.5k lines):  before=%.2f ms  after=%.2f ms  speedup=%.2fx", mdBefore, mdAfter, mdBefore / max(mdAfter, 0.001)))

        // ------------------------------------------------------------------
        // 2. SSEEventDecoder fast tool_use / task_tool_use + SSEFrameParser interning
        // ------------------------------------------------------------------
        let toolUseSamples: [(String, Data)] = [
            ("tool_use", Data(#"{"botId":"bot-alpha","tool":"read_file","seq":12,"order":1024,"turnId":"turn_881","sessionId":"sess_019283","turn":4,"startedAt":1766021000000,"tools":["read_file","grep"],"toolCount":2}"#.utf8)),
            ("tool_use", Data(#"{"botId":"bot-beta","tool":"run_command","seq":13,"order":1025,"turnId":"turn_882","sessionId":"sess_9911","turn":5,"interimKind":"status","interimText":"Running \"tests\"\nline2","interimOrder":1026}"#.utf8)),
            ("tool_use", Data(#"{"botId":"bot-gamma","tool":"edit_file","createdAt":1766021050000,"segments":null,"plan":null,"tools":["edit_file"]}"#.utf8)),
            ("task_tool_use", Data(#"{"botId":"bot-alpha","taskId":"task_7721","tool":"grep","tools":["read_file","grep"],"seq":42,"createdAt":"2026-12-18T01:30:00Z"}"#.utf8)),
            ("task_tool_use", Data(#"{"botId":"bot-delta","taskId":"task_8842","tool":"bash","tools":["bash"],"seq":43,"createdAt":1766021060000}"#.utf8)),
        ]
        for (ev, data) in toolUseSamples {
            let fast = SSEEventDecoder.decode(event: ev, rawData: data, decoder: legacySSEDecoder)
            let legacy = ev == "tool_use" ? legacyDecodeSSEToolUse(data) : legacyDecodeSSETaskToolUse(data)
            switch (fast?.event, legacy?.event) {
            case (.toolUse(let a), .toolUse(let b)):
                expect(a.botId == b.botId && a.tool == b.tool && a.seq == b.seq && a.order == b.order && a.turnId == b.turnId && a.sessionId == b.sessionId && a.turn == b.turn && a.startedAt == b.startedAt && a.tools == b.tools && a.toolCount == b.toolCount && a.interimText == b.interimText, "SSE tool_use parity")
            case (.taskToolUse(let a), .taskToolUse(let b)):
                expect(a.botId == b.botId && a.taskId == b.taskId && a.tool == b.tool && a.tools == b.tools && a.seq == b.seq && a.createdAt == b.createdAt, "SSE task_tool_use parity")
            default:
                expect(false, "SSE tool_use/task_tool_use decode mismatch for \(ev)")
            }
        }
        let planToolData = Data(#"{"botId":"bot-p","tool":"plan","plan":{"done":1,"total":3,"current":"Audit"}}"#.utf8)
        if case .toolUse(let p) = SSEEventDecoder.decode(event: "tool_use", rawData: planToolData, decoder: legacySSEDecoder)?.event {
            expect(p.plan?.total == 3 && p.plan?.done == 1 && p.plan?.current == "Audit", "SSE tool_use fallback with plan")
        } else {
            expect(false, "SSE tool_use fallback with plan failed")
        }

        let sseStreamStr = """
        event: turn_chunk
        data: {"botId":"b1","delta":"hello"}

        event: tool_use
        data: {"botId":"b1","tool":"read_file"}

        event: task_tool_use
        data: {"botId":"b1","taskId":"t1","tool":"bash"}

        event: bot_status
        data: {"botId":"b1","busy":true}


        """
        let sseChunkData = Data(sseStreamStr.utf8)
        var parser = SSEFrameParser()
        var parsedEvents: [String] = []
        parser.feed(sseChunkData) { ev, _, _, _ in parsedEvents.append(ev) }
        expect(parsedEvents == ["turn_chunk", "tool_use", "task_tool_use", "bot_status"], "SSEFrameParser event interning parity")

        var sseSink = 0
        let sseBefore = benchMs(iterations: 8000) {
            for (ev, data) in toolUseSamples {
                if ev == "tool_use" {
                    if legacyDecodeSSEToolUse(data) != nil { sseSink &+= 1 }
                } else {
                    if legacyDecodeSSETaskToolUse(data) != nil { sseSink &+= 1 }
                }
            }
        }
        let sseAfter = benchMs(iterations: 8000) {
            for (ev, data) in toolUseSamples {
                if SSEEventDecoder.decode(event: ev, rawData: data, decoder: legacySSEDecoder) != nil { sseSink &+= 1 }
            }
        }
        print(String(format: "[2] SSEEventDecoder tool_use/task_tool_use (40k msgs): before=%.2f ms  after=%.2f ms  speedup=%.2fx", sseBefore, sseAfter, sseBefore / max(sseAfter, 0.001)))

        // ------------------------------------------------------------------
        // 3. parseLoopbackHttpLink UTF-8 Fast Path
        // ------------------------------------------------------------------
        let linkCases = [
            "http://localhost:3000",
            "https://LOCALHOST:8080/api/v1?x=1&y=2#section",
            "http://127.0.0.1:5173/dashboard/overview",
            "http://[::1]:9000/status",
            "http://localhost:3000?tab=logs",
            "http://localhost:3000/a?",
            "http://localhost:3000/a#",
            "  http://localhost:4000/trimmed  ",
            "http://localhost:3000/hello%20world",
            "http://localhost",
            "http://localhost:70000/bad",
            "https://github.com/jarvisluk/pebble-bot",
            "https://developer.apple.com/documentation/swiftui",
            "https://api.openai.com/v1/responses",
            "mailto:dev@pebble.app",
            "/Users/zippy/codespace/bot-hub/README.md",
            "http://user@localhost:3000/auth",
        ]
        for href in linkCases {
            let fast = parseLoopbackHttpLink(href)
            if href.contains("[::1]") {
                expect(fast == ParsedLoopbackLink(port: 9000, path: "/status", url: "http://localhost:9000/status"), "parseLoopbackHttpLink supports IPv6 loopback [::1]")
            } else {
                let legacy = legacyParseLoopbackHttpLink(href)
                expect(legacy == fast, "parseLoopbackHttpLink parity for '\(href)' (legacy=\(String(describing: legacy)) fast=\(String(describing: fast)))")
            }
        }

        var linkSink = 0
        let linkBefore = benchMs(iterations: 5000) {
            for href in linkCases {
                if let p = legacyParseLoopbackHttpLink(href) { linkSink &+= p.port }
            }
        }
        let linkAfter = benchMs(iterations: 5000) {
            for href in linkCases {
                if let p = parseLoopbackHttpLink(href) { linkSink &+= p.port }
            }
        }
        print(String(format: "[3] parseLoopbackHttpLink (85k links):                  before=%.2f ms  after=%.2f ms  speedup=%.2fx", linkBefore, linkAfter, linkBefore / max(linkAfter, 0.001)))

        // ------------------------------------------------------------------
        // 4. L.interpolate & L.resolvePlurals UTF-8 Fast Path
        // ------------------------------------------------------------------
        let l10nCases: [(String, [String: Any])] = [
            ("{count} {count|task|tasks} running on {host}", ["count": 1, "host": "Mac Mini"]),
            ("{count} {count|task|tasks} running on {host}", ["count": 5, "host": "MacBook"]),
            ("正在处理 {name} 的 {count} 个任务（共 {total} 项）", ["name": "Pebble", "count": 3, "total": 12]),
            ("已连接至 {host} · 延迟 {ms}ms", ["host": "localhost:9380", "ms": 4]),
            ("Plain text with no placeholders at all", ["count": 2]),
            ("Nested {{count}} and unknown {missing} kept", ["count": 7]),
        ]
        for (tpl, vars) in l10nCases {
            let legacy = legacyInterpolate(tpl, vars: vars)
            let fast = L.interpolate(tpl, vars: vars)
            expect(legacy == fast, "L.interpolate parity for '\(tpl)' (legacy='\(legacy)' fast='\(fast)')")
        }
        expect(L.resolvePlurals("{n|item|items}", vars: ["n": 1]) == "item", "L.resolvePlurals singular")
        expect(L.resolvePlurals("{n|item|items}", vars: ["n": 3]) == "items", "L.resolvePlurals plural")

        var l10nSink = 0
        let l10nBefore = benchMs(iterations: 8000) {
            for (tpl, vars) in l10nCases { l10nSink &+= legacyInterpolate(tpl, vars: vars).utf8.count }
        }
        let l10nAfter = benchMs(iterations: 8000) {
            for (tpl, vars) in l10nCases { l10nSink &+= L.interpolate(tpl, vars: vars).utf8.count }
        }
        print(String(format: "[4] L.interpolate UTF-8 scan (48k calls):               before=%.2f ms  after=%.2f ms  speedup=%.2fx", l10nBefore, l10nAfter, l10nBefore / max(l10nAfter, 0.001)))

        // ------------------------------------------------------------------
        // 5. ChatErrorCard JSON Error Extraction + ASCII Whitespace Collapse
        // ------------------------------------------------------------------
        let errorPayloads = [
            #"API Error 429: {"error":{"message":"Rate limit reached for gpt-5.4 in organization org-123 on tokens per min.","type":"tokens","param":null,"code":"rate_limit_exceeded"}}"#,
            #"HTTP 502: {"detail":"Upstream gateway timed out while waiting for provider response","request_id":"req_88412a","headers":{"x-ratelimit":"0"}}"#,
            #"Failed: {"error":"invalid_grant","error_description":"Token has been expired or revoked."}"#,
            #"Server returned: {"status":500,"message":"Internal \"worker\" pool exhausted\nplease retry"}"#,
            "Command failed with exit status 1:\n   fatal:   unable to access   'https://example.com/repo.git':\n\tCould not resolve host: example.com   \n",
        ]
        for raw in errorPayloads {
            let parsed = parseChatErrorUncached(raw)
            expect(!parsed.summary.isEmpty, "parseChatErrorUncached non-empty for \(raw.prefix(24))")
            if raw.contains("{") {
                if let legacyJson = legacyExtractJsonErrorMessage(raw) {
                    expect(parsed.summary.contains(legacyCollapseWhitespace(legacyJson).prefix(20)), "parseChatErrorUncached matches legacy JSON extraction")
                }
            }
        }
        let unicodeEscJson = #"{"error":{"message":"Quota exceeded \u2014 retry later"}}"#
        let parsedUni = parseChatErrorUncached(unicodeEscJson)
        expect(parsedUni.summary.contains("Quota exceeded — retry later"), "ChatErrorCard unicode escape fallback parity")

        let routineFailedRaw = #"Routine "Disk Check" failed: opencode failed for bot "ops": context deadline exceeded (HTTP 504)"#
        let parsedRtFailed = parseChatErrorUncached(routineFailedRaw)
        expect(parsedRtFailed.routineKind == "failed", "ChatErrorCard routine failed kind")
        expect(parsedRtFailed.routineName == "Disk Check", "ChatErrorCard routine failed name")
        expect(parsedRtFailed.source == "opencode", "ChatErrorCard routine failed harness source")
        expect(parsedRtFailed.code == "HTTP 504", "ChatErrorCard routine failed HTTP code")
        expect(parsedRtFailed.summary == "context deadline exceeded", "ChatErrorCard routine failed summary")
        let routineHealedRaw = #"Auto-healed routine "Disk \"Root\" Check" after error: timed out after 600s"#
        let parsedRtHealed = parseChatErrorUncached(routineHealedRaw)
        expect(parsedRtHealed.routineKind == "auto_healed", "ChatErrorCard routine auto-healed kind")
        expect(parsedRtHealed.routineName == #"Disk "Root" Check"#, "ChatErrorCard routine auto-healed unescaped name")
        expect(parsedRtHealed.summary == "timed out after 600s", "ChatErrorCard routine auto-healed summary")
        let localizedReceipt = localizeRoutineReceiptText(routineHealedRaw) { key, vars in
            "\(key)|\(vars["name"] ?? "")|\(vars["summary"] ?? "")"
        }
        expect(localizedReceipt == #"chatErrorRoutineAutoHealed|Disk "Root" Check|timed out after 600s"#, "ChatErrorCard localizeRoutineReceiptText")
        expect(localizeRoutineReceiptText("All checks passed.") { key, _ in key } == "All checks passed.", "ChatErrorCard localizeRoutineReceiptText passthrough")

        var errSink = 0
        let errBefore = benchMs(iterations: 3000) {
            for raw in errorPayloads {
                let msg = legacyExtractJsonErrorMessage(raw) ?? raw
                errSink &+= legacyCollapseWhitespace(msg).utf8.count
            }
        }
        let errAfter = benchMs(iterations: 3000) {
            for raw in errorPayloads {
                errSink &+= parseChatErrorUncached(raw).summary.utf8.count
            }
        }
        print(String(format: "[5] ChatErrorCard JSON + whitespace (15k errors):       before=%.2f ms  after=%.2f ms  speedup=%.2fx", errBefore, errAfter, errBefore / max(errAfter, 0.001)))

        // ------------------------------------------------------------------
        // 6a. MacMenuBarPlanner.build & 6b. LiveActivityStatePlanner.aggregateActive
        // ------------------------------------------------------------------
        let bots: [BotStatus] = (0..<40).map { i in
            decodeJSON(BotStatus.self, #"{"id":"bot-\#(i)","name":"Bot \#(i)","model":"claude-sonnet-4-6","busy":\#(i % 9 == 0 ? "true" : "false")}"#)
        }
        var unreadMap: [String: Int] = [:]
        var toolsMap: [String: String] = [:]
        var lastMsgMap: [String: ChatMessage] = [:]
        var tasksMap: [String: [BotTask]] = [:]
        for i in 0..<40 {
            let id = "bot-\(i)"
            if i % 4 == 0 { unreadMap[id] = (i % 7) + 1 }
            if i % 9 == 0 { toolsMap[id] = "  edit_file  " }
            let ts = String(format: "2026-12-18T01:%02d:00Z", i % 60)
            lastMsgMap[id] = decodeJSON(ChatMessage.self, #"{"id":"m-\#(i)","role":"assistant","text":"ok","createdAt":"\#(ts)"}"#)
            if i == 5 {
                tasksMap[id] = [decodeJSON(BotTask.self, #"{"id":"t-5","botId":"\#(id)","kind":"worker","title":"Build","prompt":"build","status":"running"}"#)]
            }
        }
        let pinnedIds = ["bot-12", "bot-3", "bot-25"]
        let takeovers: [TakeoverRequest] = (0..<3).map { i in
            decodeJSON(TakeoverRequest.self, #"{"id":"to-\#(i)","target":"desk-\#(i)","botId":"bot-\#(i)","createdAt":"2026-12-18T01:00:0\#(i)Z"}"#)
        }
        let approvals: [PendingApproval] = (0..<8).map { i in
            decodeJSON(PendingApproval.self, #"{"id":"ap-\#(i)","botId":"bot-\#(i + 3)","toolName":"bash","summary":"rm -rf build","createdAt":"2026-12-18T01:01:0\#(i)Z"}"#)
        }
        let questions: [PendingQuestion] = (0..<5).map { i in
            decodeJSON(PendingQuestion.self, #"{"id":"q-\#(i)","botId":"bot-\#(i + 12)","title":"Proceed?","fields":[],"createdAt":"2026-12-18T01:02:0\#(i)Z"}"#)
        }
        let secrets: [PendingSecretRequest] = (0..<4).map { i in
            decodeJSON(PendingSecretRequest.self, #"{"id":"sec-\#(i)","botId":"bot-\#(i + 20)","label":"API Key","delivery":"env","createdAt":"2026-12-18T01:03:0\#(i)Z"}"#)
        }
        let desktops: [DesktopTarget] = (0..<6).map { i in
            decodeJSON(DesktopTarget.self, #"{"id":"desk-\#(i)","name":"Mac \#(i)","local":\#(i == 0 ? "true" : "false")}"#)
        }

        let resolveDesktop: (DesktopTarget) -> String = { $0.name ?? $0.id }
        let isSelfDesk: (String) -> Bool = { $0 == "desk-0" }

        let menuLegacy = legacyMacMenuBarBuild(
            bots: bots, unread: unreadMap, tools: toolsMap, lastMessages: lastMsgMap, tasks: tasksMap,
            pinnedIds: pinnedIds, approvals: approvals, questions: questions, secrets: secrets, takeovers: takeovers,
            desktopTargets: desktops, resolveDesktopName: resolveDesktop, isSelfControlDesktop: isSelfDesk,
            isConnected: true, connIsError: false, hostMode: "local", hostLink: "https://macmini.tail.ts.net",
            hostStatusState: "ok", hostDaemonError: "", failoverActive: false, canFailback: false, remoteFallbackName: "Remote"
        )
        let menuFast = MacMenuBarPlanner.build(
            bots: bots, unread: unreadMap, tools: toolsMap, lastMessages: lastMsgMap, tasks: tasksMap,
            pinnedIds: pinnedIds, approvals: approvals, questions: questions, secrets: secrets, takeovers: takeovers,
            desktopTargets: desktops, resolveDesktopName: resolveDesktop, isSelfControlDesktop: isSelfDesk,
            isConnected: true, connIsError: false, hostMode: "local", hostLink: "https://macmini.tail.ts.net",
            hostStatusState: "ok", hostDaemonError: "", failoverActive: false, canFailback: false, remoteFallbackName: "Remote"
        )
        expect(menuLegacy == menuFast, "MacMenuBarPlanner.build full snapshot parity")

        var menuSink = 0
        let menuBefore = benchMs(iterations: 3000) {
            let s = legacyMacMenuBarBuild(
                bots: bots, unread: unreadMap, tools: toolsMap, lastMessages: lastMsgMap, tasks: tasksMap,
                pinnedIds: pinnedIds, approvals: approvals, questions: questions, secrets: secrets, takeovers: takeovers,
                desktopTargets: desktops, resolveDesktopName: resolveDesktop, isSelfControlDesktop: isSelfDesk,
                isConnected: true, connIsError: false, hostMode: "local", hostLink: "https://macmini.tail.ts.net",
                hostStatusState: "ok", hostDaemonError: "", failoverActive: false, canFailback: false, remoteFallbackName: "Remote"
            )
            menuSink &+= s.attentionCount + s.bots.count
        }
        let menuAfter = benchMs(iterations: 3000) {
            let s = MacMenuBarPlanner.build(
                bots: bots, unread: unreadMap, tools: toolsMap, lastMessages: lastMsgMap, tasks: tasksMap,
                pinnedIds: pinnedIds, approvals: approvals, questions: questions, secrets: secrets, takeovers: takeovers,
                desktopTargets: desktops, resolveDesktopName: resolveDesktop, isSelfControlDesktop: isSelfDesk,
                isConnected: true, connIsError: false, hostMode: "local", hostLink: "https://macmini.tail.ts.net",
                hostStatusState: "ok", hostDaemonError: "", failoverActive: false, canFailback: false, remoteFallbackName: "Remote"
            )
            menuSink &+= s.attentionCount + s.bots.count
        }
        print(String(format: "[6a] MacMenuBarPlanner.build (40 bots, 3k builds):      before=%.2f ms  after=%.2f ms  speedup=%.2fx", menuBefore, menuAfter, menuBefore / max(menuAfter, 0.001)))

        var laInputs: [LiveActivityBotSnapshot] = []
        for i in 0..<25 {
            let phase = (i == 17 || i == 4) ? "approval" : "running"
            let started = 1_700_000_000.0 + Double((25 - i) * 13)
            laInputs.append(LiveActivityBotSnapshot(
                botId: String(format: "bot-%02d", i),
                botName: "Bot \(i)",
                botAvatar: nil,
                botColor: "#3366ff",
                phase: phase,
                statusText: "Working on step \(i)",
                startedAt: started,
                stepCount: i + 1,
                activeTaskCount: i % 3,
                queuedCount: i % 2,
                summary: "Summary \(i)",
                recentTools: ["read_file", "edit_file"]
            ))
        }
        let laLegacy = legacyAggregateActive(laInputs, now: 1_700_001_000.0)
        let laFast = LiveActivityStatePlanner.aggregateActive(laInputs, now: 1_700_001_000.0)
        expect(laLegacy == laFast, "LiveActivityStatePlanner.aggregateActive parity (25 bots)")
        expect(legacyAggregateActive([laInputs[0]], now: 1_700_001_000.0) == LiveActivityStatePlanner.aggregateActive([laInputs[0]], now: 1_700_001_000.0), "LiveActivityStatePlanner.aggregateActive parity (1 bot)")

        var laSink = 0
        let laBefore = benchMs(iterations: 15000) {
            if let s = legacyAggregateActive(laInputs, now: 1_700_001_000.0) { laSink &+= s.stepCount }
        }
        let laAfter = benchMs(iterations: 15000) {
            if let s = LiveActivityStatePlanner.aggregateActive(laInputs, now: 1_700_001_000.0) { laSink &+= s.stepCount }
        }
        print(String(format: "[6b] LiveActivityStatePlanner.aggregateActive (15k):    before=%.2f ms  after=%.2f ms  speedup=%.2fx", laBefore, laAfter, laBefore / max(laAfter, 0.001)))

        if mdSink == -1 && sseSink == -1 && linkSink == -1 && l10nSink == -1 && errSink == -1 && menuSink == -1 && laSink == -1 {
            print("unreachable")
        }
        print("Checks: \(checks), Failures: \(failures)")
        if failures > 0 { exit(1) }
    }
}
