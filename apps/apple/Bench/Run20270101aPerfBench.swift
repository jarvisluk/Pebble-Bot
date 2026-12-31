import AppKit
import CryptoKit
import Foundation
import Observation
import SwiftUI

// Reproducible microbenchmark and correctness checks for Run 20270101a Apple client optimizations (pb-apple-01a).
// Measures:
//   1. MarkdownText.findSafeStreamingSplitIndex (600-line doc with large fenced code blocks)
//   2. MarkdownText.findSafeStreamingSplitIndex (400-line doc with $$ math and <details> blocks)
//   3. MarkdownText.findSafeStreamingSplitIndex (400-line prose & bullet lists)
//   4. MarkdownText.parseSegments (streaming incremental append over ~20KB mixed markdown)
//   5. deduplicateDurableMessagesByClientMsgId (200 durable messages, no duplicates)
//   6. mergeFetchedMessages (200 fetched + 200 current durable messages, no placeholders)
//   7. mergeCachedWithInMemory (200 cached + 200 in-memory durable messages, no placeholders)
//   8. MessageOutboxLogic.findFallbackMatchedLocalIndices (200 candidates vs 200 server, no placeholders)
//   9. sha256Hex(String) uncached distinct strings (10,000 hashes)
//
// Run with (under Mac Mini build queue lock):
//   lockf /tmp/mac-build-queue/compile.lock swiftc -O -j8 -parse-as-library \
//     apps/apple/Pebble/Theme.swift \
//     apps/apple/Pebble/PebbleCore.swift \
//     apps/apple/Pebble/Models.swift \
//     apps/apple/Pebble/Voice/VoicePolishModels.swift \
//     apps/apple/Pebble/Store/StoreHelpers.swift \
//     apps/apple/Pebble/Store/HubDerivedCache.swift \
//     apps/apple/Pebble/Store/ChatHistoryCache.swift \
//     apps/apple/Pebble/Store/MessageOutboxStore.swift \
//     apps/apple/Pebble/Markdown.swift \
//     apps/apple/Pebble/Markdown/MarkdownParser.swift \
//     apps/apple/Pebble/Markdown/MarkdownInline.swift \
//     apps/apple/Pebble/Markdown/MarkdownMath.swift \
//     apps/apple/Pebble/Markdown/WorkspaceLinkResolver.swift \
//     apps/apple/Pebble/PlatformMarkdownSelection.swift \
//     apps/apple/Bench/Run20270101aPerfBench.swift \
//     -o /tmp/perf20270101a && /tmp/perf20270101a

struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String }
struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }
struct IntranetDevicePickPrompt {
    struct Candidate: Identifiable { var id: String; var target: String; var port: Int; var deviceName: String; var title: String? }
    var botId: String; var port: Int; var path: String; var candidates: [Candidate]
}
struct DesktopTargetDescriptor: Equatable {
    var id: String; var canonicalId: String?; var local: Bool?; var virtual: Bool?; var selfControl: Bool?
}
struct BotListLayoutState: Equatable, Hashable {
    func resolve(bots: [BotStatus], lastTimestamps: [String: String], sortMode: BotSortMode, query: String) -> ResolvedBotList {
        ResolvedBotList(flattenedItems: [])
    }
}
enum BotSortMode: Equatable, Hashable { case recent }
struct ResolvedBotItem { var bot: BotStatus }
struct ResolvedBotList { var flattenedItems: [ResolvedBotItem] }
struct HubError: Error {
    static let codeDeviceGateAdminRequired = "device_gate_admin_required"
    static let codePeerProxyForbidden = "peer_proxy_forbidden"
    static let codeUnsupportedRemoteGateUpdate = "unsupported_remote_gate_update"
    var message: String
    var code: String = ""
    var status: Int = 0
    var isAttachmentExpired: Bool = false
    var missingMediaIds: [String]? = nil
}
enum PastedTextAttachmentPolicy {
    static func isPreviewableTextAttachment(name: String?, mimeType: String?, isImage: Bool) -> Bool { false }
    static func isMarkdownAttachment(name: String?, mimeType: String?) -> Bool { false }
}
enum ChatSpacingTier: Equatable { case tight, normal, loose }
enum ChatTimelineSpacingLogic {
    static func spacingBefore(entry: CachedTimelineEntry, previous: CachedTimelineEntry?) -> ChatSpacingTier { .normal }
}
enum PlatformAppearance {
    static let shared = Self.Inner()
    struct Inner { func resolvedDark(themePref: String) -> Bool { true } }
}
enum PushManager {
    static let shared = Self.Inner()
    struct Inner { func clearDeliveredNotifications(for botId: String) {} }
}
enum SyntaxHighlighter {
    static func highlight(_ code: String, language: String, palette: Palette) -> AttributedString { AttributedString(code) }
}
enum SharedJSONCodec {
    static func decode<T: Decodable>(_ type: T.Type, from data: Data) throws -> T {
        try JSONDecoder().decode(type, from: data)
    }
}

