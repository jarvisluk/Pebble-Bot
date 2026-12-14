import CoreGraphics
import Foundation
import ImageIO
import UniformTypeIdentifiers

@main
enum AttachmentPickerTests {
    private static var passed = 0
    private static var failed = 0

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

    private static func expectTrue(
        _ condition: Bool,
        _ label: String,
        file: StaticString = #file,
        line: UInt = #line
    ) {
        expectEqual(condition, true, label, file: file, line: line)
    }

    private static func makeTestTIFF(width: Int, height: Int, hasAlpha: Bool, orientation: Int? = nil) -> Data {
        let colorSpace = CGColorSpaceCreateDeviceRGB()
        let bitmapInfo: UInt32 = hasAlpha
            ? CGImageAlphaInfo.premultipliedLast.rawValue
            : CGImageAlphaInfo.noneSkipLast.rawValue
        let ctx = CGContext(
            data: nil,
            width: width,
            height: height,
            bitsPerComponent: 8,
            bytesPerRow: width * 4,
            space: colorSpace,
            bitmapInfo: bitmapInfo
        )!
        ctx.setFillColor(red: 0.2, green: 0.5, blue: 0.8, alpha: hasAlpha ? 0.5 : 1.0)
        ctx.fill(CGRect(x: 0, y: 0, width: width, height: height))
        let cg = ctx.makeImage()!
        let out = NSMutableData()
        let dest = CGImageDestinationCreateWithData(out, UTType.tiff.identifier as CFString, 1, nil)!
        var props: [CFString: Any] = [:]
        if let orientation {
            props[kCGImagePropertyOrientation] = orientation
        }
        CGImageDestinationAddImage(dest, cg, props.isEmpty ? nil : (props as CFDictionary))
        _ = CGImageDestinationFinalize(dest)
        return out as Data
    }

    private static func imagePixelSize(_ data: Data) -> (Int, Int)? {
        guard let src = CGImageSourceCreateWithData(data as CFData, nil),
              let props = CGImageSourceCopyPropertiesAtIndex(src, 0, nil) as? [CFString: Any],
              let w = props[kCGImagePropertyPixelWidth] as? Int,
              let h = props[kCGImagePropertyPixelHeight] as? Int else {
            return nil
        }
        return (w, h)
    }

