import CoreGraphics; import Foundation; import ImageIO; import UniformTypeIdentifiers; @main
enum AttachmentPickerTests {
    private static var passed = 0; private static var failed = 0; private static func expectEqual<T: Equatable>(_ actual: T, _ expected: T, _ label: String, file: StaticString = #file, line: UInt = #line) { if actual == expected { passed += 1 } else { failed += 1; fputs("FAIL [\(label)] (\(file):\(line))\n  expected: \(expected)\n  actual:   \(actual)\n", stderr) } }; private static func expectTrue(_ condition: Bool, _ label: String, file: StaticString = #file, line: UInt = #line) { expectEqual(condition, true, label, file: file, line: line) }
    private static func makeTestTIFF(width: Int, height: Int, hasAlpha: Bool, orientation: Int? = nil) -> Data {
        let colorSpace = CGColorSpaceCreateDeviceRGB(); let bitmapInfo: UInt32 = hasAlpha
            ? CGImageAlphaInfo.premultipliedLast.rawValue
            : CGImageAlphaInfo.noneSkipLast.rawValue
        let ctx = CGContext(data: nil, width: width, height: height, bitsPerComponent: 8, bytesPerRow: width * 4, space: colorSpace, bitmapInfo: bitmapInfo)!; ctx.setFillColor(red: 0.2, green: 0.5, blue: 0.8, alpha: hasAlpha ? 0.5 : 1.0); ctx.fill(CGRect(x: 0, y: 0, width: width, height: height)); let cg = ctx.makeImage()!; let out = NSMutableData(); let dest = CGImageDestinationCreateWithData(out, UTType.tiff.identifier as CFString, 1, nil)!; var props: [CFString: Any] = [:]; if let orientation { props[kCGImagePropertyOrientation] = orientation }; CGImageDestinationAddImage(dest, cg, props.isEmpty ? nil : (props as CFDictionary)); _ = CGImageDestinationFinalize(dest); return out as Data
    }
    private static func imagePixelSize(_ data: Data) -> (Int, Int)? { guard let src = CGImageSourceCreateWithData(data as CFData, nil), let props = CGImageSourceCopyPropertiesAtIndex(src, 0, nil) as? [CFString: Any], let w = props[kCGImagePropertyPixelWidth] as? Int, let h = props[kCGImagePropertyPixelHeight] as? Int else { return nil }; return (w, h) }
    static func main() {
        expectEqual(HubPickerPresentationGate.decide( hasPresentedChild: false, childIsBeingDismissed: false, hasTransitionCoordinator: false, presenterIsBeingDismissed: false, attempt: 0 ), .presentNow, "idle presenter presents immediately"); expectEqual(HubPickerPresentationGate.decide( hasPresentedChild: true, childIsBeingDismissed: true, hasTransitionCoordinator: true, presenterIsBeingDismissed: false, attempt: 0 ), .waitForCoordinator, "dismissing child with transition coordinator waits on coordinator"); expectEqual(HubPickerPresentationGate.decide( hasPresentedChild: true, childIsBeingDismissed: true, hasTransitionCoordinator: false, presenterIsBeingDismissed: false, attempt: 2 ), .retryAfterDelay, "dismissing child without coordinator retries after short delay"); expectEqual(HubPickerPresentationGate.decide( hasPresentedChild: false, childIsBeingDismissed: false, hasTransitionCoordinator: false, presenterIsBeingDismissed: true, attempt: 1 ), .retryAfterDelay, "dismissing presenter retries after short delay")
        expectEqual(HubPickerPresentationGate.decide( hasPresentedChild: true, childIsBeingDismissed: true, hasTransitionCoordinator: false, presenterIsBeingDismissed: false, attempt: 18, maxAttempts: 18 ), .fail, "exceeded retry budget fails cleanly"); expectEqual(HubPickerPresentationGate.decide( hasPresentedChild: true, childIsBeingDismissed: false, hasTransitionCoordinator: false, presenterIsBeingDismissed: false, attempt: 0 ), .fail, "non-dismissing child fails without infinite loop"); expectEqual(HubPasteboardMetadata.macHasAttachments(typeIdentifiers: [UTType.fileURL.identifier, UTType.utf8PlainText.identifier]), true, "Finder file URL plus filename plain text counts as attachment"); expectEqual(HubPasteboardMetadata.macHasAttachments(typeIdentifiers: [UTType.utf8PlainText.identifier]), false, "plain text only is not an attachment"); expectEqual(HubPasteboardMetadata.macHasAttachments(typeIdentifiers: [UTType.png.identifier, UTType.utf8PlainText.identifier]), false, "rich text with fallback image and plain text is not treated as image attachment")
        expectEqual(HubPasteboardMetadata.macHasAttachments(typeIdentifiers: [UTType.png.identifier, UTType.html.identifier]), true, "browser Copy Image with html tag and image data counts as attachment"); expectEqual(HubPasteboardMetadata.macHasAttachments(typeIdentifiers: [UTType.tiff.identifier]), true, "screenshot image only counts as attachment"); expectEqual(HubPasteboardMetadata.macHasAttachments(typeIdentifiers: []), false, "empty pasteboard has no attachments")
        expectEqual(HubPasteboardMetadata.iosHasImageAttachment(hasImages: true, hasStrings: false), true, "iOS pure image pasteboard counts as image attachment")
        expectEqual(HubPasteboardMetadata.iosHasImageAttachment(hasImages: true, hasStrings: true), false, "iOS rich text with fallback image defers to text paste")
        expectEqual(HubPasteboardMetadata.iosHasImageAttachment(hasImages: true, hasStrings: true, hasNonEmptyPlainText: false), true, "iOS image with empty string falls back to image attachment")
        expectEqual(HubPasteboardMetadata.iosHasImageAttachment(hasImages: false, hasStrings: true), false, "iOS plain text only is not image attachment")
        let fakeJPEG = Data([0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10])
        let normJPEG = hubNormalizeWebImageData(fakeJPEG, filename: "IMG_0001.HEIC", mimeType: "image/heic"); expectEqual(normJPEG.data, fakeJPEG, "web-native JPEG bytes pass through untouched"); expectEqual(normJPEG.mimeType, "image/jpeg", "JPEG mime sniffed from magic bytes"); expectEqual(normJPEG.filename, "IMG_0001.jpg", "mismatched extension fixed to jpg"); let opaqueRotatedTIFF = makeTestTIFF(width: 40, height: 20, hasAlpha: false, orientation: 6); let normRotated = hubNormalizeWebImageData(opaqueRotatedTIFF, filename: "shot.tiff", mimeType: "image/tiff", maxConvertedPixelSize: 1024); expectEqual(normRotated.mimeType, "image/jpeg", "opaque non-web image converts to JPEG"); expectEqual(normRotated.filename, "shot.jpg", "converted opaque image updates extension to jpg"); let rotSize = imagePixelSize(normRotated.data); expectEqual(rotSize?.0, 20, "EXIF orientation 6 swaps width to 20"); expectEqual(rotSize?.1, 40, "EXIF orientation 6 swaps height to 40"); let oversizedTIFF = makeTestTIFF(width: 300, height: 150, hasAlpha: false)
        let normCapped = hubNormalizeWebImageData(oversizedTIFF, filename: "huge.tiff", mimeType: "image/tiff", maxConvertedPixelSize: 100); let cappedSize = imagePixelSize(normCapped.data); expectEqual(cappedSize?.0, 100, "oversized non-web image downscaled to cap width"); expectEqual(cappedSize?.1, 50, "oversized non-web image preserves aspect ratio"); let alphaTIFF = makeTestTIFF(width: 24, height: 24, hasAlpha: true); let normAlpha = hubNormalizeWebImageData(alphaTIFF, filename: "badge.tiff", mimeType: "image/tiff"); expectEqual(normAlpha.mimeType, "image/png", "alpha non-web image converts to PNG"); expectEqual(normAlpha.filename, "badge.png", "alpha converted image updates extension to png"); let tmpDir = FileManager.default.temporaryDirectory.appendingPathComponent("pebble-att-test-\(UUID().uuidString)", isDirectory: true); try! FileManager.default.createDirectory(at: tmpDir, withIntermediateDirectories: true); defer { try? FileManager.default.removeItem(at: tmpDir) }; let smallURL = tmpDir.appendingPathComponent("small.bin"); let smallPayload = Data(repeating: 0xAB, count: 64); try! smallPayload.write(to: smallURL); let readSmall = try? hubCoordinatedReadBoundedFile(url: smallURL, maxBytes: 128)
        expectEqual(readSmall, smallPayload, "coordinated bounded read returns file bytes within limit"); let bigURL = tmpDir.appendingPathComponent("big.bin"); try! Data(repeating: 0xCD, count: 256).write(to: bigURL); var gotTooLarge = false; do { _ = try hubCoordinatedReadBoundedFile(url: bigURL, maxBytes: 128) } catch HubAttachmentReadError.tooLarge { gotTooLarge = true } catch { gotTooLarge = false }; expectTrue(gotTooLarge, "coordinated bounded read rejects files larger than maxBytes")
        expectEqual(HubComposerAttachmentUploadGate.reconcileRestored(.init(uploading: true, hasMedia: false, hasUploadData: true, hasError: false)), .resumeUpload, "restored uploading attachment with data resumes upload")
        expectEqual(HubComposerAttachmentUploadGate.reconcileRestored(.init(uploading: true, hasMedia: false, hasUploadData: false, hasError: false)), .markFailed, "restored uploading placeholder without data marks failed instead of stranding send")
        expectEqual(HubComposerAttachmentUploadGate.reconcileRestored(.init(uploading: true, hasMedia: true, hasUploadData: true, hasError: false)), .markReady, "restored attachment with media normalizes to ready")
        expectEqual(HubComposerAttachmentUploadGate.reconcileRestored(.init(uploading: false, hasMedia: true, hasUploadData: true, hasError: false)), .keepAsIs, "already ready attachment stays as-is")
        expectEqual(HubComposerAttachmentUploadGate.reconcileRestored(.init(uploading: false, hasMedia: false, hasUploadData: true, hasError: true)), .keepAsIs, "failed attachment stays failed for manual retry")
        expectEqual(HubComposerAttachmentUploadGate.hasPendingUpload([.init(uploading: true, hasMedia: true, hasUploadData: true, hasError: false)]), false, "attachment with media never blocks send even if uploading flag lagged")
        expectEqual(HubComposerAttachmentUploadGate.hasPendingUpload([.init(uploading: true, hasMedia: false, hasUploadData: true, hasError: false)]), true, "in-flight upload without media is tracked as pending upload")
        expectEqual(HubComposerAttachmentUploadGate.hasBlockingLoad([.init(uploading: true, hasMedia: false, hasUploadData: false, hasError: false)]), true, "local file/photo load without data blocks send")
        expectEqual(HubComposerAttachmentUploadGate.hasBlockingLoad([.init(uploading: true, hasMedia: false, hasUploadData: true, hasError: false)]), false, "network upload with local data does not block optimistic send")
        expectEqual(HubComposerAttachmentUploadGate.canSend(hasText: true, readyMediaCount: 0, states: [.init(uploading: false, hasMedia: false, hasUploadData: false, hasError: true)], sending: false), true, "text message can send once orphaned placeholder is reconciled to failed")
        expectEqual(HubComposerAttachmentUploadGate.canSend(hasText: true, readyMediaCount: 0, states: [.init(uploading: true, hasMedia: false, hasUploadData: false, hasError: false)], sending: false), false, "active local file load disables send button until bytes are ready")
        expectEqual(HubComposerAttachmentUploadGate.canSend(hasText: false, readyMediaCount: 0, states: [.init(uploading: true, hasMedia: false, hasUploadData: true, hasError: false)], sending: false), true, "pure image with loaded bytes can send optimistically while upload is in flight")
        expectEqual(HubAttachmentSheetPolicy.shouldAutoRequestPhotoPermissionOnOpen(), false, "attach sheet never auto-requests photo permission on open")
        expectEqual(HubAttachmentSheetPolicy.shouldShowRecentPhotos(access: .authorized), true, "authorized access shows recent photos")
        expectEqual(HubAttachmentSheetPolicy.shouldShowRecentPhotos(access: .limited), true, "limited access shows authorized recent photos")
        expectEqual(HubAttachmentSheetPolicy.shouldShowRecentPhotos(access: .notDetermined), false, "notDetermined hides recent photos")
        expectEqual(HubAttachmentSheetPolicy.shouldShowRecentPhotos(access: .denied), false, "denied hides recent photos")
        expectEqual(HubAttachmentSheetPolicy.shouldShowRecentPhotoStrip(access: .authorized, photoCount: 3), true, "authorized access with photos shows pure recent strip")
        expectEqual(HubAttachmentSheetPolicy.shouldShowRecentPhotoStrip(access: .authorized, photoCount: 0), false, "authorized access with zero photos collapses strip")
        expectEqual(HubAttachmentSheetPolicy.shouldShowRecentPhotoStrip(access: .limited, photoCount: 1), true, "limited access with photos shows pure recent strip")
        expectEqual(HubAttachmentSheetPolicy.shouldShowRecentPhotoStrip(access: .notDetermined, photoCount: 5), false, "notDetermined collapses recent strip")
        expectEqual(HubAttachmentSheetPolicy.shouldShowRecentPhotoStrip(access: .denied, photoCount: 5), false, "denied collapses recent strip")
        expectEqual(HubAttachmentSheetPolicy.gridActions(hasWakeup: true), [.photos, .camera, .files, .scheduleWakeup], "4-column icon grid preserves Plan 1 order")
        expectEqual(HubAttachmentSheetPolicy.gridActions(hasWakeup: false), [.photos, .camera, .files], "grid omits wakeup tile when unavailable")
        expectEqual(HubAttachmentSheetPolicy.recentPhotoTileSize, 108, "Plan B enlarges recent photo tiles to 108pt for 3-3.5 tiles across standard mobile width")
        expectEqual(HubAttachmentSheetPolicy.recentPhotoCornerRadius, 24, "Plan B sets generous 24pt photo card corner radius")
        expectEqual(HubAttachmentSheetPolicy.actionTileMinHeight, 96, "Plan B raises 4-column action tiles to 96pt height")
        expectEqual(HubAttachmentSheetPolicy.compactSheetHeight(hasRecentPhotos: true, hasClipboardAttachment: false, hasPhotoSelection: false, showLimitHint: false), 274, "Plan B sheet targets airy 274pt detent (~296pt visual, ~35% phone height) with balanced top/bottom margin")
        expectEqual(HubAttachmentSheetPolicy.compactSheetHeight(hasRecentPhotos: false, hasClipboardAttachment: false, hasPhotoSelection: false, showLimitHint: false), 144, "collapsed Plan B sheet without photos targets 144pt detent avoiding capsule pinch")
        expectTrue(HubAttachmentSheetPolicy.compactSheetHeight(hasRecentPhotos: true, hasClipboardAttachment: false, hasPhotoSelection: true, showLimitHint: false) > 274, "selecting recent photos expands detent for Add(N) bar")
        expectTrue(HubAttachmentSheetPolicy.compactSheetHeight(hasRecentPhotos: false, hasClipboardAttachment: true, hasPhotoSelection: false, showLimitHint: false) > 144, "clipboard attachment expands detent cleanly")
        expectEqual(HubAttachmentSheetPolicy.resolvedDetentHeight(estimated: 274, measured: nil), 274, "nil measured height keeps estimated detent")
        expectEqual(HubAttachmentSheetPolicy.resolvedDetentHeight(estimated: 274, measured: 270), 274, "sub-4pt delta keeps estimated detent without jitter")
        expectEqual(HubAttachmentSheetPolicy.resolvedDetentHeight(estimated: 144, measured: 120), 144, "resolved detent never shrinks below ergonomic estimate")
        expectEqual(HubAttachmentSheetPolicy.resolvedDetentHeight(estimated: 274, measured: 340), 344, "larger measured Dynamic Type height expands detent cleanly")
        expectEqual(HubAttachmentSheetPolicy.resolvedDetentHeight(estimated: 100, measured: 60), 144, "resolved detent clamps to minimum compact sheet height")
        expectEqual(HubAttachmentSheetPolicy.resolvedDetentHeight(estimated: 274, measured: 640), 540, "resolved detent clamps to maximum compact sheet height")
        expectEqual(HubAttachmentSheetPolicy.shouldIncludeLargeDetent(forHeight: 274), false, "standard compact sheet omits unnecessary .large detent")
        expectEqual(HubAttachmentSheetPolicy.shouldIncludeLargeDetent(forHeight: 440), true, "tall Dynamic Type sheet enables .large overflow detent")
        var sel = HubRecentPhotoSelectionState(maxSelection: 5)
        for i in 1...5 { expectEqual(sel.toggle("p\(i)"), true, "toggle photo \(i) succeeds") }
        expectEqual(sel.isAtLimit, true, "selection reaches max limit 5")
        expectEqual(sel.toggle("p6"), false, "6th selection blocked at cap")
        expectEqual(sel.selectedIds, ["p1", "p2", "p3", "p4", "p5"], "selection preserves order")
        expectEqual(sel.toggle("p2"), true, "deselecting an item succeeds")
        expectEqual(sel.toggle("p6"), true, "selecting after deselect succeeds")
        expectEqual(sel.selectedIds, ["p1", "p3", "p4", "p5", "p6"], "order updates cleanly after deselect+select")
        sel.clear()
        expectEqual(sel.isEmpty, true, "clear empties selection")

        // Clipboard payload builder tests
        let fakePNG = Data([0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00])
        let pngClip = HubImageClipboardPayload.build(data: fakePNG, mimeType: "application/octet-stream", filename: "shot.bin")
        expectEqual(pngClip?.mimeType, "image/png", "clipboard payload sniffs PNG magic bytes")
        expectEqual(pngClip?.utTypeIdentifier, UTType.png.identifier, "clipboard payload sets PNG UTType")
        expectEqual(pngClip?.filename, "shot.png", "clipboard payload fixes mismatched extension")
        expectEqual(pngClip?.needsTiffFallbackOnMac, true, "PNG payload enables TIFF fallback on macOS")

        let jpgClip = HubImageClipboardPayload.build(data: fakeJPEG, mimeType: "image/jpeg; charset=binary", filename: "photo.jpeg")
        expectEqual(jpgClip?.mimeType, "image/jpeg", "clipboard payload sniffs JPEG magic bytes")
        expectEqual(jpgClip?.utTypeIdentifier, UTType.jpeg.identifier, "clipboard payload sets JPEG UTType")
        expectEqual(jpgClip?.filename, "photo.jpeg", "clipboard payload keeps .jpeg extension")

        let fakeGIF = Data([0x47, 0x49, 0x46, 0x38, 0x39, 0x61, 0x01, 0x00])
        let gifClip = HubImageClipboardPayload.build(data: fakeGIF, mimeType: nil, filename: nil)
        expectEqual(gifClip?.mimeType, "image/gif", "clipboard payload sniffs GIF magic bytes")
        expectEqual(gifClip?.utTypeIdentifier, UTType.gif.identifier, "clipboard payload sets GIF UTType")
        expectEqual(gifClip?.filename, "image.gif", "clipboard payload synthesizes fallback filename")

        let tiffClip = HubImageClipboardPayload.build(data: alphaTIFF, mimeType: nil, filename: "scan.tiff")
        expectEqual(tiffClip?.utTypeIdentifier, UTType.tiff.identifier, "clipboard payload resolves TIFF via CGImageSource")
        expectEqual(tiffClip?.needsTiffFallbackOnMac, false, "TIFF payload skips redundant TIFF fallback on macOS")

        expectEqual(HubImageClipboardPayload.build(data: Data(), mimeType: "image/png", filename: "empty.png"), nil, "empty image data produces nil clipboard payload")
        expectEqual(HubImageClipboardPayload.build(data: Data("hello".utf8), mimeType: "text/plain", filename: "note.txt"), nil, "non-image data produces nil clipboard payload")

        // Cross-bot drag payload tests
        let dragPayload = HubComposerImageDragPayload(
            sourceBotId: "bot-a",
            sourceDraftKey: "bot:bot-a",
            attachmentId: "att-1",
            filename: "diagram.png",
            mimeType: "image/png"
        )
        let encodedDrag = dragPayload.encodedData()
        expectTrue(encodedDrag != nil, "drag payload encodes to JSON data")
        expectEqual(encodedDrag.flatMap { HubComposerImageDragPayload.decode($0) }, dragPayload, "drag payload JSON roundtrip matches")
        expectEqual(dragPayload.canDropOnBot(targetBotId: "bot-a"), false, "dropping onto self bot is ignored")
        expectEqual(dragPayload.canDropOnBot(targetBotId: "bot-b"), true, "dropping onto another bot is allowed")
        expectEqual(dragPayload.canDropOnBot(targetBotId: "   "), false, "dropping onto empty bot id is rejected")
        let taskDragPayload = HubComposerImageDragPayload(
            sourceBotId: "bot-a",
            sourceDraftKey: "task:tsk-1",
            attachmentId: "att-2",
            filename: "screen.jpg",
            mimeType: "image/jpeg"
        )
        expectEqual(taskDragPayload.canDropOnBot(targetBotId: "bot-a"), true, "task composer draft can drop onto parent bot row")

        // macOS selected-image Cmd+C / Cmd+X shortcut guard tests
        expectEqual(
            HubComposerAttachmentShortcutPolicy.resolveImageShortcut(
                key: "c", hasCommand: true, hasOtherModifiers: false,
                selectedAttachmentId: "img-1", validImageAttachmentIds: ["img-1", "img-2"],
                textInputFocused: false, hasTextSelection: false, hasModalOverlay: false
            ),
            .copy("img-1"),
            "Cmd+C copies selected image when text input is not focused"
        )
        expectEqual(
            HubComposerAttachmentShortcutPolicy.resolveImageShortcut(
                key: "X", hasCommand: true, hasOtherModifiers: false,
                selectedAttachmentId: "img-2", validImageAttachmentIds: ["img-1", "img-2"],
                textInputFocused: false, hasTextSelection: false, hasModalOverlay: false
            ),
            .cut("img-2"),
            "Cmd+X cuts selected image when text input is not focused"
        )
        expectEqual(
            HubComposerAttachmentShortcutPolicy.resolveImageShortcut(
                key: "escape", hasCommand: false, hasOtherModifiers: false,
                selectedAttachmentId: "img-1", validImageAttachmentIds: ["img-1"],
                textInputFocused: false, hasTextSelection: false, hasModalOverlay: false
            ),
            .clearSelection,
            "Escape clears selected image thumbnail"
        )
        expectEqual(
            HubComposerAttachmentShortcutPolicy.resolveImageShortcut(
                key: "c", hasCommand: true, hasOtherModifiers: false,
                selectedAttachmentId: "img-1", validImageAttachmentIds: ["img-1"],
                textInputFocused: true, hasTextSelection: false, hasModalOverlay: false
            ),
            nil,
            "Cmd+C never hijacks focused text input"
        )
        expectEqual(
            HubComposerAttachmentShortcutPolicy.resolveImageShortcut(
                key: "x", hasCommand: true, hasOtherModifiers: false,
                selectedAttachmentId: "img-1", validImageAttachmentIds: ["img-1"],
                textInputFocused: false, hasTextSelection: true, hasModalOverlay: false
            ),
            nil,
            "Cmd+X never hijacks active text selection"
        )
        expectEqual(
            HubComposerAttachmentShortcutPolicy.resolveImageShortcut(
                key: "c", hasCommand: true, hasOtherModifiers: false,
                selectedAttachmentId: "img-1", validImageAttachmentIds: ["img-1"],
                textInputFocused: false, hasTextSelection: false, hasModalOverlay: true
            ),
            nil,
            "Cmd+C is ignored while a modal sheet or gallery overlay is open"
        )
        expectEqual(
            HubComposerAttachmentShortcutPolicy.resolveImageShortcut(
                key: "c", hasCommand: true, hasOtherModifiers: false,
                selectedAttachmentId: "stale-id", validImageAttachmentIds: ["img-1"],
                textInputFocused: false, hasTextSelection: false, hasModalOverlay: false
            ),
            nil,
            "stale selectedAttachmentId does not trigger shortcut"
        )
        expectEqual(
            HubComposerAttachmentShortcutPolicy.resolveImageShortcut(
                key: "c", hasCommand: true, hasOtherModifiers: true,
                selectedAttachmentId: "img-1", validImageAttachmentIds: ["img-1"],
                textInputFocused: false, hasTextSelection: false, hasModalOverlay: false
            ),
            nil,
            "Cmd+Shift+C does not trigger image copy"
        )

        // Attachment cut & cross-bot move planner tests
        let stagedItems: [HubComposerAttachmentTransferPlanner.StagedDraftItem] = [
            .init(id: "doc-1", name: "spec.md", isImage: false, mimeType: "text/markdown", hasOriginalData: true, hasRemoteMedia: false),
            .init(id: "img-1", name: "a.png", isImage: true, mimeType: "image/png", hasOriginalData: true, hasRemoteMedia: false),
            .init(id: "img-2", name: "b.jpg", isImage: true, mimeType: "image/jpeg", hasOriginalData: true, hasRemoteMedia: true),
            .init(id: "img-3", name: "loading.jpg", isImage: true, mimeType: "image/jpeg", hasOriginalData: false, hasRemoteMedia: false),
        ]
        let cutFailed = HubComposerAttachmentTransferPlanner.planCut(
            attachmentId: "img-1",
            items: stagedItems,
            draftText: "compare [Image #1] and [Image #2]",
            clipboardWriteSucceeded: false
        )
        expectEqual(cutFailed, nil, "cut plan returns nil and preserves attachment when clipboard write fails")

        let cutOk = HubComposerAttachmentTransferPlanner.planCut(
            attachmentId: "img-1",
            items: stagedItems,
            draftText: "compare [Image #1] and [Image #2]",
            clipboardWriteSucceeded: true
        )
        expectEqual(cutOk?.imageIndex, 1, "cut plan computes 1-based image index ignoring non-image files")
        expectEqual(cutOk?.updatedDraftText, "compare and [Image #1]", "cut plan removes token and renumbers following images")
        expectEqual(cutOk?.remainingIds, ["doc-1", "img-2", "img-3"], "cut plan removes only cut attachment")

        let cutNonImage = HubComposerAttachmentTransferPlanner.planCut(
            attachmentId: "doc-1",
            items: stagedItems,
            draftText: "hello",
            clipboardWriteSucceeded: true
        )
        expectEqual(cutNonImage, nil, "cut plan ignores non-image file attachments")

        let targetItems: [HubComposerAttachmentTransferPlanner.StagedDraftItem] = [
            .init(id: "t-img-1", name: "existing.png", isImage: true, mimeType: "image/png", hasOriginalData: true, hasRemoteMedia: true),
        ]
        let selfMove = HubComposerAttachmentTransferPlanner.planCrossBotMove(
            sourceBotId: "bot-a",
            sourceDraftKey: "bot:bot-a",
            targetBotId: "bot-a",
            attachmentId: "img-1",
            sourceItems: stagedItems,
            targetItems: targetItems,
            sourceDraftText: "[Image #1] [Image #2]",
            targetDraftText: "check [Image #1]"
        )
        expectEqual(selfMove, nil, "cross-bot move ignores dropping onto self bot")

        let unloadedMove = HubComposerAttachmentTransferPlanner.planCrossBotMove(
            sourceBotId: "bot-a",
            sourceDraftKey: "bot:bot-a",
            targetBotId: "bot-b",
            attachmentId: "img-3",
            sourceItems: stagedItems,
            targetItems: targetItems,
            sourceDraftText: "[Image #1] [Image #2] [Image #3]",
            targetDraftText: "check [Image #1]"
        )
        expectEqual(unloadedMove, nil, "cross-bot move rejects unloaded placeholder without data or remote media")

        let validMove = HubComposerAttachmentTransferPlanner.planCrossBotMove(
            sourceBotId: "bot-a",
            sourceDraftKey: "bot:bot-a",
            targetBotId: "bot-b",
            attachmentId: "img-1",
            sourceItems: stagedItems,
            targetItems: targetItems,
            sourceDraftText: "look [Image #1] vs [Image #2]",
            targetDraftText: "check [Image #1]"
        )
        expectEqual(validMove?.targetDraftKey, "bot:bot-b", "cross-bot move targets bot-b draft key")
        expectEqual(validMove?.sourceImageIndex, 1, "cross-bot move computes source image index")
        expectEqual(validMove?.targetImageIndex, 2, "cross-bot move appends after target bot existing images")
        expectEqual(validMove?.updatedSourceDraft, "look vs [Image #1]", "cross-bot move removes token and renumbers source draft")
        expectEqual(validMove?.updatedTargetDraft, "check [Image #1] [Image #2] ", "cross-bot move appends image token to target draft")

        let dragLock = NSLock()
        var dragMismatches = 0
        DispatchQueue.concurrentPerform(iterations: 200) { idx in
            let payload = HubComposerImageDragPayload(
                sourceBotId: "bot-\(idx % 4)",
                sourceDraftKey: "bot:bot-\(idx % 4)",
                attachmentId: "att-\(idx)",
                filename: "img-\(idx).png",
                mimeType: "image/png"
            )
            guard let data = payload.encodedData(),
                  let decoded = HubComposerImageDragPayload.decode(data),
                  decoded == payload else {
                dragLock.lock()
                dragMismatches += 1
                dragLock.unlock()
                return
            }
        }
        expectEqual(dragMismatches, 0, "concurrent HubComposerImageDragPayload encode/decode is thread-safe")
        expectEqual(HubComposerAttachmentTransferPlanner.removeImageToken(from: "", removedIndex: 1), "", "removeImageToken handles empty draft")
        expectEqual(HubComposerAttachmentTransferPlanner.removeImageToken(from: "no tokens here", removedIndex: 1), "no tokens here", "removeImageToken leaves plain text untouched")
        expectEqual(HubComposerAttachmentTransferPlanner.removeImageToken(from: "[Image #1] [Image #2] [Image #3]", removedIndex: 2), "[Image #1] [Image #2]", "removeImageToken removes middle token and renumbers tail")
        expectEqual(HubComposerAttachmentTransferPlanner.removeImageToken(from: "  [Image #1]  ", removedIndex: 1), "", "removeImageToken returns empty string when only token removed")

        if failed > 0 { fputs("AttachmentPickerTests: \(passed) passed, \(failed) failed\n", stderr); exit(1) }; print("AttachmentPickerTests: all \(passed) assertions passed")
    }
}
