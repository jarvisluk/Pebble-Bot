import CoreGraphics; import Foundation; import ImageIO; import UniformTypeIdentifiers; enum HubPickerPresentationAction: Equatable, Sendable { case presentNow; case waitForCoordinator; case retryAfterDelay; case fail }
enum HubPickerPresentationGate {
    static func decide(hasPresentedChild: Bool, childIsBeingDismissed: Bool, hasTransitionCoordinator: Bool, presenterIsBeingDismissed: Bool, attempt: Int, maxAttempts: Int = 18) -> HubPickerPresentationAction { if !hasPresentedChild && !hasTransitionCoordinator && !presenterIsBeingDismissed { return .presentNow }; guard attempt < maxAttempts else { return .fail }; if hasTransitionCoordinator { return .waitForCoordinator }; if childIsBeingDismissed || presenterIsBeingDismissed { return .retryAfterDelay }; return .fail }
}
enum HubPasteboardMetadata {
    private static let fileURLTypes: Set<String> = [UTType.fileURL.identifier, "NSFilenamesPboardType"]; private static let plainTextTypes: Set<String> = [UTType.utf8PlainText.identifier, UTType.plainText.identifier, UTType.utf16PlainText.identifier, "NSStringPboardType"]; static func macHasAttachments(typeIdentifiers: [String]) -> Bool { guard !typeIdentifiers.isEmpty else { return false }; if typeIdentifiers.contains(where: { fileURLTypes.contains($0) }) { return true }; if typeIdentifiers.contains(where: { plainTextTypes.contains($0) }) { return false }; return typeIdentifiers.contains { raw in guard let uti = UTType(raw) else { return false }; return uti.conforms(to: .image) } }
    static func iosHasImageAttachment(hasImages: Bool, hasStrings: Bool, hasNonEmptyPlainText: Bool? = nil) -> Bool {
        guard hasImages else { return false }
        if hasStrings {
            if let hasNonEmptyPlainText { return !hasNonEmptyPlainText }
            return false
        }
        return true
    }
}
enum HubAttachmentReadError: Error, Equatable { case tooLarge }; func hubSniffWebImageFormat(_ data: Data) -> (mime: String, ext: String)? { let bytes = [UInt8](data.prefix(12)); if bytes.count >= 8, bytes[0] == 0x89, bytes[1] == 0x50, bytes[2] == 0x4E, bytes[3] == 0x47, bytes[4] == 0x0D, bytes[5] == 0x0A, bytes[6] == 0x1A, bytes[7] == 0x0A { return ("image/png", "png") }; if bytes.count >= 3, bytes[0] == 0xFF, bytes[1] == 0xD8, bytes[2] == 0xFF { return ("image/jpeg", "jpg") }; if bytes.count >= 6, bytes[0] == 0x47, bytes[1] == 0x49, bytes[2] == 0x46, bytes[3] == 0x38, (bytes[4] == 0x37 || bytes[4] == 0x39), bytes[5] == 0x61 { return ("image/gif", "gif") }; if bytes.count >= 12, bytes[0] == 0x52, bytes[1] == 0x49, bytes[2] == 0x46, bytes[3] == 0x46, bytes[8] == 0x57, bytes[9] == 0x45, bytes[10] == 0x42, bytes[11] == 0x50 { return ("image/webp", "webp") }; return nil }
func hubImageHasAlpha(_ cg: CGImage) -> Bool { switch cg.alphaInfo { case .first, .last, .premultipliedFirst, .premultipliedLast, .alphaOnly: return true; default: return false } }; func hubJPEGData(from cg: CGImage, quality: CGFloat = 0.86) -> Data? { let out = NSMutableData(); guard let dest = CGImageDestinationCreateWithData(out, UTType.jpeg.identifier as CFString, 1, nil) else { return nil }; let opts: [CFString: Any] = [kCGImageDestinationLossyCompressionQuality: quality]; CGImageDestinationAddImage(dest, cg, opts as CFDictionary); guard CGImageDestinationFinalize(dest) else { return nil }; return out as Data }; func hubPNGData(from cg: CGImage) -> Data? { let out = NSMutableData(); guard let dest = CGImageDestinationCreateWithData(out, UTType.png.identifier as CFString, 1, nil) else { return nil }; CGImageDestinationAddImage(dest, cg, nil); guard CGImageDestinationFinalize(dest) else { return nil }; return out as Data }; func hubReplaceFilenameExtension(_ filename: String, newExt: String) -> String { let clean = filename.trimmingCharacters(in: .whitespacesAndNewlines); let stem = (clean as NSString).deletingPathExtension; return (stem.isEmpty ? "image" : stem) + "." + newExt }
func hubCreateOrientedCGImage(from data: Data, maxPixelSize: Int? = nil) -> CGImage? { guard !data.isEmpty, let src = CGImageSourceCreateWithData(data as CFData, nil) else { return nil }; var targetMax: Int? = nil; if let props = CGImageSourceCopyPropertiesAtIndex(src, 0, nil) as? [CFString: Any], let w = props[kCGImagePropertyPixelWidth] as? Int, let h = props[kCGImagePropertyPixelHeight] as? Int, max(w, h) > 0 { let natural = max(w, h); if let cap = maxPixelSize, cap > 0 { targetMax = min(natural, cap) } else { targetMax = natural } } else if let cap = maxPixelSize, cap > 0 { targetMax = cap }; var opts: [CFString: Any] = [kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceCreateThumbnailWithTransform: true, kCGImageSourceShouldCache: false]; if let targetMax, targetMax > 0 { opts[kCGImageSourceThumbnailMaxPixelSize] = targetMax }; if let oriented = CGImageSourceCreateThumbnailAtIndex(src, 0, opts as CFDictionary) { return oriented }; return CGImageSourceCreateImageAtIndex(src, 0, [kCGImageSourceShouldCache: false] as CFDictionary) }
func hubNormalizeWebImageData(_ data: Data, filename: String, mimeType: String, maxConvertedPixelSize: Int = 4096) -> (data: Data, filename: String, mimeType: String) { if let sniffed = hubSniffWebImageFormat(data) { let curExt = (filename as NSString).pathExtension.lowercased(); let keepExt = (sniffed.ext == "jpg" && (curExt == "jpg" || curExt == "jpeg")) || curExt == sniffed.ext; let nextName = keepExt ? filename : hubReplaceFilenameExtension(filename, newExt: sniffed.ext); return (data, nextName, sniffed.mime) }; if let cg = hubCreateOrientedCGImage(from: data, maxPixelSize: maxConvertedPixelSize) { if !hubImageHasAlpha(cg), let jpg = hubJPEGData(from: cg, quality: 0.86) { return (jpg, hubReplaceFilenameExtension(filename, newExt: "jpg"), "image/jpeg") }; if let png = hubPNGData(from: cg) { return (png, hubReplaceFilenameExtension(filename, newExt: "png"), "image/png") } }; return (data, filename, mimeType) }
func hubCoordinatedReadBoundedFile(url: URL, maxBytes: Int) throws -> Data { var coordError: NSError?; var readResult: Result<Data, Error>?; let coordinator = NSFileCoordinator(); coordinator.coordinate(readingItemAt: url, options: [], error: &coordError) { readURL in do { if let vals = try? readURL.resourceValues(forKeys: [.fileSizeKey]), let size = vals.fileSize, size > maxBytes { readResult = .failure(HubAttachmentReadError.tooLarge); return }; let fh = try FileHandle(forReadingFrom: readURL); defer { try? fh.close() }; let raw = try fh.read(upToCount: maxBytes + 1) ?? Data(); if raw.count > maxBytes { readResult = .failure(HubAttachmentReadError.tooLarge); return }; readResult = .success(raw) } catch { readResult = .failure(error) } }; if let coordError { throw coordError }; switch readResult { case let .success(data): return data; case let .failure(err): throw err; case nil: throw NSError(domain: NSCocoaErrorDomain, code: NSFileReadUnknownError) } }
enum HubAttachmentUploadRecoveryAction: Equatable, Sendable { case keepAsIs; case markReady; case resumeUpload; case markFailed }
struct HubAttachmentUploadSnapshot: Equatable, Sendable { let uploading: Bool; let hasMedia: Bool; let hasUploadData: Bool; let hasError: Bool }
enum HubComposerAttachmentUploadGate {
    static func reconcileRestored(_ state: HubAttachmentUploadSnapshot) -> HubAttachmentUploadRecoveryAction {
        if state.hasMedia { return (state.uploading || state.hasError) ? .markReady : .keepAsIs }
        guard state.uploading else { return .keepAsIs }
        return state.hasUploadData ? .resumeUpload : .markFailed
    }
    static func isPendingUpload(_ state: HubAttachmentUploadSnapshot) -> Bool { state.uploading && !state.hasMedia }
    static func hasPendingUpload(_ states: [HubAttachmentUploadSnapshot]) -> Bool { states.contains(where: isPendingUpload) }
    static func isBlockingLoad(_ state: HubAttachmentUploadSnapshot) -> Bool { state.uploading && !state.hasMedia && !state.hasUploadData }
    static func hasBlockingLoad(_ states: [HubAttachmentUploadSnapshot]) -> Bool { states.contains(where: isBlockingLoad) }
    static func isSendable(_ state: HubAttachmentUploadSnapshot) -> Bool { !state.hasError && (state.hasMedia || state.hasUploadData) }
    static func sendableAttachmentCount(_ states: [HubAttachmentUploadSnapshot]) -> Int { states.filter(isSendable).count }
    static func canSend(hasText: Bool, readyMediaCount: Int, states: [HubAttachmentUploadSnapshot], sending: Bool) -> Bool {
        !sending && !hasBlockingLoad(states) && (hasText || readyMediaCount > 0 || sendableAttachmentCount(states) > 0)
    }
}