@Observable
final class HubStore {
    var bots: [BotStatus] = []
    var nodes: [NodeInfo] = []
    var desktopTargets: [DesktopTarget] = []
    var tasks: [String: [BotTask]] = [:]
    var ripples: [String: [Ripple]] = [:]
    var takeovers: [TakeoverRequest] = []
    var secrets: [PendingSecretRequest] = []
    var approvals: [PendingApproval] = []
    var questions: [PendingQuestion] = []
    var msgs: [String: [ChatMessage]] = [:]
    var last: [String: ChatMessage] = [:]
    var unread: [String: Int] = [:]
    var activeChat: String? = nil
    var effectiveVisibleActiveChatId: String? = nil
    var isAppActive: Bool = true
    var serverSupportsReadSync: Bool = false
    var botListLayout = BotListLayoutState()
    var botSortMode: BotSortMode = .recent
    var themePref: String = "dark"
    var botsRevision: UInt64 = 0
    var lastRevision: UInt64 = 0
    var nodesRevision: UInt64 = 0
    var desktopTargetsRevision: UInt64 = 0
    var tasksRevision: UInt64 = 0
    var ripplesRevision: UInt64 = 0
    var attentionRevision: UInt64 = 0
    var messageUpdateSeq: Int = 0
    var messageUpdatedVer: [String: Int] = [:]
    var derivedCache = HubDerivedCacheStore()
    var pendingIntranetPick: IntranetDevicePickPrompt? = nil
    func t(_ key: String, _ vars: [String: Any] = [:]) -> String { L.t(key, vars) }
    func showToast(_ msg: String) {}
    func routeLoopbackLink(_ loopback: ParsedLoopbackLink, botId: String, taskId: String?, messageRole: String?, originHost: String?, router: Router) {}
    func prehydrateBotFromCacheSync(_ botId: String) {}
    func refreshPresence() {}
    func handleVisibleActiveChatChanged(from: String?, to: String?) {}
    func projectedMessages(for botId: String) -> [ChatMessage] { msgs[botId] ?? [] }
    func showContextStatsInChat(for botId: String) -> Bool { false }
}
@Observable
final class Router {
    var selected: String? = nil
    func openStage(botId: String, tab: StageTab, replaceNew: Bool) {}
}
let enStrings: [String: String] = ["codeTag": "[code]", "mdDetails": "Details", "mdImageFallback": "[Image]", "mdImageFallbackAlt": "[Image: {alt}]"]
let zhStrings: [String: String] = ["codeTag": "[代码]", "mdDetails": "详情", "mdImageFallback": "[图片]", "mdImageFallbackAlt": "[图片：{alt}]"] // i18n:allow-cjk
typealias PlatformImage = NSImage
typealias PlatformColor = NSColor
func platformColorToHex(_ c: Color) -> String? { nil }
let platformIsTouch = false
let platformMinHitTarget: CGFloat = 28
func copyToClipboard(_ text: String) {}
enum PebbleMotion {
    static let fast: Animation = .easeOut(duration: 0.15)
    static func withMotion(_ animation: Animation, reduceMotion: Bool, _ body: () -> Void) { body() }
}
extension View {
    func hubBorderlessMenu() -> some View { self }
}
struct TableBlockView<Cell: View>: View {
    let headers: [String]
    let aligns: [MarkdownText.TableAlign]
    let rows: [[String]]
    let inlineBuilder: (String, Bool, Bool) -> Cell
    var body: some View { EmptyView() }
}
struct MarkdownImageView: View {
    let alt: String
    let urlString: String
    var body: some View { EmptyView() }
}
struct CodeCard: View, Equatable {
    let lang: String
    let code: String
    var body: some View { EmptyView() }
}
struct DetailsBlockView<Content: View>: View {
    let summary: String
    let initiallyOpen: Bool
    @ViewBuilder let content: () -> Content
    var body: some View { EmptyView() }
}
enum StageStateOps {
    static func fileTab(path: String) -> StageTab { StageTab(id: "file:\(path)", kind: .file, rawKind: "file", title: path, path: path) }
    static func basename(of path: String) -> String { (path as NSString).lastPathComponent }
    static func filesTab(title: String, path: String) -> StageTab { StageTab(id: "files:\(path)", kind: .files, rawKind: "files", title: title, path: path) }
    static func browserTab(target: String, port: Int, deviceName: String, title: String? = nil, path: String = "", botId: String? = nil, defaultTitle: String = "") -> StageTab { StageTab(id: "browser:\(target):\(port)", kind: .browser, rawKind: "browser", title: title ?? defaultTitle, path: path) }
}
enum ChatBubbleFold {
    static func shouldToggleOnPlainClick(clickCount: Int, hasModifier: Bool, hadSelectionBefore: Bool, hasSelectionAfter: Bool, clickedLink: Bool, dragDistance: Double) -> Bool { false }
}
enum AppFont {
    enum Role { case caption, secondary, body, cardTitle, title, hero }
    static let body: CGFloat = 14
    static func font(_ role: Role, weight: Font.Weight = .regular, design: Font.Design = .default) -> Font { .system(size: 14, weight: weight, design: design) }
    static func platformFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont { NSFont.systemFont(ofSize: 14, weight: weight) }
    static func platformMonospacedFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont { NSFont.monospacedSystemFont(ofSize: 13, weight: weight) }
    static func scaledPointSize(_ role: Role, for dynamicTypeSize: DynamicTypeSize) -> CGFloat { 14 }
}

