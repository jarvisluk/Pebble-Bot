import Foundation

// Reproducible microbenchmark and correctness checks for Run 20261230a Apple client optimizations.
// Measures:
//   1. MessageForwardLogic.previewSnippet (20KB multi-line text, maxLen=180)
//   2. MessageForwardLogic.previewSnippet (short single-line text, maxLen=180)
//   3. MessageForwardLogic.resolveForwardedMessageParts (v2 structured fwd, 3 media items)
//   4. MessageForwardLogic.resolveForwardedMessageParts (v2 structured fwd, 12 media items)
//   5. resolveForwardedMessageParts (v2 structured fwd, text-only no media)
//   6. ChatMessage.isForwardable (typical message with leading text)
//
// Run with:
//   swiftc -O -j8 -parse-as-library \
//     apps/apple/Pebble/Models.swift \
//     apps/apple/Pebble/Voice/VoicePolishModels.swift \
//     apps/apple/Pebble/Store/StoreHelpers.swift \
//     apps/apple/Bench/Run20261230aPerfBench.swift \
//     -o /tmp/perf20261230a && /tmp/perf20261230a

import AppKit
typealias PlatformImage = NSImage
struct LANJoinRequestView: Identifiable, Codable, Equatable { var id: String }
struct MeshInviteUsedEvent: Codable, Equatable, Sendable { var inviteId: String }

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
    print(String(format: "%-58s %8.2f ms (iters=%d, sink=%d)", (label as NSString).utf8String!, dtMs, iters, sink))
}

private func makeMedia(id: String, mime: String = "image/png") -> MessageMedia {
    MessageMedia(id: id, kind: "image", url: "/media/\(id).png", mimeType: mime, name: "\(id).png", alt: nil, size: 1024)
}

@main
struct Run20261230aPerfBench {
    static func main() {
        // --- Correctness assertions ---
        // 1. previewSnippet edge cases
        precondition(MessageForwardLogic.previewSnippet("", maxLen: 180) == "")
        precondition(MessageForwardLogic.previewSnippet("   \r\n\t\n  ", maxLen: 180) == "")
        precondition(MessageForwardLogic.previewSnippet("hello", maxLen: 0) == "")
        precondition(MessageForwardLogic.previewSnippet("  line1  \r\n\r\n  line2\r  line3  ", maxLen: 180) == "line1 line2 line3")
        precondition(MessageForwardLogic.previewSnippet("abcdef", maxLen: 6) == "abcdef")
        precondition(MessageForwardLogic.previewSnippet("abcdefg", maxLen: 6) == "abcdef…")
        let cjkLine = "  第一行内容  \r\n  第二行内容  " // i18n:allow-cjk
        precondition(MessageForwardLogic.previewSnippet(cjkLine, maxLen: 5) == "第一行内容…") // i18n:allow-cjk
        precondition(MessageForwardLogic.previewSnippet(cjkLine, maxLen: 20) == "第一行内容 第二行内容") // i18n:allow-cjk

        // 2. resolveForwardedMessageParts edge cases
        let plainMsg = ChatMessage(id: "m1", role: "user", text: "hi")
        precondition(!MessageForwardLogic.resolveForwardedMessageParts(plainMsg).isStructured)

        let media3 = [makeMedia(id: "f1"), makeMedia(id: "f2"), makeMedia(id: "c1")]
        let fwdMsg3 = ChatMessage(
            id: "m2",
            role: "user",
            text: "legacy fallback",
            media: media3,
            forwardedFrom: MessageForwardedFrom(
                botId: "bot-a",
                botName: "Bot A",
                messageId: "orig-1",
                text: "  forwarded body  \n",
                mediaIds: [" f1 ", "", "f2"],
                comment: "  my comment  "
            )
        )
        var fwdMsg3Structured = fwdMsg3
        fwdMsg3Structured.forwardedFrom?.hasPayload = true
        let parts3 = MessageForwardLogic.resolveForwardedMessageParts(fwdMsg3Structured)
        precondition(parts3.isStructured)
        precondition(parts3.forwardedText == "forwarded body")
        precondition(parts3.commentText == "my comment")
        precondition(parts3.forwardedMedia.map(\.id) == ["f1", "f2"])
        precondition(parts3.commentMedia.map(\.id) == ["c1"])

        let media12 = (0..<12).map { makeMedia(id: "m\($0)") }
        let fwdMsg12 = ChatMessage(
            id: "m3",
            role: "user",
            text: "",
            media: media12,
            forwardedFrom: MessageForwardedFrom(
                botId: "bot-b",
                messageId: "orig-2",
                text: "multi-media forward",
                mediaIds: (0..<8).map { "m\($0)" },
                comment: "check these",
                hasPayload: true
            )
        )
        let parts12 = MessageForwardLogic.resolveForwardedMessageParts(fwdMsg12)
        precondition(parts12.forwardedMedia.count == 8 && parts12.commentMedia.count == 4)

        let fwdTextOnly = ChatMessage(
            id: "m4",
            role: "user",
            text: "",
            forwardedFrom: MessageForwardedFrom(
                botId: "bot-c",
                messageId: "orig-3",
                text: "only text",
                mediaIds: ["stale-id"],
                comment: "note",
                hasPayload: true
            )
        )
        let partsTextOnly = MessageForwardLogic.resolveForwardedMessageParts(fwdTextOnly)
        precondition(partsTextOnly.isStructured && partsTextOnly.forwardedMedia.isEmpty && partsTextOnly.commentMedia.isEmpty)

        // 3. isForwardable
        precondition(plainMsg.isForwardable)
        precondition(!ChatMessage(id: "m5", role: "user", text: "   \n\t  ").isForwardable)
        precondition(!ChatMessage(id: "local_1", role: "user", text: "hi").isForwardable)
        precondition(ChatMessage(id: "m6", role: "assistant", text: "", media: [makeMedia(id: "x")]).isForwardable)

        // --- Benchmarks ---
        let longFwdLine = "  Paragraph line with deployment details on mac-mini and predator node status check.  \r\n\r\n"
        let longFwd20K = String(repeating: longFwdLine, count: 230)
        measureMs("previewSnippet (20KB CRLF multi-line, maxLen=180)", iters: 400) {
            MessageForwardLogic.previewSnippet(longFwd20K, maxLen: 180).count
        }

        let shortLine = "  Quick status update from bot-alpha with no newlines.  "
        measureMs("previewSnippet (short single-line, maxLen=180)", iters: 10000) {
            MessageForwardLogic.previewSnippet(shortLine, maxLen: 180).count
        }

        measureMs("resolveForwardedMessageParts (3 media, structured)", iters: 10000) {
            let p = MessageForwardLogic.resolveForwardedMessageParts(fwdMsg3Structured)
            return p.forwardedMedia.count + p.commentMedia.count
        }

        measureMs("resolveForwardedMessageParts (12 media, structured)", iters: 5000) {
            let p = MessageForwardLogic.resolveForwardedMessageParts(fwdMsg12)
            return p.forwardedMedia.count + p.commentMedia.count
        }

        measureMs("resolveForwardedMessageParts (text-only, structured)", iters: 15000) {
            let p = MessageForwardLogic.resolveForwardedMessageParts(fwdTextOnly)
            return p.forwardedText.utf8.count + p.commentText.utf8.count
        }

        measureMs("ChatMessage.isForwardable (typical non-empty)", iters: 20000) {
            fwdMsg3Structured.isForwardable ? 1 : 0
        }
    }
}