enum HubPhotoLibraryAccessState: Equatable, Sendable {
    case authorized
    case limited
    case notDetermined
    case denied
}

enum HubAttachmentGridActionKind: Equatable, Sendable {
    case photos
    case camera
    case files
    case scheduleWakeup
}

enum HubAttachmentSheetPolicy {
    static let defaultMaxPhotoSelection = 5

    static func shouldAutoRequestPhotoPermissionOnOpen() -> Bool { false }

    static func shouldShowRecentPhotos(access: HubPhotoLibraryAccessState) -> Bool {
        access == .authorized || access == .limited
    }

    static func shouldShowRecentPhotoStrip(access: HubPhotoLibraryAccessState, photoCount: Int) -> Bool {
        shouldShowRecentPhotos(access: access) && photoCount > 0
    }

    static func gridActions(hasWakeup: Bool) -> [HubAttachmentGridActionKind] {
        var items: [HubAttachmentGridActionKind] = [.photos, .camera, .files]
        if hasWakeup { items.append(.scheduleWakeup) }
        return items
    }

    static func compactSheetHeight(
        hasRecentPhotos: Bool,
        hasClipboardAttachment: Bool,
        hasPhotoSelection: Bool,
        showLimitHint: Bool
    ) -> CGFloat {
        var height: CGFloat = 140
        if hasRecentPhotos {
            height += 104
            if hasPhotoSelection {
                height += 64
                if showLimitHint {
                    height += 22
                }
            }
        }
        if hasClipboardAttachment {
            height += 58
        }
        return height
    }
}

struct HubRecentPhotoSelectionState: Equatable, Sendable {
    private(set) var selectedIds: [String] = []
    let maxSelection: Int

    init(maxSelection: Int = HubAttachmentSheetPolicy.defaultMaxPhotoSelection) {
        self.maxSelection = max(1, maxSelection)
    }

    var count: Int { selectedIds.count }
    var isEmpty: Bool { selectedIds.isEmpty }
    var isAtLimit: Bool { selectedIds.count >= maxSelection }

    func isSelected(_ id: String) -> Bool {
        selectedIds.contains(id)
    }

    func selectionOrder(_ id: String) -> Int? {
        selectedIds.firstIndex(of: id).map { $0 + 1 }
    }

    @discardableResult
    mutating func toggle(_ id: String) -> Bool {
        if let idx = selectedIds.firstIndex(of: id) {
            selectedIds.remove(at: idx)
            return true
        }
        guard selectedIds.count < maxSelection else { return false }
        selectedIds.append(id)
        return true
    }

    mutating func clear() {
        selectedIds.removeAll()
    }
}