private func nowNs() -> UInt64 {
    var ts = timespec()
    clock_gettime(CLOCK_MONOTONIC, &ts)
    return UInt64(ts.tv_sec) * 1_000_000_000 + UInt64(ts.tv_nsec)
}

private func measureMs(_ label: String, iters: Int, _ body: () -> Int) {
    _ = body() // warmup
    let t0 = nowNs()
    var sink = 0
    for _ in 0..<iters {
        sink &+= body()
    }
    let dtMs = Double(nowNs() - t0) / 1_000_000.0
    print(String(format: "%-62s %8.2f ms (iters=%d, sink=%d)", (label as NSString).utf8String!, dtMs, iters, sink))
}

@main
struct Run20270101aPerfBench {
    static func main() {
        L.lang = "en"
        MarkdownText.clearCaches()

        // Fixture 1: 600-line markdown with large fenced code blocks (~35KB)
        var codeDocLines: [String] = []
        for blk in 0..<6 {
            codeDocLines.append("## Section \(blk)")
            codeDocLines.append("")
            codeDocLines.append("Some explanatory prose for block \(blk) with **bold** and `inline`.")
            codeDocLines.append("")
            codeDocLines.append("```swift")
            for ln in 0..<90 {
                codeDocLines.append("    let value_\(blk)_\(ln) = computeThing(input: \(ln), flag: \(ln % 2 == 0))")
            }
            codeDocLines.append("```")
            codeDocLines.append("")
        }
        let codeDoc = codeDocLines.joined(separator: "\n")

        // Fixture 2: 400-line markdown with $$ math and <details> blocks
        var mdBlockLines: [String] = []
        for blk in 0..<8 {
            mdBlockLines.append("$$")
            for ln in 0..<20 {
                mdBlockLines.append("x_{\(ln)} + y_{\(blk)} = \\frac{\(ln)}{k+1}")
            }
            mdBlockLines.append("$$")
            mdBlockLines.append("")
            mdBlockLines.append("<details open>")
            mdBlockLines.append("<summary>Trace \(blk)</summary>")
            for ln in 0..<25 {
                mdBlockLines.append("step \(ln): checked invariant ok")
            }
            mdBlockLines.append("</details>")
            mdBlockLines.append("")
        }
        let mathDetailsDoc = mdBlockLines.joined(separator: "\n")

        // Fixture 3: 400-line prose + bullet lists
        var proseLines: [String] = []
        for i in 0..<400 {
            if i % 10 == 0 {
                proseLines.append("")
            } else {
                proseLines.append("- Item \(i): quick brown fox jumps over the lazy dog in benchmark.")
            }
        }
        let proseDoc = proseLines.joined(separator: "\n")

        // Correctness checks for findSafeStreamingSplitIndex
        let openFenceDoc = "intro paragraph\n\n```swift\nlet a = 1\nlet b = 2\n\nstill in fence\n"
        let openFenceSplit = MarkdownText.findSafeStreamingSplitIndex(in: openFenceDoc, from: openFenceDoc.startIndex)
        precondition(String(openFenceDoc[..<openFenceSplit]) == "intro paragraph\n\n", "open fence split mismatch")

        let closedFenceDoc = "intro\n\n```swift\nlet a = 1\n```\n\nafter\n"
        let closedFenceSplit = MarkdownText.findSafeStreamingSplitIndex(in: closedFenceDoc, from: closedFenceDoc.startIndex)
        precondition(String(closedFenceDoc[..<closedFenceSplit]) == "intro\n\n```swift\nlet a = 1\n```\n\n", "closed fence split mismatch")

        let openMathDoc = "before\n\n$$\na + b\n\nc + d\n"
        let openMathSplit = MarkdownText.findSafeStreamingSplitIndex(in: openMathDoc, from: openMathDoc.startIndex)
        precondition(String(openMathDoc[..<openMathSplit]) == "before\n\n", "open math split mismatch")

        let openDetailsDoc = "head\n\n<details>\n<summary>S</summary>\nbody\n\nmore\n"
        let openDetailsSplit = MarkdownText.findSafeStreamingSplitIndex(in: openDetailsDoc, from: openDetailsDoc.startIndex)
        precondition(String(openDetailsDoc[..<openDetailsSplit]) == "head\n\n", "open details split mismatch")

        let closedDetailsDoc = "head\n\n<details open>\n<summary>S</summary>\nbody\n</details>\n\ntail"
        let closedDetailsSplit = MarkdownText.findSafeStreamingSplitIndex(in: closedDetailsDoc, from: closedDetailsDoc.startIndex)
        precondition(String(closedDetailsDoc[..<closedDetailsSplit]) == "head\n\n<details open>\n<summary>S</summary>\nbody\n</details>\n\n", "closed details split mismatch")

        // Streaming chunk prefixes for Fixture 1 (last 10KB arriving in 256B chunks)
        let streamPrefixLen = max(0, codeDoc.utf8.count - 8192)
        var streamSnapshots: [String] = []
        var offset = streamPrefixLen
        while offset <= codeDoc.utf8.count {
            let idx = codeDoc.utf8.index(codeDoc.utf8.startIndex, offsetBy: offset)
            streamSnapshots.append(String(codeDoc[..<idx]))
            offset += 256
        }

        // ChatHistoryCache fixtures: 200 durable messages
        let durable200: [ChatMessage] = (0..<200).map { i in
            ChatMessage(
                id: "msg_\(String(format: "%04d", i))",
                role: i % 2 == 0 ? "user" : "assistant",
                text: "Message payload number \(i) for hydration benchmark",
                createdAt: String(format: "2027-01-01T00:%02d:%02dZ", (i / 60) % 60, i % 60),
                clientMsgId: i % 2 == 0 ? "cid_\(i)" : nil
            )
        }
        let fetched200 = durable200
        let preFetchIds200 = Set(durable200.map(\.id))

        // Correctness check for mergeFetchedMessages / findFallbackMatchedLocalIndices
        let dedupOut = deduplicateDurableMessagesByClientMsgId(durable200)
        precondition(dedupOut.count == 200, "dedup count mismatch")
        let mergeOut = mergeFetchedMessages(fetched: fetched200, current: durable200, preFetchIds: preFetchIds200)
        precondition(mergeOut.messages.count == 200 && !mergeOut.hasConcurrentDurableChange, "mergeFetched mismatch")
        let cacheMergeOut = mergeCachedWithInMemory(cached: durable200, inMemory: durable200)
        precondition(cacheMergeOut.messages.count == 200 && !cacheMergeOut.dirty, "mergeCachedWithInMemory mismatch")
        let fallbackEmpty = MessageOutboxLogic.findFallbackMatchedLocalIndices(candidates: durable200, againstServerMessages: fetched200)
        precondition(fallbackEmpty.isEmpty, "expected no fallback matches for durable messages")

        // Synthetic placeholder fallback test
        let sendingLocal = ChatMessage(
            id: "local-send-1",
            role: "user",
            text: "hello fallback",
            createdAt: "2027-01-01T00:10:00Z",
            sendStatus: .sending
        )
        let remoteEcho = ChatMessage(
            id: "srv-echo-1",
            role: "user",
            text: "hello fallback",
            createdAt: "2027-01-01T00:10:01Z"
        )
        let fallbackHit = MessageOutboxLogic.findFallbackMatchedLocalIndices(candidates: [sendingLocal], againstServerMessages: [remoteEcho])
        precondition(fallbackHit == [0], "expected fallback match for sending placeholder")

        // Uncached sha256 strings
        let hashInputs: [String] = (0..<2000).map { "bot_scope_key_\($0)_payload_identifier" }

        print("Run 20270101a Apple Client Microbenchmark (pb-apple-01a)")
        print(String(repeating: "-", count: 100))

        measureMs("findSafeStreamingSplitIndex (600-line fenced code)", iters: 500) {
            let idx = MarkdownText.findSafeStreamingSplitIndex(in: codeDoc, from: codeDoc.startIndex)
            return codeDoc.utf8.distance(from: codeDoc.startIndex, to: idx)
        }
        measureMs("findSafeStreamingSplitIndex (400-line math+details)", iters: 500) {
            let idx = MarkdownText.findSafeStreamingSplitIndex(in: mathDetailsDoc, from: mathDetailsDoc.startIndex)
            return mathDetailsDoc.utf8.distance(from: mathDetailsDoc.startIndex, to: idx)
        }
        measureMs("findSafeStreamingSplitIndex (400-line prose+bullets)", iters: 500) {
            let idx = MarkdownText.findSafeStreamingSplitIndex(in: proseDoc, from: proseDoc.startIndex)
            return proseDoc.utf8.distance(from: proseDoc.startIndex, to: idx)
        }
        measureMs("parseSegments streaming (last 8KB in 256B chunks)", iters: 25) {
            MarkdownText.clearCaches()
            var total = 0
            for snap in streamSnapshots {
                total &+= MarkdownText.parseSegments(snap, useCache: false).blocks.count
            }
            return total
        }
        measureMs("deduplicateDurableMessagesByClientMsgId (200 msgs)", iters: 2000) {
            deduplicateDurableMessagesByClientMsgId(durable200).count
        }
        measureMs("mergeFetchedMessages (200 durable, no placeholders)", iters: 1000) {
            mergeFetchedMessages(fetched: fetched200, current: durable200, preFetchIds: preFetchIds200).messages.count
        }
        measureMs("mergeCachedWithInMemory (200 durable, no placeholders)", iters: 1000) {
            mergeCachedWithInMemory(cached: durable200, inMemory: durable200).messages.count
        }
        measureMs("findFallbackMatchedLocalIndices (200 durable, 0 ph)", iters: 2000) {
            MessageOutboxLogic.findFallbackMatchedLocalIndices(candidates: durable200, againstServerMessages: fetched200).count
        }
        measureMs("sha256Hex(String) (2000 distinct keys, cached=2nd)", iters: 5) {
            var acc = 0
            for s in hashInputs {
                acc &+= sha256Hex(s).utf8.count
            }
            return acc
        }
    }
}
