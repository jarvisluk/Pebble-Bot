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
    static let minCompactSheetHeight: CGFloat = 144
    static let maxCompactSheetHeight: CGFloat = 540
    static let largeDetentThresholdHeight: CGFloat = 420
    static let recentPhotoTileSize: CGFloat = 108
    static let recentPhotoCornerRadius: CGFloat = 24
    static let recentPhotoSpacing: CGFloat = 10
    static let recentPhotoFetchLimit: Int = 20
    static let recentPhotoPrefetchCount: Int = 6
    static let sectionSpacing: CGFloat = 22
    static let actionGridSpacing: CGFloat = 12
    static let actionTileMinHeight: CGFloat = 96
    static let actionTileCornerRadius: CGFloat = 20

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
        // 144pt base fits top 40 + action row 96 + compact bottom 6 cleanly alongside
        // iOS's built-in floating sheet bottom safe area without capsule pinch or dead void.
        var height: CGFloat = 144
        if hasRecentPhotos {
            // 274pt detent (~296pt visual floating sheet, ~35% of phone height) fits
            // top 40 + photo strip 108 + section gap 22 + action row 96 + bottom 6 with
            // symmetric top/bottom breathing room (~38pt top vs ~40pt bottom).
            height += 130
            if hasPhotoSelection {
                height += 60
                if showLimitHint {
                    height += 22
                }
            }
        }
        if hasClipboardAttachment {
            height += 62
        }
        return height
    }

    static func resolvedDetentHeight(estimated: CGFloat, measured: CGFloat?) -> CGFloat {
        let clampedEstimate = min(maxCompactSheetHeight, max(minCompactSheetHeight, estimated))
        guard let measured, measured.isFinite, measured > 0 else {
            return clampedEstimate
        }
        // Only expand above estimate when Dynamic Type / wrapped content truly overflows;
        // never shrink below the ergonomic estimate (avoids iOS 26/27 capsule pinch & open jitter).
        let needed = ceil(measured + 4)
        if needed <= clampedEstimate + 4 {
            return clampedEstimate
        }
        return min(maxCompactSheetHeight, needed)
    }

    static func shouldIncludeLargeDetent(forHeight height: CGFloat) -> Bool {
        height > largeDetentThresholdHeight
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

struct HubImageClipboardPayload: Equatable, Sendable {
    let data: Data
    let mimeType: String
    let filename: String
    let utTypeIdentifier: String
    let needsTiffFallbackOnMac: Bool

    static func build(data: Data?, mimeType: String?, filename: String?) -> HubImageClipboardPayload? {
        guard let data, !data.isEmpty else { return nil }
        let rawName = (filename ?? "").trimmingCharacters(in: .whitespacesAndNewlines)

        if let sniffed = hubSniffWebImageFormat(data),
           let ut = UTType(mimeType: sniffed.mime) ?? UTType(filenameExtension: sniffed.ext),
           ut.conforms(to: .image) {
            let finalName = normalizedImageFilename(rawName, preferredExt: sniffed.ext)
            return HubImageClipboardPayload(
                data: data,
                mimeType: sniffed.mime,
                filename: finalName,
                utTypeIdentifier: ut.identifier,
                needsTiffFallbackOnMac: ut != .tiff
            )
        }

        let baseMime = (mimeType ?? "")
            .split(separator: ";", maxSplits: 1)
            .first
            .map { String($0).trimmingCharacters(in: .whitespacesAndNewlines).lowercased() } ?? ""
        if !baseMime.isEmpty, let ut = UTType(mimeType: baseMime), ut.conforms(to: .image) {
            let ext = ut.preferredFilenameExtension ?? ((rawName as NSString).pathExtension.lowercased().isEmpty ? "png" : (rawName as NSString).pathExtension.lowercased())
            let finalName = normalizedImageFilename(rawName, preferredExt: ext)
            return HubImageClipboardPayload(
                data: data,
                mimeType: ut.preferredMIMEType ?? baseMime,
                filename: finalName,
                utTypeIdentifier: ut.identifier,
                needsTiffFallbackOnMac: ut != .tiff
            )
        }

        let rawExt = (rawName as NSString).pathExtension.lowercased()
        if !rawExt.isEmpty, let ut = UTType(filenameExtension: rawExt), ut.conforms(to: .image) {
            let finalName = normalizedImageFilename(rawName, preferredExt: rawExt)
            return HubImageClipboardPayload(
                data: data,
                mimeType: ut.preferredMIMEType ?? "image/\(rawExt)",
                filename: finalName,
                utTypeIdentifier: ut.identifier,
                needsTiffFallbackOnMac: ut != .tiff
            )
        }

        if let src = CGImageSourceCreateWithData(data as CFData, nil),
           let cgType = CGImageSourceGetType(src) as String?,
           let ut = UTType(cgType),
           ut.conforms(to: .image) {
            let ext = ut.preferredFilenameExtension ?? "png"
            let finalName = normalizedImageFilename(rawName, preferredExt: ext)
            return HubImageClipboardPayload(
                data: data,
                mimeType: ut.preferredMIMEType ?? "image/\(ext)",
                filename: finalName,
                utTypeIdentifier: ut.identifier,
                needsTiffFallbackOnMac: ut != .tiff
            )
        }

        return nil
    }

    private static func normalizedImageFilename(_ rawName: String, preferredExt: String) -> String {
        let safeExt = preferredExt.isEmpty ? "png" : preferredExt.lowercased()
        let cleaned = rawName.replacingOccurrences(of: "/", with: "_")
        if cleaned.isEmpty {
            return "image.\(safeExt)"
        }
        let curExt = (cleaned as NSString).pathExtension.lowercased()
        if (safeExt == "jpg" && (curExt == "jpg" || curExt == "jpeg")) || curExt == safeExt {
            return cleaned
        }
        return hubReplaceFilenameExtension(cleaned, newExt: safeExt)
    }
}

struct HubComposerImageDragPayload: Codable, Equatable, Sendable {
    static let utTypeIdentifier = "ai.pebble.composer-image-attachment"
    static var utType: UTType {
        UTType(utTypeIdentifier)
            ?? UTType(tag: "pebble-composer-image", tagClass: .filenameExtension, conformingTo: .data)
            ?? .data
    }

    let sourceBotId: String
    let sourceDraftKey: String
    let attachmentId: String
    let filename: String
    let mimeType: String

    private static let codecLock = NSLock()
    private static let sharedEncoder = JSONEncoder()
    private static let sharedDecoder = JSONDecoder()

    func encodedData() -> Data? {
        Self.codecLock.lock()
        defer { Self.codecLock.unlock() }
        return try? Self.sharedEncoder.encode(self)
    }

    static func decode(_ data: Data) -> HubComposerImageDragPayload? {
        codecLock.lock()
        defer { codecLock.unlock() }
        return try? sharedDecoder.decode(HubComposerImageDragPayload.self, from: data)
    }

    func canDropOnBot(targetBotId: String) -> Bool {
        let target = targetBotId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !target.isEmpty, !attachmentId.isEmpty else { return false }
        let targetDraftKey = "bot:\(target)"
        let normalizedSourceDraftKey = sourceDraftKey.trimmingCharacters(in: .whitespacesAndNewlines)
        if !normalizedSourceDraftKey.isEmpty {
            return normalizedSourceDraftKey != targetDraftKey
        }
        let normalizedSourceBotId = sourceBotId.trimmingCharacters(in: .whitespacesAndNewlines)
        return normalizedSourceBotId != target
    }
}

enum HubComposerImageShortcutAction: Equatable, Sendable {
    case copy(String)
    case cut(String)
    case clearSelection
}

enum HubComposerAttachmentShortcutPolicy {
    static func resolveImageShortcut(
        key: String,
        hasCommand: Bool,
        hasOtherModifiers: Bool,
        selectedAttachmentId: String?,
        validImageAttachmentIds: [String],
        textInputFocused: Bool,
        hasTextSelection: Bool,
        hasModalOverlay: Bool
    ) -> HubComposerImageShortcutAction? {
        guard !hasModalOverlay, !textInputFocused, !hasTextSelection else { return nil }
        guard let selectedId = selectedAttachmentId,
              !selectedId.isEmpty,
              validImageAttachmentIds.contains(selectedId) else {
            return nil
        }
        let lower = key.lowercased()
        if lower == "escape" && !hasCommand && !hasOtherModifiers {
            return .clearSelection
        }
        guard hasCommand && !hasOtherModifiers else { return nil }
        switch lower {
        case "c":
            return .copy(selectedId)
        case "x":
            return .cut(selectedId)
        default:
            return nil
        }
    }
}

enum HubComposerAttachmentTransferPlanner {
    struct StagedDraftItem: Equatable, Sendable {
        let id: String
        let name: String
        let isImage: Bool
        let mimeType: String
        let hasOriginalData: Bool
        let hasRemoteMedia: Bool

        var hasTransferableImageContent: Bool {
            isImage && (hasOriginalData || hasRemoteMedia)
        }
    }

    struct CutPlan: Equatable, Sendable {
        let attachmentId: String
        let imageIndex: Int
        let updatedDraftText: String
        let remainingIds: [String]
    }

    struct CrossBotMovePlan: Equatable, Sendable {
        let sourceBotId: String
        let sourceDraftKey: String
        let targetBotId: String
        let targetDraftKey: String
        let attachmentId: String
        let sourceImageIndex: Int
        let targetImageIndex: Int
        let updatedSourceDraft: String
        let updatedTargetDraft: String
    }

    static func imageIndex(of attachmentId: String, in items: [StagedDraftItem]) -> Int? {
        var imgIdx = 0
        for item in items where item.isImage {
            imgIdx += 1
            if item.id == attachmentId {
                return imgIdx
            }
        }
        return nil
    }

    static func planCut(
        attachmentId: String,
        items: [StagedDraftItem],
        draftText: String,
        clipboardWriteSucceeded: Bool
    ) -> CutPlan? {
        guard clipboardWriteSucceeded else { return nil }
        guard let item = items.first(where: { $0.id == attachmentId }), item.isImage else { return nil }
        guard let imgIdx = imageIndex(of: attachmentId, in: items) else { return nil }
        let updatedDraft = removeImageToken(from: draftText, removedIndex: imgIdx)
        let remainingIds = items.filter { $0.id != attachmentId }.map(\.id)
        return CutPlan(
            attachmentId: attachmentId,
            imageIndex: imgIdx,
            updatedDraftText: updatedDraft,
            remainingIds: remainingIds
        )
    }

    static func planCrossBotMove(
        sourceBotId: String,
        sourceDraftKey: String,
        targetBotId: String,
        attachmentId: String,
        sourceItems: [StagedDraftItem],
        targetItems: [StagedDraftItem],
        sourceDraftText: String,
        targetDraftText: String
    ) -> CrossBotMovePlan? {
        guard let sourceItem = sourceItems.first(where: { $0.id == attachmentId }),
              sourceItem.hasTransferableImageContent else {
            return nil
        }
        let drag = HubComposerImageDragPayload(
            sourceBotId: sourceBotId,
            sourceDraftKey: sourceDraftKey,
            attachmentId: attachmentId,
            filename: sourceItem.name,
            mimeType: sourceItem.mimeType
        )
        guard drag.canDropOnBot(targetBotId: targetBotId) else { return nil }
        guard let sourceImgIdx = imageIndex(of: attachmentId, in: sourceItems) else { return nil }
        let targetImgIdx = targetItems.filter(\.isImage).count + 1
        let trimmedTarget = targetBotId.trimmingCharacters(in: .whitespacesAndNewlines)
        let targetDraftKey = "bot:\(trimmedTarget)"
        let updatedSourceDraft = removeImageToken(from: sourceDraftText, removedIndex: sourceImgIdx)
        let updatedTargetDraft = insertImageToken(into: targetDraftText, index: targetImgIdx)
        return CrossBotMovePlan(
            sourceBotId: sourceBotId,
            sourceDraftKey: sourceDraftKey,
            targetBotId: trimmedTarget,
            targetDraftKey: targetDraftKey,
            attachmentId: attachmentId,
            sourceImageIndex: sourceImgIdx,
            targetImageIndex: targetImgIdx,
            updatedSourceDraft: updatedSourceDraft,
            updatedTargetDraft: updatedTargetDraft
        )
    }

    static func insertImageToken(into draft: String, index: Int) -> String {
        guard index > 0 else { return draft }
        let needLead = !draft.isEmpty && !(draft.last?.isWhitespace ?? false)
        return draft + (needLead ? " " : "") + "[Image #\(index)] "
    }

    private static let imageTokenRegex = try? NSRegularExpression(pattern: #"\[Image #(\d+)\]"#)

    static func removeImageToken(from draft: String, removedIndex: Int) -> String {
        guard !draft.isEmpty, removedIndex > 0 else { return draft }
        let ns = draft as NSString
        guard let regex = Self.imageTokenRegex else { return draft }
        let matches = regex.matches(in: draft, range: NSRange(location: 0, length: ns.length))
        guard !matches.isEmpty else { return draft }
        var out = ""
        out.reserveCapacity(draft.count)
        var cursor = 0
        for match in matches {
            let fullRange = match.range(at: 0)
            if fullRange.location > cursor {
                out.append(ns.substring(with: NSRange(location: cursor, length: fullRange.location - cursor)))
            }
            let numStr = ns.substring(with: match.range(at: 1))
            if let num = Int(numStr) {
                if num == removedIndex {
                    // Remove matching image token.
                } else if num > removedIndex {
                    out.append("[Image #\(num - 1)]")
                } else {
                    out.append(ns.substring(with: fullRange))
                }
            } else {
                out.append(ns.substring(with: fullRange))
            }
            cursor = fullRange.location + fullRange.length
        }
        if cursor < ns.length {
            out.append(ns.substring(from: cursor))
        }
        let collapsed = out.replacingOccurrences(of: #" {2,}"#, with: " ", options: .regularExpression)
        return collapsed.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "" : collapsed
    }
}
