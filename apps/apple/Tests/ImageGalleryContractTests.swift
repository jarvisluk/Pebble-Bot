import Foundation
#if canImport(AppKit)
import AppKit
typealias PlatformImage = NSImage
#elseif canImport(UIKit)
import UIKit
typealias PlatformImage = UIImage
#endif

let enStrings: [String: String] = [:]
let zhStrings: [String: String] = [:]

@main
enum ImageGalleryContractTests {
    private static var passed = 0
    private static var failed = 0

    private static func expect(_ condition: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) {
        if condition {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n", stderr)
        }
    }

    private static func expectEqual<T: Equatable>(
        _ actual: T,
        _ expected: T,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        if actual == expected {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr)
        }
    }

    private static func expectClose(
        _ actual: Double,
        _ expected: Double,
        tolerance: Double = 0.001,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        if abs(actual - expected) <= tolerance {
            passed += 1
        } else {
            failed += 1
            fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected) (+/-\(tolerance))\n  actual:   \(actual)\n", stderr)
        }
    }

    private static func makeMessage(
        id: String,
        role: String,
        turn: Int? = nil,
        text: String? = nil,
        media: [MessageMedia]? = nil,
        createdAt: String? = nil,
        sendStatus: MessageSendStatus? = nil
    ) -> ChatMessage {
        ChatMessage(
            id: id,
            botId: "bot-1",
            sessionId: "sess-1",
            turn: turn,
            role: role,
            from: nil,
            to: nil,
            text: text,
            media: media,
            stage: nil,
            createdAt: createdAt,
            tools: nil,
            durationMs: nil,
            costUsd: nil,
            contextTokens: nil,
            cacheReadTokens: nil,
            cacheWriteTokens: nil,
            cacheHitRate: nil,
            rotation: nil,
            sendStatus: sendStatus
        )
    }

    static func main() {
        testMessageMediaIsImage()
        testMarkdownImageExtractionAndFileNames()
        testCrossMessageGalleryOrderingAndIndices()
        testTaskStreamAndStagedGalleryBuilding()
        testZoomPanAndIndexBoundaries()
        testCachePolicyAndMarkdownFastPath()

        print("ImageGalleryContractTests: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }

    private static func testMessageMediaIsImage() {
        let explicitImage = MessageMedia(id: "m1", kind: "image", url: "/api/media/m1")
        let fileWithMime = MessageMedia(id: "m2", kind: "file", url: "/api/media/m2", mimeType: "image/png; charset=binary", name: "shot.png")
        let fileWithHeicExt = MessageMedia(id: "m3", kind: "file", url: "/api/media/m3", mimeType: "application/octet-stream", name: "IMG_001.HEIC")
        let fileWithWebpUrl = MessageMedia(id: "m4", kind: "file", url: "/api/media/chart.webp?v=2")
        let pdfFile = MessageMedia(id: "m5", kind: "file", url: "/api/media/m5", mimeType: "application/pdf", name: "spec.pdf")
        let textFile = MessageMedia(id: "m6", kind: "file", url: "/api/media/m6", mimeType: "text/plain", name: "notes.txt")
        let svgFile = MessageMedia(id: "m7", kind: "file", url: "/api/media/m7", mimeType: "image/svg+xml", name: "logo.svg")

        expect(explicitImage.isImage, "kind=image is image")
        expect(fileWithMime.isImage, "file with image/png mime is image")
        expect(fileWithHeicExt.isImage, "file with uppercase HEIC extension is image")
        expect(fileWithWebpUrl.isImage, "file with webp url extension is image")
        expect(!pdfFile.isImage, "pdf is not image")
        expect(!textFile.isImage, "plain text is not image")
        expect(!svgFile.isImage, "svg is excluded from raster image gallery")
    }

    private static func testMarkdownImageExtractionAndFileNames() {
        let md = [
            "Intro ![first](https://example.com/path/a.png \"title\") and `![inlineCode](https://example.com/inline.png)`",
            "```markdown",
            "![fenced](https://example.com/fenced.png)",
            "```",
            "Auth ![media](/api/media/img_1) and wrapped ![wrap](<https://cdn.example.com/chart%201.jpg>)",
            "Unsafe ![xss](javascript:alert(1)) ![trav](/api/media/../secret.png) ![rel](local.png)"
        ].joined(separator: "\n")

        let extracted = ImageGalleryBuilder.extractMarkdownImages(from: md)
        expectEqual(extracted.count, 3, "extracts only safe non-code markdown images")
        if extracted.count == 3 {
            expectEqual(extracted[0].url, "https://example.com/path/a.png", "strips title from markdown image target")
            expectEqual(extracted[0].alt, "first", "extracts first alt")
            expectEqual(extracted[1].url, "/api/media/img_1", "extracts internal /api/media path")
            expectEqual(extracted[1].alt, "media", "extracts second alt")
            expectEqual(extracted[2].url, "https://cdn.example.com/chart%201.jpg", "unwraps angle-bracketed url")
            expectEqual(extracted[2].alt, "wrap", "extracts third alt")
        }

        expect(!ImageGalleryBuilder.isSafeMarkdownImageURL(""), "empty url rejected")
        expect(!ImageGalleryBuilder.isSafeMarkdownImageURL("javascript:alert(1)"), "javascript url rejected")
        expect(!ImageGalleryBuilder.isSafeMarkdownImageURL("/api/media/../a.png"), "path traversal rejected")
        expect(ImageGalleryBuilder.isSafeMarkdownImageURL("/api/media/ok_1"), "internal media path accepted")
        expect(ImageGalleryBuilder.isSafeMarkdownImageURL("https://example.com/x.png"), "https url accepted")

        expectEqual(
            ImageGalleryBuilder.deriveFileName(url: "https://cdn.example.com/chart%201.jpg?token=1#frag", name: nil, fallback: "Image"),
            "chart 1.jpg",
            "derives percent-decoded filename from url"
        )
        expectEqual(
            ImageGalleryBuilder.deriveFileName(url: "/api/media", name: nil, fallback: "Image"),
            "Image",
            "falls back when last path component is generic media"
        )
        expectEqual(
            ImageGalleryBuilder.deriveFileName(url: "/api/media/raw", name: "  diagram.png  ", fallback: "Image"),
            "diagram.png",
            "prefers trimmed explicit filename"
        )
    }

    private static func testCrossMessageGalleryOrderingAndIndices() {
        let earlierUser = makeMessage(
            id: "msg-1",
            role: "user",
            turn: 1,
            text: "Uploaded ![dup](/api/media/shared.png)",
            media: [
                MessageMedia(id: "u1", kind: "image", url: "/api/media/u1", mimeType: "image/png", name: "u1.png"),
                MessageMedia(id: "f1", kind: "file", url: "/api/media/f1", mimeType: "application/pdf", name: "spec.pdf")
            ],
            createdAt: "2026-12-30T10:01:00Z"
        )
        let laterAssistant = makeMessage(
            id: "msg-2",
            role: "assistant",
            turn: 1,
            text: "Plot ![plot](https://example.com/plot.png) and shared ![dup](/api/media/shared.png)",
            media: [
                MessageMedia(id: "b1", kind: "file", url: "/api/media/b1", mimeType: "image/jpeg", name: "export.jpg")
            ],
            createdAt: "2026-12-30T10:02:00Z"
        )
        let sameTurnAgentReply = makeMessage(
            id: "msg-1b",
            role: "agent_reply",
            turn: 1,
            text: "Trace ![trace](/api/media/trace.png)",
            media: nil,
            createdAt: "2026-12-30T10:02:01Z"
        )
        let localPending = makeMessage(
            id: "local_3",
            role: "user",
            turn: 2,
            text: nil,
            media: [
                MessageMedia(id: "p1", kind: "image", url: "/api/media/p1", mimeType: "image/png", name: "pending.png")
            ],
            createdAt: "2026-12-30T10:03:00Z",
            sendStatus: .sending
        )

        let ordered = orderMessagesForDisplay([earlierUser, laterAssistant, sameTurnAgentReply, localPending])
        expectEqual(
            ordered.map(\.id),
            ["msg-1", "msg-1b", "msg-2", "local_3"],
            "orderMessagesForDisplay places same-turn agent_reply ahead of assistant"
        )

        let gallery = ImageGalleryBuilder.build(messages: ordered, allowForward: true, fallbackName: "Image")
        expectEqual(
            gallery.map(\.id),
            ["media:msg-1:u1", "md:msg-1:0", "md:msg-1b:0", "media:msg-2:b1", "md:msg-2:0", "md:msg-2:1", "media:local_3:p1"],
            "cross-message gallery preserves display order and media-before-markdown order"
        )
        expect(gallery[0].canForward, "committed user media can forward when allowForward=true")
        expect(gallery[1].requiresAuth, "internal markdown image requires auth")
        expectEqual(gallery[1].thumbURL, "/api/media/shared.png?thumb=480", "internal markdown image gets thumbURL")
        expect(!gallery[2].canForward, "agent_reply inline image is not forwardable")
        expect(!gallery[4].requiresAuth, "external https markdown image does not require auth")
        expect(!gallery[6].canForward, "local outbox placeholder cannot forward")

        let noForwardGallery = ImageGalleryBuilder.build(messages: ordered, allowForward: false, fallbackName: "Image")
        expect(noForwardGallery.allSatisfy { !$0.canForward }, "allowForward=false disables forwarding on all items")

        expectEqual(
            ImageGalleryBuilder.index(in: gallery, for: MessageMedia(id: "b1", kind: "file", url: "/api/media/b1")),
            3,
            "resolves index by mediaId"
        )
        expectEqual(
            ImageGalleryBuilder.index(in: gallery, for: MessageMedia(id: "", kind: "image", url: "/api/media/p1"), messageId: "local_3"),
            6,
            "falls back to messageId + url when mediaId is empty"
        )
        expectEqual(
            ImageGalleryBuilder.index(in: gallery, forURL: "/api/media/shared.png", messageId: "msg-2"),
            5,
            "disambiguates duplicate markdown image URLs by messageId"
        )
        expectEqual(
            ImageGalleryBuilder.index(in: gallery, forURL: "/api/media/shared.png"),
            1,
            "matches first occurrence when messageId is omitted"
        )
        expectEqual(
            ImageGalleryBuilder.index(in: gallery, forURL: "https://example.com/missing.png"),
            nil,
            "returns nil when url is absent"
        )
    }

    private static func testTaskStreamAndStagedGalleryBuilding() {
        let taskItems: [TaskStreamItem] = [
            .steps(id: "st-1", tools: ["shell"], entries: [], createdAt: nil),
            .user(
                id: "tu-1",
                text: "Check ![in](/api/media/task_in.png)",
                media: [
                    MessageMedia(id: "tm1", kind: "image", url: "/api/media/tm1", mimeType: "image/png", name: "tm1.png"),
                    MessageMedia(id: "tf1", kind: "file", url: "/api/media/tf1", mimeType: "text/plain", name: "log.txt")
                ],
                createdAt: nil,
                delegated: false,
                steered: false,
                botReadAt: ""
            ),
            .assistant(
                id: "ta-1",
                text: "Result ![out](https://example.com/out.webp)",
                media: [],
                createdAt: nil
            ),
            .error(id: "te-1", text: "boom", createdAt: nil)
        ]

        let taskGallery = ImageGalleryBuilder.build(taskItems: taskItems, fallbackName: "Image")
        expectEqual(taskGallery.map(\.id), ["media:tu-1:tm1", "md:tu-1:0", "md:ta-1:0"], "task stream builds images and skips non-images/steps/errors")
        expect(taskGallery.allSatisfy { !$0.canForward }, "task stream images disable forwarding")

        let staged: [PendingAttachment] = [
            PendingAttachment(id: "s1", name: "paste.png", isImage: true, mimeType: "image/png", media: nil, imageData: nil, uploadData: Data([1, 2, 3])),
            PendingAttachment(id: "s2", name: "notes.txt", isImage: false, mimeType: "text/plain", media: nil, imageData: nil, uploadData: Data([4])),
            PendingAttachment(
                id: "s3",
                name: "uploaded.jpg",
                isImage: false,
                mimeType: "image/jpeg",
                media: MessageMedia(id: "m9", kind: "file", url: "/api/media/m9", mimeType: "image/jpeg", name: "uploaded.jpg"),
                imageData: nil
            ),
            PendingAttachment(id: "s4", name: "empty.png", isImage: true, mimeType: "image/png", media: nil, imageData: nil, uploadData: nil)
        ]
        let stagedGallery = ImageGalleryBuilder.build(pendingAttachments: staged, fallbackName: "Image")
        expectEqual(stagedGallery.map(\.id), ["staged:s1", "staged:s3"], "staged gallery includes local bytes and uploaded image media, skips non-images and empty placeholders")
        expect(stagedGallery.allSatisfy { !$0.canForward }, "staged images cannot forward")
        expectEqual(stagedGallery[0].sourceKind, .composerStaged, "staged item sourceKind")
        expectEqual(stagedGallery[1].url, "/api/media/m9", "staged uploaded media retains url")
        expect(stagedGallery[1].requiresAuth, "staged internal media requires auth")
    }

    private static func testCachePolicyAndMarkdownFastPath() {
        let items = (0..<6).map { i in
            ImageGalleryItem(
                id: "item-\(i)",
                sourceKind: .messageMedia,
                url: "/api/media/\(i).png",
                thumbURL: nil,
                localData: nil,
                localPreviewImage: nil,
                fileName: "\(i).png",
                mimeType: "image/png",
                alt: nil,
                requiresAuth: true,
                mediaId: "\(i)",
                messageId: "m-\(i)",
                canForward: false
            )
        }
        let keep = ImageGalleryCachePolicy.retainedItemIDs(items: items, currentIndex: 2, radius: 1)
        expectEqual(keep, Set(["item-1", "item-2", "item-3"]), "retained window is current +/- 1")

        var states = Dictionary(uniqueKeysWithValues: items.map { ($0.id, "loaded") })
        ImageGalleryCachePolicy.evictLoadStates(&states, items: items, currentIndex: 0, radius: 1)
        expectEqual(Set(states.keys), Set(["item-0", "item-1"]), "loadStates pruned to active window at start")

        var rawCache: [String: Data] = [
            "item-0": Data(repeating: 1, count: 10),
            "item-1": Data(repeating: 2, count: 10),
            "item-2": Data(repeating: 3, count: 10),
            "item-3": Data(repeating: 4, count: 10),
            "item-4": Data(repeating: 5, count: 10)
        ]
        ImageGalleryCachePolicy.evictRawDataCache(&rawCache, items: items, currentIndex: 2, radius: 1, maxBytes: 15)
        expectEqual(Set(rawCache.keys), Set(["item-2"]), "raw cache prunes out-of-window and farthest neighbors under byte cap")

        // Unclosed backtick before markdown image and multi-backtick code span skip
        let mdWithMultiBacktick = "``not closed ` ![a](/api/media/a.png) and ```code ![b](/api/media/b.png)```"
        let extracted = ImageGalleryBuilder.extractMarkdownImages(from: mdWithMultiBacktick)
        expectEqual(extracted.map(\.url), ["/api/media/a.png"], "multi-backtick span skips inline code image accurately")

        let proseOnly = (0..<50).map { "Prose line \($0) without image markers" }.joined(separator: "\n")
        expectEqual(ImageGalleryBuilder.extractMarkdownImages(from: proseOnly).count, 0, "prose-only doc returns empty")
    }

    private static func testZoomPanAndIndexBoundaries() {
        expectEqual(ImageGalleryBuilder.clampedIndex(-2, count: 3), 0, "clamps negative index to 0")
        expectEqual(ImageGalleryBuilder.clampedIndex(9, count: 3), 2, "clamps overflow index to count - 1")
        expectEqual(ImageGalleryBuilder.clampedIndex(1, count: 3), 1, "keeps valid index unchanged")
        expectEqual(ImageGalleryBuilder.clampedIndex(4, count: 0), 0, "empty gallery clamps to 0")

        expectClose(ImageGalleryBuilder.clampZoomScale(0.25), 1.0, "clamps zoom below min to 1.0")
        expectClose(ImageGalleryBuilder.clampZoomScale(8.5), 5.0, "clamps zoom above max to 5.0")
        expectClose(ImageGalleryBuilder.clampZoomScale(2.5), 2.5, "keeps in-range zoom unchanged")
        expectClose(ImageGalleryBuilder.clampZoomScale(.nan), 1.0, "clamps NaN zoom to minZoomScale")
        expectClose(ImageGalleryBuilder.clampZoomScale(.infinity), 1.0, "clamps infinite zoom to minZoomScale")

        let atOne = ImageGalleryBuilder.clampPanOffset(
            dx: 60, dy: -45, scale: 1.0,
            viewportWidth: 800, viewportHeight: 600,
            contentWidth: 400, contentHeight: 300
        )
        expectClose(atOne.dx, 0.0, "zero horizontal pan at 1x")
        expectClose(atOne.dy, 0.0, "zero vertical pan at 1x")

        let atThree = ImageGalleryBuilder.clampPanOffset(
            dx: 900, dy: -900, scale: 3.0,
            viewportWidth: 800, viewportHeight: 600,
            contentWidth: 400, contentHeight: 300
        )
        expectClose(atThree.dx, 200.0, "clamps horizontal pan to (400*3 - 800)/2")
        expectClose(atThree.dy, -150.0, "clamps vertical pan to -(300*3 - 600)/2")

        let smallContent = ImageGalleryBuilder.clampPanOffset(
            dx: 50, dy: 50, scale: 1.5,
            viewportWidth: 800, viewportHeight: 600,
            contentWidth: 300, contentHeight: 200
        )
        expectClose(smallContent.dx, 0.0, "no horizontal pan when scaled content still fits viewport")
        expectClose(smallContent.dy, 0.0, "no vertical pan when scaled content still fits viewport")
    }
}