    static func main() {
        expectEqual(
            HubPickerPresentationGate.decide(
                hasPresentedChild: false,
                childIsBeingDismissed: false,
                hasTransitionCoordinator: false,
                presenterIsBeingDismissed: false,
                attempt: 0
            ),
            .presentNow,
            "idle presenter presents immediately"
        )

        expectEqual(
            HubPickerPresentationGate.decide(
                hasPresentedChild: true,
                childIsBeingDismissed: true,
                hasTransitionCoordinator: true,
                presenterIsBeingDismissed: false,
                attempt: 0
            ),
            .waitForCoordinator,
            "dismissing child with transition coordinator waits on coordinator"
        )

        expectEqual(
            HubPickerPresentationGate.decide(
                hasPresentedChild: true,
                childIsBeingDismissed: true,
                hasTransitionCoordinator: false,
                presenterIsBeingDismissed: false,
                attempt: 2
            ),
            .retryAfterDelay,
            "dismissing child without coordinator retries after short delay"
        )

        expectEqual(
            HubPickerPresentationGate.decide(
                hasPresentedChild: false,
                childIsBeingDismissed: false,
                hasTransitionCoordinator: false,
                presenterIsBeingDismissed: true,
                attempt: 1
            ),
            .retryAfterDelay,
            "dismissing presenter retries after short delay"
        )

        expectEqual(
            HubPickerPresentationGate.decide(
                hasPresentedChild: true,
                childIsBeingDismissed: true,
                hasTransitionCoordinator: false,
                presenterIsBeingDismissed: false,
                attempt: 18,
                maxAttempts: 18
            ),
            .fail,
            "exceeded retry budget fails cleanly"
        )

        expectEqual(
            HubPickerPresentationGate.decide(
                hasPresentedChild: true,
                childIsBeingDismissed: false,
                hasTransitionCoordinator: false,
                presenterIsBeingDismissed: false,
                attempt: 0
            ),
            .fail,
            "non-dismissing child fails without infinite loop"
        )

        expectEqual(
            HubPasteboardMetadata.macHasAttachments(typeIdentifiers: [UTType.fileURL.identifier, UTType.utf8PlainText.identifier]),
            true,
            "Finder file URL plus filename plain text counts as attachment"
        )
        expectEqual(
            HubPasteboardMetadata.macHasAttachments(typeIdentifiers: [UTType.utf8PlainText.identifier]),
            false,
            "plain text only is not an attachment"
        )
        expectEqual(
            HubPasteboardMetadata.macHasAttachments(typeIdentifiers: [UTType.png.identifier, UTType.utf8PlainText.identifier]),
            false,
            "rich text with fallback image and plain text is not treated as image attachment"
        )
        expectEqual(
            HubPasteboardMetadata.macHasAttachments(typeIdentifiers: [UTType.png.identifier, UTType.html.identifier]),
            true,
            "browser Copy Image with html tag and image data counts as attachment"
        )
        expectEqual(
            HubPasteboardMetadata.macHasAttachments(typeIdentifiers: [UTType.tiff.identifier]),
            true,
            "screenshot image only counts as attachment"
        )
        expectEqual(
            HubPasteboardMetadata.macHasAttachments(typeIdentifiers: []),
            false,
            "empty pasteboard has no attachments"
        )

        let fakeJPEG = Data([0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10])
        let normJPEG = hubNormalizeWebImageData(fakeJPEG, filename: "IMG_0001.HEIC", mimeType: "image/heic")
        expectEqual(normJPEG.data, fakeJPEG, "web-native JPEG bytes pass through untouched")
        expectEqual(normJPEG.mimeType, "image/jpeg", "JPEG mime sniffed from magic bytes")
        expectEqual(normJPEG.filename, "IMG_0001.jpg", "mismatched extension fixed to jpg")

        let opaqueRotatedTIFF = makeTestTIFF(width: 40, height: 20, hasAlpha: false, orientation: 6)
        let normRotated = hubNormalizeWebImageData(opaqueRotatedTIFF, filename: "shot.tiff", mimeType: "image/tiff", maxConvertedPixelSize: 1024)
        expectEqual(normRotated.mimeType, "image/jpeg", "opaque non-web image converts to JPEG")
        expectEqual(normRotated.filename, "shot.jpg", "converted opaque image updates extension to jpg")
        let rotSize = imagePixelSize(normRotated.data)
        expectEqual(rotSize?.0, 20, "EXIF orientation 6 swaps width to 20")
        expectEqual(rotSize?.1, 40, "EXIF orientation 6 swaps height to 40")

        let oversizedTIFF = makeTestTIFF(width: 300, height: 150, hasAlpha: false)
        let normCapped = hubNormalizeWebImageData(oversizedTIFF, filename: "huge.tiff", mimeType: "image/tiff", maxConvertedPixelSize: 100)
        let cappedSize = imagePixelSize(normCapped.data)
        expectEqual(cappedSize?.0, 100, "oversized non-web image downscaled to cap width")
        expectEqual(cappedSize?.1, 50, "oversized non-web image preserves aspect ratio")

        let alphaTIFF = makeTestTIFF(width: 24, height: 24, hasAlpha: true)
        let normAlpha = hubNormalizeWebImageData(alphaTIFF, filename: "badge.tiff", mimeType: "image/tiff")
        expectEqual(normAlpha.mimeType, "image/png", "alpha non-web image converts to PNG")
        expectEqual(normAlpha.filename, "badge.png", "alpha converted image updates extension to png")

        let tmpDir = FileManager.default.temporaryDirectory.appendingPathComponent("pebble-att-test-\(UUID().uuidString)", isDirectory: true)
        try! FileManager.default.createDirectory(at: tmpDir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: tmpDir) }

        let smallURL = tmpDir.appendingPathComponent("small.bin")
        let smallPayload = Data(repeating: 0xAB, count: 64)
        try! smallPayload.write(to: smallURL)
        let readSmall = try? hubCoordinatedReadBoundedFile(url: smallURL, maxBytes: 128)
        expectEqual(readSmall, smallPayload, "coordinated bounded read returns file bytes within limit")

        let bigURL = tmpDir.appendingPathComponent("big.bin")
        try! Data(repeating: 0xCD, count: 256).write(to: bigURL)
        var gotTooLarge = false
        do {
            _ = try hubCoordinatedReadBoundedFile(url: bigURL, maxBytes: 128)
        } catch HubAttachmentReadError.tooLarge {
            gotTooLarge = true
        } catch {
            gotTooLarge = false
        }
        expectTrue(gotTooLarge, "coordinated bounded read rejects files larger than maxBytes")

        if failed > 0 {
            fputs("AttachmentPickerTests: \(passed) passed, \(failed) failed\n", stderr)
            exit(1)
        }
        print("AttachmentPickerTests: all \(passed) assertions passed")
    }
}
