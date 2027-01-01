import AppKit
import CryptoKit
import Foundation
import Observation
import SwiftUI

// Compile & run standalone from repo root (under Mac Mini build queue lock):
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
//     apps/apple/Tests/AppleClientPerfR19Tests.swift \
//     -o /tmp/apple_perf_r19_tests && /tmp/apple_perf_r19_tests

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
    let headers: [String]; let aligns: [MarkdownText.TableAlign]; let rows: [[String]]; let inlineBuilder: (String, Bool, Bool) -> Cell
    var body: some View { EmptyView() }
}
struct MarkdownImageView: View { let alt: String; let urlString: String; var body: some View { EmptyView() } }
struct CodeCard: View, Equatable { let lang: String; let code: String; var body: some View { EmptyView() } }
struct DetailsBlockView<Content: View>: View {
    let summary: String; let initiallyOpen: Bool; @ViewBuilder let content: () -> Content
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

private var passed = 0
private func expect(_ cond: Bool, _ msg: String, line: Int = #line) {
    if !cond {
        fputs("FAIL [line \(line)]: \(msg)\n", stderr)
        exit(1)
    }
    passed += 1
}

@main
struct AppleClientPerfR19Tests {
    static func main() {
        L.lang = "en"
        MarkdownText.clearCaches()

        // 1. findSafeStreamingSplitIndex byte-scanner edge cases
        let fenceCases: [(String, String)] = [
            ("p\n\n```swift\na\n\nb\n", "p\n\n"),
            ("p\n\n````md\n```\ninside\n````\n\nafter\n", "p\n\n````md\n```\ninside\n````\n\n"),
            ("p\n\n~~~\nx\n\ny\n~~~\n\nz", "p\n\n~~~\nx\n\ny\n~~~\n\n"),
            ("p\n\n$$x+1$$\n\ntail\n", "p\n\n$$x+1$$\n\n"),
            ("p\n\n$$\nx+1\n\ny+2\n", "p\n\n"),
            ("p\n\n$$\nx+1\n$$\n\ntail\n", "p\n\n$$\nx+1\n$$\n\n"),
            ("p\n\n<DETAILS OPEN>\n<summary>T</summary>\n\ninner\n", "p\n\n"),
            ("p\n\n<details   open  >\n<summary>T</summary>\ninner\n</DETAILS>\n\ntail", "p\n\n<details   open  >\n<summary>T</summary>\ninner\n</DETAILS>\n\n"),
            ("p\n\n<details><summary>T</summary>x</details>\n\ntail", "p\n\n<details><summary>T</summary>x</details>\n\n"),
            // Non-ASCII whitespace fallback (U+3000 ideographic space)
            ("p\n\n\u{3000}```swift\nlet a = 1\n\nstill\n", "p\n\n"),
            ("p\n\n\u{3000}\nnext", "p\n\n\u{3000}\n"),
        ]
        for (doc, expectedPrefix) in fenceCases {
            let idx = MarkdownText.findSafeStreamingSplitIndex(in: doc, from: doc.startIndex)
            let got = String(doc[..<idx])
            expect(got == expectedPrefix, "split mismatch for \(doc.debugDescription): got \(got.debugDescription), expected \(expectedPrefix.debugDescription)")
        }

        // Streaming parse equivalence with full parse
        let mixedDoc = "Intro\n\n```swift\nlet x = 1\nlet y = 2\n```\n\n$$\na + b\n$$\n\n<details open>\n<summary>More</summary>\nBody line\n</details>\n\nDone."
        let fullBlocks = MarkdownText.parseSegments(mixedDoc, useCache: true).blocks
        MarkdownText.clearCaches()
        for cut in stride(from: 10, to: mixedDoc.utf8.count, by: 17) {
            let idx = mixedDoc.utf8.index(mixedDoc.utf8.startIndex, offsetBy: cut)
            _ = MarkdownText.parseSegments(String(mixedDoc[..<idx]), useCache: false)
        }
        let streamFinal = MarkdownText.parseSegments(mixedDoc, useCache: false).blocks
        expect(streamFinal == fullBlocks, "streaming parse result must match full parse")

        // 2. findFallbackMatchedLocalIndices (0 ph, sending-only, failed-only, sending+failed priority)
        let durable = [
            ChatMessage(id: "s1", role: "user", text: "hi", createdAt: "2027-01-01T00:00:01Z"),
            ChatMessage(id: "s2", role: "assistant", text: "yo", createdAt: "2027-01-01T00:00:02Z"),
        ]
        expect(MessageOutboxLogic.findFallbackMatchedLocalIndices(candidates: durable, againstServerMessages: durable).isEmpty, "0 placeholders must return empty")

        let sendPh = ChatMessage(id: "local-1", role: "user", text: "same text", createdAt: "2027-01-01T00:01:00Z", sendStatus: .sending)
        let failPh = ChatMessage(id: "local-2", role: "user", text: "same text", createdAt: "2027-01-01T00:01:02Z", sendStatus: .failed)
        let remote1 = ChatMessage(id: "srv-1", role: "user", text: "same text", createdAt: "2027-01-01T00:01:01Z")
        expect(MessageOutboxLogic.findFallbackMatchedLocalIndices(candidates: [sendPh], againstServerMessages: [remote1]) == [0], "sending-only should match")
        expect(MessageOutboxLogic.findFallbackMatchedLocalIndices(candidates: [failPh], againstServerMessages: [remote1], preExistingServerIds: ["srv-1"]).isEmpty, "failed-only must respect preExistingServerIds")
        expect(MessageOutboxLogic.findFallbackMatchedLocalIndices(candidates: [failPh, sendPh], againstServerMessages: [remote1]) == [1], "sending must claim server echo before failed")

        // 3. deduplicateDurableMessagesByClientMsgId
        let dupA = ChatMessage(id: "m1", role: "user", text: "hello", clientMsgId: "cid-1")
        let dupB = ChatMessage(id: "m2", role: "user", text: "hello", steered: true, botReadAt: "2027-01-01T00:02:00Z", clientMsgId: " cid-1 ")
        let deduped = deduplicateDurableMessagesByClientMsgId([dupA, dupB])
        expect(deduped.count == 1, "expected 1 deduped message")
        expect(deduped[0].botReadAt == "2027-01-01T00:02:00Z" && deduped[0].steered == true, "expected metadata merge on dedupe")

        // 4. mergeFetchedMessages & mergeCachedWithInMemory
        let m1 = ChatMessage(id: "m1", role: "user", text: "a", createdAt: "2027-01-01T00:00:01Z", clientMsgId: "c1")
        let m2 = ChatMessage(id: "m2", role: "assistant", text: "b", createdAt: "2027-01-01T00:00:02Z")
        let merged = mergeFetchedMessages(fetched: [m1, m2], current: [m1, m2], preFetchIds: ["m1", "m2"])
        expect(merged.messages.count == 2 && !merged.hasConcurrentDurableChange, "clean mergeFetched mismatch")

        let cacheClean = mergeCachedWithInMemory(cached: [m1, m2], inMemory: [m1, m2])
        expect(cacheClean.messages.count == 2 && !cacheClean.dirty, "clean mergeCachedWithInMemory mismatch")

        let m2Updated = ChatMessage(id: "m2", role: "assistant", text: "b updated", createdAt: "2027-01-01T00:00:02Z")
        let cacheDirty = mergeCachedWithInMemory(cached: [m1, m2], inMemory: [m1, m2Updated])
        expect(cacheDirty.dirty && cacheDirty.messages[1].text == "b updated", "dirty mergeCachedWithInMemory mismatch")

        // 5. sha256Hex(String) matches CryptoKit SHA256(Data(s.utf8))
        let hexMap: [UInt8] = Array("0123456789abcdef".utf8)
        func refSha256(_ s: String) -> String {
            let d = SHA256.hash(data: Data(s.utf8))
            var bytes = [UInt8](repeating: 0, count: 64)
            var i = 0
            for b in d {
                bytes[i] = hexMap[Int(b >> 4)]
                bytes[i + 1] = hexMap[Int(b & 0x0F)]
                i += 2
            }
            return String(decoding: bytes, as: UTF8.self)
        }
        for s in ["", "hello", "scope::bot-123", "作用域::中文机器人"] { // i18n:allow-cjk
            expect(sha256Hex(s) == refSha256(s), "sha256Hex mismatch for \(s)")
        }

        print("AppleClientPerfR19Tests: ALL \(passed) CHECKS PASSED")
    }
}
