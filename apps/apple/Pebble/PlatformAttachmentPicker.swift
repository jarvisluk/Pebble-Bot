import Foundation; import ImageIO; import ObjectiveC; import SwiftUI; import UniformTypeIdentifiers
#if canImport(UIKit)
import AVFoundation; import Observation; import Photos; import PhotosUI; import UIKit
#elseif canImport(AppKit)
import AppKit
#endif
struct HubPickedPhotoPlaceholder: Sendable { let localId: String; let filename: String }; struct HubPickedPhoto: Sendable { let data: Data; let filename: String; let mimeType: String }; enum HubPasteboardImageInput: @unchecked Sendable { case rawData(Data, String); case image(PlatformImage) }
@MainActor struct HubPickerAnchor {
    #if canImport(UIKit)
    weak var view: UIView?
    init(view: UIView? = nil) { self.view = view }
    #else
    init() {}
    #endif
}
func hubDecodePreviewImageSync(from data: Data, maxPixelSize: Int = 160) -> PlatformImage? {
    guard !data.isEmpty, let src = CGImageSourceCreateWithData(data as CFData, nil) else { return nil }; let opts: [CFString: Any] = [kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceCreateThumbnailWithTransform: true, kCGImageSourceShouldCacheImmediately: true, kCGImageSourceThumbnailMaxPixelSize: maxPixelSize]; guard let cg = CGImageSourceCreateThumbnailAtIndex(src, 0, opts as CFDictionary) ?? CGImageSourceCreateImageAtIndex(src, 0, [kCGImageSourceShouldCacheImmediately: true] as CFDictionary) else { return nil }
    #if canImport(UIKit)
    return UIImage(cgImage: cg)
    #elseif canImport(AppKit)
    return NSImage(cgImage: cg, size: NSSize(width: cg.width, height: cg.height))
    #endif
}
func hubPNGData(from image: PlatformImage) -> Data? {
    #if canImport(AppKit)
    if let cg = image.cgImage(forProposedRect: nil, context: nil, hints: nil) { return hubPNGData(from: cg) }; return nil
    #else
    return image.pngData()
    #endif
}
func hubNormalizePasteboardImage(_ input: HubPasteboardImageInput, filenameBase: String) -> (data: Data, filename: String, mimeType: String, preview: PlatformImage?)? {
    switch input {
    case let .rawData(raw, extHint): let fallbackName = extHint.isEmpty ? "\(filenameBase).png" : "\(filenameBase).\(extHint)"; let fallbackMime = UTType(filenameExtension: extHint)?.preferredMIMEType ?? "image/png"; let norm = hubNormalizeWebImageData(raw, filename: fallbackName, mimeType: fallbackMime); let preview = hubDecodePreviewImageSync(from: norm.data, maxPixelSize: 160); return (norm.data, norm.filename, norm.mimeType, preview)
    case let .image(img):
        #if canImport(UIKit)
        if let cg = img.cgImage, !hubImageHasAlpha(cg), let jpg = img.jpegData(compressionQuality: 0.86) { let preview = hubDecodePreviewImageSync(from: jpg, maxPixelSize: 160); return (jpg, "\(filenameBase).jpg", "image/jpeg", preview) }; if let png = img.pngData() { let preview = hubDecodePreviewImageSync(from: png, maxPixelSize: 160); return (png, "\(filenameBase).png", "image/png", preview) }; return nil
        #elseif canImport(AppKit)
        if let cg = img.cgImage(forProposedRect: nil, context: nil, hints: nil) { if !hubImageHasAlpha(cg), let jpg = hubJPEGData(from: cg, quality: 0.86) { let preview = hubDecodePreviewImageSync(from: jpg, maxPixelSize: 160); return (jpg, "\(filenameBase).jpg", "image/jpeg", preview) }; if let png = hubPNGData(from: cg) { let preview = hubDecodePreviewImageSync(from: png, maxPixelSize: 160); return (png, "\(filenameBase).png", "image/png", preview) } }; return nil
        #endif
    }
}
#if canImport(UIKit)
private var hubPickerCoordinatorAssocKey: UInt8 = 0
@MainActor private final class HubIOSPickerPresenter {
    static let shared = HubIOSPickerPresenter()
    private weak var activePicker: UIViewController?
    private var isPresentationInFlight = false
    private var pendingToken: UUID?
    func clearIfActive(_ picker: UIViewController) { if activePicker === picker { activePicker = nil; isPresentationInFlight = false } }
    func present(from sourceView: UIView?, makePicker: @escaping @MainActor () -> UIViewController, onError: @escaping @MainActor (String) -> Void) {
        if isPresentationInFlight { return }
        if let current = activePicker, current.presentingViewController != nil || current.isBeingPresented { return }
        let token = UUID()
        pendingToken = token
        let picker = makePicker()
        self.attemptPresent(token: token, sourceView: sourceView, picker: picker, waitAttempt: 0, onError: onError)
    }
    private func resolveNormalWindow(from sourceView: UIView?) -> UIWindow? { if let win = sourceView?.window, win.windowLevel == .normal, !win.isHidden, win.rootViewController != nil { return win }; let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }; let activeScenes = scenes.filter { $0.activationState == .foregroundActive }; let orderedScenes = activeScenes.isEmpty ? scenes : activeScenes; let normalWindows = orderedScenes.flatMap(\.windows).filter { $0.windowLevel == .normal && !$0.isHidden && $0.rootViewController != nil }; return normalWindows.first(where: \.isKeyWindow) ?? normalWindows.first ?? orderedScenes.flatMap(\.windows).first(where: { !$0.isHidden && $0.rootViewController != nil }) }
    private func topPresenter(from sourceView: UIView?) -> UIViewController? { guard var top = resolveNormalWindow(from: sourceView)?.rootViewController else { return nil }; while let presented = top.presentedViewController, !presented.isBeingDismissed { top = presented }; return top }
    private func attemptPresent(token: UUID, sourceView: UIView?, picker: UIViewController, waitAttempt: Int, onError: @escaping @MainActor (String) -> Void) {
        guard pendingToken == token else { return }; guard let top = topPresenter(from: sourceView) else { pendingToken = nil; onError(L.t("uploadFailed")); return }; if top is PHPickerViewController || top is UIDocumentPickerViewController || top is UIImagePickerController { pendingToken = nil; return }; let child = top.presentedViewController; let coordinator = child?.transitionCoordinator ?? top.transitionCoordinator; let decision = HubPickerPresentationGate.decide(hasPresentedChild: child != nil, childIsBeingDismissed: child?.isBeingDismissed == true, hasTransitionCoordinator: coordinator != nil, presenterIsBeingDismissed: top.isBeingDismissed, attempt: waitAttempt)
        switch decision {
        case .presentNow: pendingToken = nil; activePicker = picker; isPresentationInFlight = true; top.present(picker, animated: true) { [weak self, weak picker] in guard let self else { return }; if let picker, self.activePicker === picker { self.isPresentationInFlight = false } else if self.activePicker == nil { self.isPresentationInFlight = false } }; DispatchQueue.main.asyncAfter(deadline: .now() + .seconds(4)) { [weak self, weak picker] in guard let self, let picker, self.activePicker === picker, self.isPresentationInFlight else { return }; if picker.presentingViewController == nil && picker.viewIfLoaded?.window == nil { self.activePicker = nil }; self.isPresentationInFlight = false }
        case .waitForCoordinator: if let coordinator { coordinator.animate(alongsideTransition: nil) { [weak self] _ in DispatchQueue.main.async { self?.attemptPresent(token: token, sourceView: sourceView, picker: picker, waitAttempt: waitAttempt + 1, onError: onError) } } } else { DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(35)) { [weak self] in self?.attemptPresent(token: token, sourceView: sourceView, picker: picker, waitAttempt: waitAttempt + 1, onError: onError) } }
        case .retryAfterDelay: DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(35)) { [weak self] in self?.attemptPresent(token: token, sourceView: sourceView, picker: picker, waitAttempt: waitAttempt + 1, onError: onError) }
        case .fail: pendingToken = nil; onError(L.t("uploadFailed"))
        }
    }
}
@MainActor private final class HubPhotoPickerCoordinator: NSObject, PHPickerViewControllerDelegate, UIAdaptivePresentationControllerDelegate {
    private let onStarted: ([HubPickedPhotoPlaceholder]) -> Void; private let onItemReady: (String, HubPickedPhoto, PlatformImage?) -> Void; private let onItemFailed: (String, String) -> Void; private var completed = false
    init(onStarted: @escaping ([HubPickedPhotoPlaceholder]) -> Void, onItemReady: @escaping (String, HubPickedPhoto, PlatformImage?) -> Void, onItemFailed: @escaping (String, String) -> Void) { self.onStarted = onStarted; self.onItemReady = onItemReady; self.onItemFailed = onItemFailed }
    func presentationControllerDidDismiss(_ presentationController: UIPresentationController) { completed = true; HubIOSPickerPresenter.shared.clearIfActive(presentationController.presentedViewController) }
    func picker(_ picker: PHPickerViewController, didFinishPicking results: [PHPickerResult]) {
        HubIOSPickerPresenter.shared.clearIfActive(picker); picker.dismiss(animated: true); guard !completed else { return }; completed = true; guard !results.isEmpty else { return }; let ts = Int(Date().timeIntervalSince1970); var workItems: [(placeholder: HubPickedPhotoPlaceholder, provider: NSItemProvider)] = []; workItems.reserveCapacity(results.count); for (idx, res) in results.enumerated() { let suggested = (res.itemProvider.suggestedName ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let name = suggested.isEmpty ? "photo_\(ts)_\(idx).jpg" : suggested; let placeholder = HubPickedPhotoPlaceholder(localId: UUID().uuidString, filename: name); workItems.append((placeholder, res.itemProvider)) }; let placeholders = workItems.map(\.placeholder); onStarted(placeholders); let onItemReady = self.onItemReady; let onItemFailed = self.onItemFailed; let itemsToLoad = workItems; let maxConcurrent = 3
        Task.detached(priority: .userInitiated) { await withTaskGroup(of: Void.self) { group in var nextIndex = 0; let initial = min(maxConcurrent, itemsToLoad.count); while nextIndex < initial { let item = itemsToLoad[nextIndex]; nextIndex += 1; group.addTask { await Self.processSinglePhoto(placeholder: item.placeholder, provider: item.provider, onItemReady: onItemReady, onItemFailed: onItemFailed) } }; while await group.next() != nil { if nextIndex < itemsToLoad.count { let item = itemsToLoad[nextIndex]; nextIndex += 1; group.addTask { await Self.processSinglePhoto(placeholder: item.placeholder, provider: item.provider, onItemReady: onItemReady, onItemFailed: onItemFailed) } } } } }
    }
    private static func processSinglePhoto(placeholder: HubPickedPhotoPlaceholder, provider: NSItemProvider, onItemReady: @escaping @MainActor (String, HubPickedPhoto, PlatformImage?) -> Void, onItemFailed: @escaping @MainActor (String, String) -> Void) async { if let loaded = await loadPickedPhoto(from: provider, fallbackName: placeholder.filename) { await MainActor.run { onItemReady(placeholder.localId, loaded.photo, loaded.preview) } } else { await MainActor.run { onItemFailed(placeholder.localId, L.t("uploadFailed")) } } }
    private static func loadPickedPhoto(from provider: NSItemProvider, fallbackName: String) async -> (photo: HubPickedPhoto, preview: PlatformImage?)? {
        let preferredTypes = [UTType.jpeg.identifier, UTType.png.identifier, UTType.gif.identifier, UTType.webP.identifier, UTType.heic.identifier, UTType.image.identifier]; for typeId in preferredTypes where provider.hasItemConformingToTypeIdentifier(typeId) { if let fileData = await loadFileData(from: provider, typeIdentifier: typeId) { let rawName = fileData.filename.isEmpty ? fallbackName : fileData.filename; let ext = (rawName as NSString).pathExtension; let mime = UTType(filenameExtension: ext)?.preferredMIMEType ?? UTType(typeId)?.preferredMIMEType ?? "image/jpeg"; let norm = hubNormalizeWebImageData(fileData.data, filename: rawName, mimeType: mime); let preview = hubDecodePreviewImageSync(from: norm.data, maxPixelSize: 160); return (HubPickedPhoto(data: norm.data, filename: norm.filename, mimeType: norm.mimeType), preview) } }; if provider.canLoadObject(ofClass: UIImage.self), let image = await loadUIImage(from: provider) { if let jpg = image.jpegData(compressionQuality: 0.86) { let preview = hubDecodePreviewImageSync(from: jpg, maxPixelSize: 160); return (HubPickedPhoto(data: jpg, filename: hubReplaceFilenameExtension(fallbackName, newExt: "jpg"), mimeType: "image/jpeg"), preview) }; if let png = image.pngData() { let preview = hubDecodePreviewImageSync(from: png, maxPixelSize: 160); return (HubPickedPhoto(data: png, filename: hubReplaceFilenameExtension(fallbackName, newExt: "png"), mimeType: "image/png"), preview) } }; return nil
    }
    private static func loadFileData(from provider: NSItemProvider, typeIdentifier: String) async -> (data: Data, filename: String)? { await withCheckedContinuation { cont in provider.loadFileRepresentation(forTypeIdentifier: typeIdentifier) { url, _ in guard let url, let data = try? Data(contentsOf: url), !data.isEmpty else { cont.resume(returning: nil); return }; cont.resume(returning: (data, url.lastPathComponent)) } } }
    private static func loadUIImage(from provider: NSItemProvider) async -> UIImage? { await withCheckedContinuation { cont in provider.loadObject(ofClass: UIImage.self) { obj, _ in cont.resume(returning: obj as? UIImage) } } }
}
@MainActor private final class HubCameraPickerCoordinator: NSObject, UIImagePickerControllerDelegate, UINavigationControllerDelegate, UIAdaptivePresentationControllerDelegate {
    private let onStarted: ([HubPickedPhotoPlaceholder]) -> Void
    private let onItemReady: (String, HubPickedPhoto, PlatformImage?) -> Void
    private let onItemFailed: (String, String) -> Void
    private var completed = false
    init(onStarted: @escaping ([HubPickedPhotoPlaceholder]) -> Void, onItemReady: @escaping (String, HubPickedPhoto, PlatformImage?) -> Void, onItemFailed: @escaping (String, String) -> Void) {
        self.onStarted = onStarted; self.onItemReady = onItemReady; self.onItemFailed = onItemFailed
    }
    func presentationControllerDidDismiss(_ presentationController: UIPresentationController) {
        completed = true
        HubIOSPickerPresenter.shared.clearIfActive(presentationController.presentedViewController)
    }
    func imagePickerControllerDidCancel(_ picker: UIImagePickerController) {
        completed = true
        HubIOSPickerPresenter.shared.clearIfActive(picker)
        picker.dismiss(animated: true)
    }
    func imagePickerController(_ picker: UIImagePickerController, didFinishPickingMediaWithInfo info: [UIImagePickerController.InfoKey: Any]) {
        HubIOSPickerPresenter.shared.clearIfActive(picker)
        picker.dismiss(animated: true)
        guard !completed else { return }
        completed = true
        guard let image = (info[.editedImage] as? UIImage) ?? (info[.originalImage] as? UIImage) else { return }
        let ts = Int(Date().timeIntervalSince1970)
        let base = "camera_\(ts)"
        let localId = UUID().uuidString
        let placeholder = HubPickedPhotoPlaceholder(localId: localId, filename: "\(base).jpg")
        onStarted([placeholder])
        let onItemReady = self.onItemReady
        let onItemFailed = self.onItemFailed
        Task.detached(priority: .userInitiated) {
            if let norm = hubNormalizePasteboardImage(.image(image), filenameBase: base) {
                let photo = HubPickedPhoto(data: norm.data, filename: norm.filename, mimeType: norm.mimeType)
                await MainActor.run { onItemReady(localId, photo, norm.preview) }
            } else {
                await MainActor.run { onItemFailed(localId, L.t("uploadFailed")) }
            }
        }
    }
}
@MainActor private final class HubDocumentPickerCoordinator: NSObject, UIDocumentPickerDelegate, UIAdaptivePresentationControllerDelegate {
    private let onPicked: ([URL]) -> Void
    init(onPicked: @escaping ([URL]) -> Void) { self.onPicked = onPicked }
    func documentPicker(_ controller: UIDocumentPickerViewController, didPickDocumentsAt urls: [URL]) { HubIOSPickerPresenter.shared.clearIfActive(controller); if !urls.isEmpty { onPicked(urls) } }
    func documentPickerWasCancelled(_ controller: UIDocumentPickerViewController) { HubIOSPickerPresenter.shared.clearIfActive(controller) }
    func presentationControllerDidDismiss(_ presentationController: UIPresentationController) { HubIOSPickerPresenter.shared.clearIfActive(presentationController.presentedViewController) }
}

private struct HubSendableAssetBox: @unchecked Sendable {
    let asset: PHAsset
}

private final class HubOnceFlag: @unchecked Sendable {
    private let lock = NSLock()
    private var done = false
    func tryClaim() -> Bool {
        lock.lock()
        defer { lock.unlock() }
        if done { return false }
        done = true
        return true
    }
}

private struct HubRecentPhotoItem: Identifiable, Equatable {
    let id: String
    let asset: PHAsset
    static func == (lhs: Self, rhs: Self) -> Bool { lhs.id == rhs.id }
}

private final class HubPhotoLibraryObserverProxy: NSObject, PHPhotoLibraryChangeObserver, @unchecked Sendable {
    private let onLibraryChange: @Sendable () -> Void
    init(onLibraryChange: @escaping @Sendable () -> Void) {
        self.onLibraryChange = onLibraryChange
    }
    func photoLibraryDidChange(_ changeInstance: PHChange) {
        onLibraryChange()
    }
}

private struct HubSendablePhotoItemsBox: @unchecked Sendable {
    let items: [HubRecentPhotoItem]
}

@MainActor @Observable
private final class HubRecentPhotosStore {
    static let shared = HubRecentPhotosStore()

    var accessState: HubPhotoLibraryAccessState = .notDetermined
    var items: [HubRecentPhotoItem] = []
    var hasLoadedOnce: Bool = false

    @ObservationIgnored private static let fetchQueue = DispatchQueue(label: "ai.pebble.recent-photos.fetch", qos: .userInitiated)
    @ObservationIgnored private let imageManager = PHCachingImageManager()
    @ObservationIgnored private let thumbCache: NSCache<NSString, UIImage> = {
        let cache = NSCache<NSString, UIImage>()
        cache.countLimit = 48
        return cache
    }()
    @ObservationIgnored private var cachedAssets: [PHAsset] = []
    @ObservationIgnored private var cachedTargetSize: CGSize = .zero
    @ObservationIgnored private var isFetching = false
    @ObservationIgnored private var isDirty = true
    @ObservationIgnored private var pendingRefetch = false
    @ObservationIgnored private var observerProxy: HubPhotoLibraryObserverProxy?
    @ObservationIgnored private var foregroundToken: NSObjectProtocol?

    private static var defaultPrefetchPixelSize: CGFloat {
        // 108pt tile at 2.5x (~270px) stays crisp on 3x screens while decoding significantly faster than 3x.
        HubAttachmentSheetPolicy.recentPhotoTileSize * 2.5
    }

    private init() {
        accessState = Self.mapStatus(PHPhotoLibrary.authorizationStatus(for: .readWrite))
    }

    /// Zero-I/O prediction used on the '+' tap frame so sheet presentation never blocks on PhotoKit XPC.
    func predictedHasRecentPhotos() -> Bool {
        let mapped = Self.mapStatus(PHPhotoLibrary.authorizationStatus(for: .readWrite))
        if accessState != mapped {
            accessState = mapped
            isDirty = true
        }
        guard HubAttachmentSheetPolicy.shouldShowRecentPhotos(access: mapped) else { return false }
        return hasLoadedOnce ? !items.isEmpty : true
    }

    /// Warms recent assets and first-screen thumbnails off the main thread ONLY if permission is already granted.
    func warmIfAuthorized() {
        let mapped = Self.mapStatus(PHPhotoLibrary.authorizationStatus(for: .readWrite))
        accessState = mapped
        guard HubAttachmentSheetPolicy.shouldShowRecentPhotos(access: mapped) else { return }
        ensureObserversRegistered()
        refreshIfNeededInBackground(force: false)
    }

    func refreshIfNeededInBackground(force: Bool = false) {
        let mapped = Self.mapStatus(PHPhotoLibrary.authorizationStatus(for: .readWrite))
        let statusChanged = accessState != mapped
        accessState = mapped
        guard HubAttachmentSheetPolicy.shouldShowRecentPhotos(access: mapped) else {
            if !items.isEmpty { items = [] }
            stopCachingAll()
            hasLoadedOnce = true
            isDirty = false
            return
        }
        ensureObserversRegistered()
        if statusChanged { isDirty = true }
        guard force || !hasLoadedOnce || isDirty else { return }
        if isFetching {
            pendingRefetch = true
            return
        }
        isFetching = true
        isDirty = false
        let fetchLimit = HubAttachmentSheetPolicy.recentPhotoFetchLimit
        let prefetchCount = HubAttachmentSheetPolicy.recentPhotoPrefetchCount
        let targetPx = Self.defaultPrefetchPixelSize
        let manager = self.imageManager
        let cache = self.thumbCache

        Self.fetchQueue.async {
            let opts = PHFetchOptions()
            opts.sortDescriptors = [NSSortDescriptor(key: "creationDate", ascending: false)]
            opts.fetchLimit = fetchLimit
            let result = PHAsset.fetchAssets(with: .image, options: opts)
            var fetched: [HubRecentPhotoItem] = []
            fetched.reserveCapacity(result.count)
            result.enumerateObjects { asset, _, _ in
                fetched.append(HubRecentPhotoItem(id: asset.localIdentifier, asset: asset))
            }

            let targetSize = CGSize(width: targetPx, height: targetPx)
            let prefetchOpts = PHImageRequestOptions()
            prefetchOpts.deliveryMode = .opportunistic
            prefetchOpts.resizeMode = .fast
            prefetchOpts.isNetworkAccessAllowed = true
            let headItems = Array(fetched.prefix(prefetchCount))
            for item in headItems where cache.object(forKey: item.id as NSString) == nil {
                let itemId = item.id
                manager.requestImage(for: item.asset, targetSize: targetSize, contentMode: .aspectFill, options: prefetchOpts) { img, _ in
                    if let img {
                        cache.setObject(img, forKey: itemId as NSString)
                    }
                }
            }

            let boxed = HubSendablePhotoItemsBox(items: fetched)
            Task { @MainActor [weak self] in
                self?.finishBackgroundFetch(boxed.items, targetSize: targetSize)
            }
        }
    }

    private func finishBackgroundFetch(_ fetched: [HubRecentPhotoItem], targetSize: CGSize) {
        isFetching = false
        hasLoadedOnce = true
        let changed = items != fetched
        if changed {
            items = fetched
            updateCachingWindow(for: fetched, targetSize: targetSize)
        } else if cachedAssets.isEmpty && !fetched.isEmpty {
            updateCachingWindow(for: fetched, targetSize: targetSize)
        }
        if pendingRefetch {
            pendingRefetch = false
            if isDirty {
                refreshIfNeededInBackground(force: false)
            }
        }
    }

    private func updateCachingWindow(for newItems: [HubRecentPhotoItem], targetSize: CGSize) {
        let nextAssets = Array(newItems.prefix(HubAttachmentSheetPolicy.recentPhotoPrefetchCount).map(\.asset))
        let opts = PHImageRequestOptions()
        opts.deliveryMode = .opportunistic
        opts.resizeMode = .fast
        opts.isNetworkAccessAllowed = true
        if !cachedAssets.isEmpty {
            imageManager.stopCachingImages(for: cachedAssets, targetSize: cachedTargetSize, contentMode: .aspectFill, options: opts)
        }
        cachedAssets = nextAssets
        cachedTargetSize = targetSize
        if !nextAssets.isEmpty {
            imageManager.startCachingImages(for: nextAssets, targetSize: targetSize, contentMode: .aspectFill, options: opts)
        }
    }

    private func stopCachingAll() {
        guard !cachedAssets.isEmpty else { return }
        imageManager.stopCachingImagesForAllAssets()
        cachedAssets = []
    }

    private func ensureObserversRegistered() {
        if observerProxy == nil {
            let proxy = HubPhotoLibraryObserverProxy { [weak self] in
                Task { @MainActor [weak self] in
                    guard let self else { return }
                    self.isDirty = true
                    self.refreshIfNeededInBackground(force: false)
                }
            }
            observerProxy = proxy
            PHPhotoLibrary.shared().register(proxy)
        }
        if foregroundToken == nil {
            foregroundToken = NotificationCenter.default.addObserver(
                forName: UIApplication.willEnterForegroundNotification,
                object: nil,
                queue: .main
            ) { [weak self] _ in
                MainActor.assumeIsolated {
                    guard let self else { return }
                    self.isDirty = true
                    self.warmIfAuthorized()
                }
            }
        }
    }

    func cachedThumbnail(for id: String) -> UIImage? {
        thumbCache.object(forKey: id as NSString)
    }

    @discardableResult
    func requestThumbnail(
        for item: HubRecentPhotoItem,
        pixelSize: CGFloat,
        onImage: @escaping @MainActor (UIImage) -> Void
    ) -> PHImageRequestID {
        let key = item.id as NSString
        if let existing = thumbCache.object(forKey: key) {
            onImage(existing)
            return PHInvalidImageRequestID
        }
        let reqOpts = PHImageRequestOptions()
        reqOpts.deliveryMode = .opportunistic
        reqOpts.resizeMode = .fast
        reqOpts.isNetworkAccessAllowed = true
        let target = CGSize(width: pixelSize, height: pixelSize)
        let cache = self.thumbCache
        let itemId = item.id
        return imageManager.requestImage(for: item.asset, targetSize: target, contentMode: .aspectFill, options: reqOpts) { img, _ in
            guard let img else { return }
            cache.setObject(img, forKey: itemId as NSString)
            Task { @MainActor in
                onImage(img)
            }
        }
    }

    func cancelThumbnailRequest(_ requestId: PHImageRequestID) {
        guard requestId != PHInvalidImageRequestID else { return }
        imageManager.cancelImageRequest(requestId)
    }

    func exportAssets(
        selectedIds: [String],
        onStarted: @escaping @MainActor ([HubPickedPhotoPlaceholder]) -> Void,
        onItemReady: @escaping @MainActor (String, HubPickedPhoto, PlatformImage?) -> Void,
        onItemFailed: @escaping @MainActor (String, String) -> Void
    ) {
        let byId = Dictionary(uniqueKeysWithValues: items.map { ($0.id, $0.asset) })
        let orderedAssets = selectedIds.compactMap { byId[$0] }
        guard !orderedAssets.isEmpty else { return }
        let ts = Int(Date().timeIntervalSince1970)
        // Build placeholders immediately without blocking main thread on PHAssetResource XPC lookups.
        var workItems: [(placeholder: HubPickedPhotoPlaceholder, assetBox: HubSendableAssetBox)] = []
        workItems.reserveCapacity(orderedAssets.count)
        for (idx, asset) in orderedAssets.enumerated() {
            let fallbackName = "photo_\(ts)_\(idx).jpg"
            let placeholder = HubPickedPhotoPlaceholder(localId: UUID().uuidString, filename: fallbackName)
            workItems.append((placeholder, HubSendableAssetBox(asset: asset)))
        }
        onStarted(workItems.map(\.placeholder))
        let maxConcurrent = 3
        let itemsToLoad = workItems
        Task.detached(priority: .userInitiated) {
            await withTaskGroup(of: Void.self) { group in
                var nextIndex = 0
                let initial = min(maxConcurrent, itemsToLoad.count)
                while nextIndex < initial {
                    let entry = itemsToLoad[nextIndex]
                    nextIndex += 1
                    group.addTask {
                        await Self.loadSingleAsset(placeholder: entry.placeholder, assetBox: entry.assetBox, onItemReady: onItemReady, onItemFailed: onItemFailed)
                    }
                }
                while await group.next() != nil {
                    if nextIndex < itemsToLoad.count {
                        let entry = itemsToLoad[nextIndex]
                        nextIndex += 1
                        group.addTask {
                            await Self.loadSingleAsset(placeholder: entry.placeholder, assetBox: entry.assetBox, onItemReady: onItemReady, onItemFailed: onItemFailed)
                        }
                    }
                }
            }
        }
    }

    private static func loadSingleAsset(
        placeholder: HubPickedPhotoPlaceholder,
        assetBox: HubSendableAssetBox,
        onItemReady: @escaping @MainActor (String, HubPickedPhoto, PlatformImage?) -> Void,
        onItemFailed: @escaping @MainActor (String, String) -> Void
    ) async {
        let resolvedName: String = {
            let resName = PHAssetResource.assetResources(for: assetBox.asset).first?.originalFilename.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
            return resName.isEmpty ? placeholder.filename : resName
        }()
        let result: (data: Data, uti: String?)? = await withCheckedContinuation { cont in
            let opts = PHImageRequestOptions()
            opts.version = .current
            opts.deliveryMode = .highQualityFormat
            opts.isNetworkAccessAllowed = true
            let once = HubOnceFlag()
            PHImageManager.default().requestImageDataAndOrientation(for: assetBox.asset, options: opts) { data, dataUTI, _, _ in
                guard once.tryClaim() else { return }
                if let data, !data.isEmpty {
                    cont.resume(returning: (data, dataUTI))
                } else {
                    cont.resume(returning: nil)
                }
            }
        }
        guard let result else {
            await MainActor.run { onItemFailed(placeholder.localId, L.t("uploadFailed")) }
            return
        }
        let ext = (resolvedName as NSString).pathExtension
        let mime = UTType(filenameExtension: ext)?.preferredMIMEType
            ?? (result.uti.flatMap { UTType($0)?.preferredMIMEType })
            ?? "image/jpeg"
        let norm = hubNormalizeWebImageData(result.data, filename: resolvedName, mimeType: mime)
        let preview = hubDecodePreviewImageSync(from: norm.data, maxPixelSize: 160)
        let photo = HubPickedPhoto(data: norm.data, filename: norm.filename, mimeType: norm.mimeType)
        await MainActor.run { onItemReady(placeholder.localId, photo, preview) }
    }

    private static func mapStatus(_ status: PHAuthorizationStatus) -> HubPhotoLibraryAccessState {
        switch status {
        case .authorized: return .authorized
        case .limited: return .limited
        case .notDetermined: return .notDetermined
        case .denied, .restricted: return .denied
        @unknown default: return .denied
        }
    }
}

private struct HubRecentPhotoTileView: View {
    @Environment(\.palette) private var p
    @Environment(\.displayScale) private var displayScale

    let item: HubRecentPhotoItem
    let tileSize: CGFloat
    let cornerRadius: CGFloat
    let isSelected: Bool
    let onToggle: () -> Void

    @State private var thumbnail: UIImage?
    @State private var requestId: PHImageRequestID = PHInvalidImageRequestID

    init(
        item: HubRecentPhotoItem,
        tileSize: CGFloat,
        cornerRadius: CGFloat,
        isSelected: Bool,
        onToggle: @escaping () -> Void
    ) {
        self.item = item
        self.tileSize = tileSize
        self.cornerRadius = cornerRadius
        self.isSelected = isSelected
        self.onToggle = onToggle
        self._thumbnail = State(initialValue: HubRecentPhotosStore.shared.cachedThumbnail(for: item.id))
    }

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
        Button(action: onToggle) {
            ZStack(alignment: .topTrailing) {
                Group {
                    if let thumb = thumbnail {
                        Image(uiImage: thumb)
                            .resizable()
                            .scaledToFill()
                    } else {
                        p.s1
                    }
                }
                .frame(width: tileSize, height: tileSize)
                .clipShape(shape)
                .overlay(
                    shape.stroke(isSelected ? Color.blue : p.s2.opacity(0.6), lineWidth: isSelected ? 2 : 0.5)
                )

                ZStack {
                    if isSelected {
                        Circle()
                            .fill(Color.blue)
                            .frame(width: 22, height: 22)
                        Image(systemName: "checkmark")
                            .font(AppFont.font(.caption, weight: .bold))
                            .foregroundStyle(Color.white)
                    } else {
                        Circle()
                            .fill(Color.black.opacity(0.28))
                            .frame(width: 22, height: 22)
                            .overlay(Circle().stroke(Color.white.opacity(0.9), lineWidth: 1.5))
                    }
                }
                .padding(8)
                .accessibilityHidden(true)
            }
            .frame(width: tileSize, height: tileSize)
            .contentShape(shape)
        }
        .buttonStyle(PressStyle())
        .accessibilityLabel(L.t("attachRecentPhotoItem"))
        .help(L.t("attachRecentPhotoItem"))
        .accessibilityAddTraits(isSelected ? [.isSelected] : [])
        .onAppear {
            if thumbnail == nil {
                if let cached = HubRecentPhotosStore.shared.cachedThumbnail(for: item.id) {
                    thumbnail = cached
                } else {
                    let px = tileSize * min(max(displayScale, 2.0), 2.5)
                    requestId = HubRecentPhotosStore.shared.requestThumbnail(for: item, pixelSize: px) { img in
                        thumbnail = img
                    }
                }
            }
        }
        .onDisappear {
            if requestId != PHInvalidImageRequestID {
                HubRecentPhotosStore.shared.cancelThumbnailRequest(requestId)
                requestId = PHInvalidImageRequestID
            }
        }
    }
}

private enum HubIOSAttachmentPendingAction {
    case pickPhotos
    case takePhoto
    case pickFiles
    case pasteClipboard
    case scheduleWakeup
}

private struct HubIOSAttachmentSheet: View {
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.dismiss) private var dismiss

    var accentColor: Color
    var accentTextColor: Color
    var clipboardHasAttachments: Bool
    var photosCardLabel: String
    var cameraCardLabel: String
    var fileShortLabel: String
    var fileAccessibilityLabel: String
    var pasteClipboardLabel: String
    var wakeupShortLabel: String?
    var wakeupAccessibilityLabel: String?
    var onLayoutMetricsChange: (_ hasRecentPhotos: Bool, _ hasPhotoSelection: Bool, _ showLimitHint: Bool, _ measuredHeight: CGFloat?) -> Void
    var onSelectAction: (HubIOSAttachmentPendingAction) -> Void
    var onAddRecentPhotos: ([String], HubRecentPhotosStore) -> Void

    private let photosStore = HubRecentPhotosStore.shared
    @State private var selection = HubRecentPhotoSelectionState()
    @State private var limitWarning = false
    @State private var measuredContentHeight: CGFloat? = nil

    private let tileSize: CGFloat = HubAttachmentSheetPolicy.recentPhotoTileSize
    private let photoCornerRadius: CGFloat = HubAttachmentSheetPolicy.recentPhotoCornerRadius
    private let actionCornerRadius: CGFloat = HubAttachmentSheetPolicy.actionTileCornerRadius

    private var isAuthorizedForPhotos: Bool {
        HubAttachmentSheetPolicy.shouldShowRecentPhotos(access: photosStore.accessState)
    }

    private var isLoadingInitialPhotos: Bool {
        isAuthorizedForPhotos && !photosStore.hasLoadedOnce && photosStore.items.isEmpty
    }

    private var hasRecentPhotos: Bool {
        isLoadingInitialPhotos || HubAttachmentSheetPolicy.shouldShowRecentPhotoStrip(
            access: photosStore.accessState,
            photoCount: photosStore.items.count
        )
    }

    private var needsVerticalScroll: Bool {
        (measuredContentHeight ?? 0) > HubAttachmentSheetPolicy.maxCompactSheetHeight
    }

    private var tileFill: Color { p.dark ? p.s1 : p.float }
    private var tileStroke: Color { p.s2.opacity(p.dark ? 0.65 : 0.9) }

    var body: some View {
        Group {
            if needsVerticalScroll {
                ScrollView {
                    sheetContent
                }
                .scrollBounceBehavior(.basedOnSize)
            } else {
                // Avoid wrapping compact action buttons in a vertical ScrollView so UIKit's
                // UIScrollView.delaysContentTouches never adds ~150ms tap latency.
                sheetContent
                    .frame(maxWidth: .infinity, maxHeight: compact ? .infinity : nil, alignment: .top)
            }
        }
        .frame(idealWidth: compact ? nil : 420, alignment: .top)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("chat.attach.sheet")
        .onAppear {
            photosStore.refreshIfNeededInBackground()
            reportLayoutMetrics()
        }
        .onChange(of: photosStore.items) { _, _ in
            reportLayoutMetrics()
        }
        .onChange(of: photosStore.hasLoadedOnce) { _, _ in
            reportLayoutMetrics()
        }
    }

    @ViewBuilder
    private var sheetContent: some View {
        VStack(alignment: .leading, spacing: HubAttachmentSheetPolicy.sectionSpacing) {
            if hasRecentPhotos {
                recentPhotosStrip
            }
            if hasRecentPhotos && !selection.isEmpty {
                selectionConfirmBar
            }
            if clipboardHasAttachments {
                clipboardPasteRow
            }
            actionGridRow
        }
        .padding(.top, 40)
        .padding(.bottom, compact ? 6 : 24)
        .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height in
            guard height.isFinite, height > 0 else { return }
            if let prev = measuredContentHeight, abs(prev - height) < 1 { return }
            measuredContentHeight = height
            reportLayoutMetrics()
        }
    }

    private func reportLayoutMetrics() {
        onLayoutMetricsChange(
            hasRecentPhotos,
            !selection.isEmpty,
            limitWarning || selection.isAtLimit,
            measuredContentHeight
        )
    }

    @ViewBuilder
    private var recentPhotosStrip: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            LazyHStack(spacing: HubAttachmentSheetPolicy.recentPhotoSpacing) {
                if isLoadingInitialPhotos {
                    ForEach(0..<4, id: \.self) { _ in
                        RoundedRectangle(cornerRadius: photoCornerRadius, style: .continuous)
                            .fill(p.s1)
                            .frame(width: tileSize, height: tileSize)
                            .accessibilityHidden(true)
                    }
                } else {
                    ForEach(photosStore.items) { item in
                        HubRecentPhotoTileView(
                            item: item,
                            tileSize: tileSize,
                            cornerRadius: photoCornerRadius,
                            isSelected: selection.isSelected(item.id)
                        ) {
                            withAnimation(.easeOut(duration: 0.14)) {
                                let toggled = selection.toggle(item.id)
                                limitWarning = !toggled && selection.isAtLimit
                                reportLayoutMetrics()
                            }
                        }
                    }
                }
            }
            .padding(.horizontal, 16)
        }
        .frame(height: tileSize)
        .accessibilityIdentifier("chat.attach.recentPhotos")
    }

    @ViewBuilder
    private var selectionConfirmBar: some View {
        VStack(alignment: .leading, spacing: 6) {
            Button {
                let ids = selection.selectedIds
                let store = photosStore
                dismiss()
                onAddRecentPhotos(ids, store)
            } label: {
                Text(L.t("attachAddSelected", ["n": "\(selection.count)"]))
                    .font(AppFont.font(.body, weight: .semibold))
                    .foregroundStyle(accentTextColor)
                    .frame(maxWidth: .infinity)
            }
            .buttonStyle(.borderedProminent)
            .buttonBorderShape(.roundedRectangle(radius: 16))
            .tint(accentColor)
            .controlSize(platformControlSize)
            .accessibilityIdentifier("chat.attach.addSelected")

            if limitWarning || selection.isAtLimit {
                Text(L.t("attachPhotoLimitHint", ["max": "\(selection.maxSelection)"]))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .frame(maxWidth: .infinity, alignment: .center)
            }
        }
        .padding(.horizontal, 16)
        .transition(.opacity.combined(with: .move(edge: .top)))
    }

    @ViewBuilder
    private var clipboardPasteRow: some View {
        Button {
            onSelectAction(.pasteClipboard)
            dismiss()
        } label: {
            HStack(spacing: 10) {
                Image(systemName: "doc.on.clipboard")
                    .font(AppFont.font(.cardTitle, weight: .regular))
                    .foregroundStyle(p.text2)
                    .accessibilityHidden(true)
                Text(pasteClipboardLabel)
                    .font(AppFont.font(.secondary, weight: .medium))
                    .foregroundStyle(p.text)
                    .lineLimit(1)
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 12)
            .frame(maxWidth: .infinity, minHeight: max(platformMinHitTarget, 48))
            .background(tileFill, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 16, style: .continuous)
                    .stroke(tileStroke, lineWidth: 0.5)
            )
            .contentShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
        }
        .buttonStyle(PressStyle())
        .padding(.horizontal, 16)
        .accessibilityLabel(pasteClipboardLabel)
        .accessibilityIdentifier("chat.attach.paste")
    }

    @ViewBuilder
    private var actionGridRow: some View {
        let hasWakeup = !(wakeupShortLabel ?? "").isEmpty
        let actions = HubAttachmentSheetPolicy.gridActions(hasWakeup: hasWakeup)
        HStack(spacing: HubAttachmentSheetPolicy.actionGridSpacing) {
            ForEach(Array(actions.enumerated()), id: \.offset) { _, kind in
                switch kind {
                case .photos:
                    gridActionTile(
                        title: photosCardLabel,
                        accessibilityLabel: photosCardLabel,
                        systemImage: "photo",
                        identifier: "chat.attach.photos"
                    ) {
                        onSelectAction(.pickPhotos)
                        dismiss()
                    }
                case .camera:
                    gridActionTile(
                        title: cameraCardLabel,
                        accessibilityLabel: cameraCardLabel,
                        systemImage: "camera",
                        identifier: "chat.attach.camera"
                    ) {
                        onSelectAction(.takePhoto)
                        dismiss()
                    }
                case .files:
                    gridActionTile(
                        title: fileShortLabel,
                        accessibilityLabel: fileAccessibilityLabel,
                        systemImage: "folder",
                        identifier: "chat.attach.files"
                    ) {
                        onSelectAction(.pickFiles)
                        dismiss()
                    }
                case .scheduleWakeup:
                    gridActionTile(
                        title: wakeupShortLabel ?? "",
                        accessibilityLabel: wakeupAccessibilityLabel ?? wakeupShortLabel ?? "",
                        systemImage: "alarm",
                        identifier: "chat.attach.wakeup"
                    ) {
                        onSelectAction(.scheduleWakeup)
                        dismiss()
                    }
                }
            }
        }
        .padding(.horizontal, 16)
    }

    @ViewBuilder
    private func gridActionTile(
        title: String,
        accessibilityLabel: String,
        systemImage: String,
        identifier: String,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            VStack(spacing: 9) {
                Image(systemName: systemImage)
                    .font(AppFont.font(.hero, weight: .regular))
                    .foregroundStyle(p.text)
                    .accessibilityHidden(true)
                Text(title)
                    .font(AppFont.font(.secondary, weight: .medium))
                    .foregroundStyle(p.text2)
                    .lineLimit(1)
                    .minimumScaleFactor(0.75)
            }
            .padding(.vertical, 14)
            .padding(.horizontal, 6)
            .frame(maxWidth: .infinity, minHeight: HubAttachmentSheetPolicy.actionTileMinHeight)
            .background(tileFill, in: RoundedRectangle(cornerRadius: actionCornerRadius, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: actionCornerRadius, style: .continuous)
                    .stroke(tileStroke, lineWidth: 0.5)
            )
            .contentShape(RoundedRectangle(cornerRadius: actionCornerRadius, style: .continuous))
        }
        .buttonStyle(PressStyle())
        .accessibilityLabel(accessibilityLabel)
        .accessibilityIdentifier(identifier)
    }
}
#endif
#if canImport(AppKit)
@MainActor private var hubIsPresentingMacOpenPanel = false
#endif
struct HubAttachmentMenuButton: View {
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    var inDesktopSidebar: Bool
    var accentColor: Color? = nil
    var accentTextColor: Color? = nil
    var attachLabel: String
    var helpLabel: String
    var photosCardLabel: String
    var cameraCardLabel: String
    var fileShortLabel: String? = nil
    var chooseFileLabel: String
    var chooseFileDesc: String = ""
    var pasteClipboardLabel: String
    var pasteClipboardDesc: String = ""
    var wakeupShortLabel: String? = nil
    var wakeupLabel: String? = nil
    var wakeupDesc: String? = nil
    var onPickPhotos: @MainActor (HubPickerAnchor) -> Void
    var onTakePhoto: @MainActor (HubPickerAnchor) -> Void
    var onPickFiles: @MainActor (HubPickerAnchor) -> Void
    var onPasteClipboard: @MainActor () -> Void
    var onScheduleWakeup: (@MainActor () -> Void)? = nil
    var onRecentPhotosStarted: (@MainActor ([HubPickedPhotoPlaceholder]) -> Void)? = nil
    var onRecentPhotoReady: (@MainActor (String, HubPickedPhoto, PlatformImage?) -> Void)? = nil
    var onRecentPhotoFailed: (@MainActor (String, String) -> Void)? = nil

    #if canImport(UIKit)
    @State private var showAttachSheet = false
    @State private var sheetClipboardHasAttachments = false
    @State private var sheetHasRecentPhotos = false
    @State private var sheetHasPhotoSelection = false
    @State private var sheetShowLimitHint = false
    @State private var sheetMeasuredHeight: CGFloat? = nil
    @State private var sheetDetent: PresentationDetent = .height(HubAttachmentSheetPolicy.compactSheetHeight(
        hasRecentPhotos: false,
        hasClipboardAttachment: false,
        hasPhotoSelection: false,
        showLimitHint: false
    ))
    @State private var pendingAction: HubIOSAttachmentPendingAction? = nil

    private var estimatedCompactSheetHeight: CGFloat {
        HubAttachmentSheetPolicy.compactSheetHeight(
            hasRecentPhotos: sheetHasRecentPhotos,
            hasClipboardAttachment: sheetClipboardHasAttachments,
            hasPhotoSelection: sheetHasPhotoSelection,
            showLimitHint: sheetShowLimitHint
        )
    }

    private var targetCompactSheetHeight: CGFloat {
        HubAttachmentSheetPolicy.resolvedDetentHeight(
            estimated: estimatedCompactSheetHeight,
            measured: sheetMeasuredHeight
        )
    }
    #elseif canImport(AppKit)
    @State private var macClipboardHasAttachments = false
    @State private var macPasteboardChangeCount = -1
    #endif

    var body: some View {
        #if canImport(UIKit)
        Button {
            hubDismissKeyboard()
            // Pure in-memory reads so the sheet begins animating on the exact tap frame with zero XPC/PhotoKit stalls.
            let hasClipboard = HubIOSPasteboardAttachmentCache.shared.hasImagesNonBlocking()
            let hasRecent = HubRecentPhotosStore.shared.predictedHasRecentPhotos()
            sheetClipboardHasAttachments = hasClipboard
            sheetHasRecentPhotos = hasRecent
            sheetHasPhotoSelection = false
            sheetShowLimitHint = false
            sheetMeasuredHeight = nil
            sheetDetent = .height(HubAttachmentSheetPolicy.compactSheetHeight(
                hasRecentPhotos: hasRecent,
                hasClipboardAttachment: hasClipboard,
                hasPhotoSelection: false,
                showLimitHint: false
            ))
            pendingAction = nil
            showAttachSheet = true
            HubRecentPhotosStore.shared.refreshIfNeededInBackground()
        } label: {
            Image(systemName: "plus")
                .font(AppFont.font(.cardTitle, weight: .semibold))
                .foregroundStyle(p.text)
                .frame(width: platformMinHitTarget, height: platformMinHitTarget)
                .contentShape(Circle())
        }
        .buttonStyle(.plain)
        .accessibilityLabel(attachLabel)
        .help(helpLabel)
        .accessibilityIdentifier("chat.composer.attach")
        .onAppear {
            // Warm clipboard metadata & recent photos off main thread when already authorized (never prompts).
            _ = HubIOSPasteboardAttachmentCache.shared.hasImagesNonBlocking()
            HubRecentPhotosStore.shared.warmIfAuthorized()
        }
        .sheet(isPresented: $showAttachSheet, onDismiss: {
            guard let act = pendingAction else { return }
            pendingAction = nil
            let anchor = HubPickerAnchor()
            switch act {
            case .pickPhotos: onPickPhotos(anchor)
            case .takePhoto: onTakePhoto(anchor)
            case .pickFiles: onPickFiles(anchor)
            case .pasteClipboard: onPasteClipboard()
            case .scheduleWakeup: onScheduleWakeup?()
            }
        }) {
            HubIOSAttachmentSheet(
                accentColor: accentColor ?? p.accent,
                accentTextColor: accentTextColor ?? p.onAccent,
                clipboardHasAttachments: sheetClipboardHasAttachments,
                photosCardLabel: photosCardLabel,
                cameraCardLabel: cameraCardLabel,
                fileShortLabel: fileShortLabel ?? chooseFileLabel,
                fileAccessibilityLabel: chooseFileLabel,
                pasteClipboardLabel: pasteClipboardLabel,
                wakeupShortLabel: onScheduleWakeup != nil ? (wakeupShortLabel ?? wakeupLabel) : nil,
                wakeupAccessibilityLabel: onScheduleWakeup != nil ? wakeupLabel : nil,
                onLayoutMetricsChange: { hasRecent, hasSelection, showLimit, measured in
                    let prevTarget = targetCompactSheetHeight
                    let changed = sheetHasRecentPhotos != hasRecent
                        || sheetHasPhotoSelection != hasSelection
                        || sheetShowLimitHint != showLimit
                        || sheetMeasuredHeight != measured
                    guard changed else { return }
                    sheetHasRecentPhotos = hasRecent
                    sheetHasPhotoSelection = hasSelection
                    sheetShowLimitHint = showLimit
                    sheetMeasuredHeight = measured
                    let nextEstimate = HubAttachmentSheetPolicy.compactSheetHeight(
                        hasRecentPhotos: hasRecent,
                        hasClipboardAttachment: sheetClipboardHasAttachments,
                        hasPhotoSelection: hasSelection,
                        showLimitHint: showLimit
                    )
                    let nextHeight = HubAttachmentSheetPolicy.resolvedDetentHeight(
                        estimated: nextEstimate,
                        measured: measured
                    )
                    if abs(nextHeight - prevTarget) >= 1, sheetDetent != .large {
                        withAnimation(.easeOut(duration: 0.18)) {
                            sheetDetent = .height(nextHeight)
                        }
                    }
                },
                onSelectAction: { action in
                    pendingAction = action
                },
                onAddRecentPhotos: { ids, store in
                    guard let onStarted = onRecentPhotosStarted,
                          let onReady = onRecentPhotoReady,
                          let onFailed = onRecentPhotoFailed else { return }
                    store.exportAssets(
                        selectedIds: ids,
                        onStarted: onStarted,
                        onItemReady: onReady,
                        onItemFailed: onFailed
                    )
                }
            )
            .environment(\.palette, p)
            .environment(\.colorScheme, p.dark ? .dark : .light)
            .environment(\.hubCompact, compact)
            .hubSheetFrame(width: 460, height: 340)
            .hubCompactFitDetents(
                compact,
                height: targetCompactSheetHeight,
                selection: $sheetDetent,
                allowLarge: HubAttachmentSheetPolicy.shouldIncludeLargeDetent(forHeight: targetCompactSheetHeight)
            )
            .presentationDragIndicator(.visible)
        }
        #else
        Group {
            if macClipboardHasAttachments || onScheduleWakeup != nil {
                Menu {
                    if macClipboardHasAttachments {
                        Button { onPasteClipboard() } label: {
                            Image(systemName: "doc.on.clipboard")
                            Text(pasteClipboardLabel)
                            if !pasteClipboardDesc.isEmpty { Text(pasteClipboardDesc) }
                        }
                    }
                    Button { onPickFiles(HubPickerAnchor()) } label: {
                        Image(systemName: "doc")
                        Text(chooseFileLabel)
                        if !chooseFileDesc.isEmpty { Text(chooseFileDesc) }
                    }
                    if let wakeupLabel, !wakeupLabel.isEmpty, let onScheduleWakeup {
                        Divider()
                        Button { onScheduleWakeup() } label: {
                            Image(systemName: "clock.badge.checkmark")
                            Text(wakeupLabel)
                            if let wakeupDesc, !wakeupDesc.isEmpty { Text(wakeupDesc) }
                        }
                    }
                } label: { Image(systemName: "plus").font(AppFont.font(.cardTitle, weight: .semibold)).foregroundStyle(p.text).frame(width: composerInlineActionSize, height: composerInlineActionSize).contentShape(Circle()) }.menuStyle(.borderlessButton).menuIndicator(.hidden)
                .buttonStyle(.plain)
                .help(helpLabel).accessibilityLabel(attachLabel).accessibilityIdentifier("chat.composer.attach")
            } else { Button { onPickFiles(HubPickerAnchor()) } label: { Image(systemName: "plus").font(AppFont.font(.cardTitle, weight: .semibold)).frame(width: platformMinHitTarget, height: platformMinHitTarget).contentShape(Circle()) }.composerInlineIconButton(onCard: inDesktopSidebar).help(helpLabel).accessibilityLabel(attachLabel).accessibilityIdentifier("chat.composer.attach") }
        }.onAppear { refreshMacPasteboardState() }.onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in refreshMacPasteboardState() }
        #endif
    }
    #if canImport(AppKit)
    private func refreshMacPasteboardState() { let count = NSPasteboard.general.changeCount; guard count != macPasteboardChangeCount else { return }; macPasteboardChangeCount = count; macClipboardHasAttachments = hubPasteboardHasAttachments() }
    #endif
}
@MainActor func hubPresentPhotoPicker(from anchor: HubPickerAnchor? = nil, maxSelectionCount: Int = 5, onStarted: @escaping @MainActor ([HubPickedPhotoPlaceholder]) -> Void, onItemReady: @escaping @MainActor (String, HubPickedPhoto, PlatformImage?) -> Void, onItemFailed: @escaping @MainActor (String, String) -> Void, onError: @escaping @MainActor (String) -> Void) {
    #if canImport(UIKit)
    HubIOSPickerPresenter.shared.present(from: anchor?.view, makePicker: { var config = PHPickerConfiguration(); config.filter = .images; config.selectionLimit = maxSelectionCount; config.selection = .ordered; config.preferredAssetRepresentationMode = .current; let picker = PHPickerViewController(configuration: config); let coord = HubPhotoPickerCoordinator(onStarted: onStarted, onItemReady: onItemReady, onItemFailed: onItemFailed); objc_setAssociatedObject(picker, &hubPickerCoordinatorAssocKey, coord, .OBJC_ASSOCIATION_RETAIN_NONATOMIC); picker.delegate = coord; picker.presentationController?.delegate = coord; return picker }, onError: onError)
    #endif
}
@MainActor func hubPresentCameraPicker(from anchor: HubPickerAnchor? = nil, onStarted: @escaping @MainActor ([HubPickedPhotoPlaceholder]) -> Void, onItemReady: @escaping @MainActor (String, HubPickedPhoto, PlatformImage?) -> Void, onItemFailed: @escaping @MainActor (String, String) -> Void, onError: @escaping @MainActor (String) -> Void) {
    #if canImport(UIKit)
    guard UIImagePickerController.isSourceTypeAvailable(.camera) else {
        onError(L.t("attachCameraUnavailable"))
        return
    }
    let presentNow: @MainActor () -> Void = {
        HubIOSPickerPresenter.shared.present(from: anchor?.view, makePicker: {
            let picker = UIImagePickerController()
            picker.sourceType = .camera
            picker.mediaTypes = [UTType.image.identifier]
            picker.cameraCaptureMode = .photo
            let coord = HubCameraPickerCoordinator(onStarted: onStarted, onItemReady: onItemReady, onItemFailed: onItemFailed)
            objc_setAssociatedObject(picker, &hubPickerCoordinatorAssocKey, coord, .OBJC_ASSOCIATION_RETAIN_NONATOMIC)
            picker.delegate = coord
            picker.presentationController?.delegate = coord
            return picker
        }, onError: onError)
    }
    switch AVCaptureDevice.authorizationStatus(for: .video) {
    case .authorized:
        presentNow()
    case .notDetermined:
        Task { @MainActor in
            let granted = await AVCaptureDevice.requestAccess(for: .video)
            if granted { presentNow() } else { onError(L.t("attachCameraPermissionDenied")) }
        }
    case .denied, .restricted:
        onError(L.t("attachCameraPermissionDenied"))
    @unknown default:
        onError(L.t("attachCameraPermissionDenied"))
    }
    #endif
}
@MainActor func hubPresentFilePicker(from anchor: HubPickerAnchor? = nil, allowsMultipleSelection: Bool = true, onPicked: @escaping @MainActor ([URL]) -> Void, onError: @escaping @MainActor (String) -> Void) {
    #if canImport(UIKit)
    HubIOSPickerPresenter.shared.present(from: anchor?.view, makePicker: { let picker = UIDocumentPickerViewController(forOpeningContentTypes: [.item], asCopy: false); picker.allowsMultipleSelection = allowsMultipleSelection; picker.shouldShowFileExtensions = true; let coord = HubDocumentPickerCoordinator(onPicked: onPicked); objc_setAssociatedObject(picker, &hubPickerCoordinatorAssocKey, coord, .OBJC_ASSOCIATION_RETAIN_NONATOMIC); picker.delegate = coord; picker.presentationController?.delegate = coord; return picker }, onError: onError)
    #elseif canImport(AppKit)
    guard !hubIsPresentingMacOpenPanel else { return }; hubIsPresentingMacOpenPanel = true
    DispatchQueue.main.async { let panel = NSOpenPanel(); panel.allowsMultipleSelection = allowsMultipleSelection; panel.canChooseFiles = true; panel.canChooseDirectories = false; let finish: (NSApplication.ModalResponse) -> Void = { resp in hubIsPresentingMacOpenPanel = false; if resp == .OK, !panel.urls.isEmpty { onPicked(panel.urls) } }; if let window = NSApp.keyWindow ?? NSApp.mainWindow, window.attachedSheet == nil { panel.beginSheetModal(for: window, completionHandler: finish) } else { panel.begin(completionHandler: finish) } }
    #endif
}
private func hubCopyDropFileToTemp(_ sourceURL: URL, preferredName: String? = nil) -> URL? { let dir = FileManager.default.temporaryDirectory.appendingPathComponent("hub-drop-\(UUID().uuidString)", isDirectory: true); do { try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true); let rawName = (preferredName ?? "").isEmpty ? sourceURL.lastPathComponent : preferredName!; let safeName = rawName.isEmpty ? "file" : rawName.replacingOccurrences(of: "/", with: "_"); let dst = dir.appendingPathComponent(safeName, isDirectory: false); try FileManager.default.copyItem(at: sourceURL, to: dst); return dst } catch { return nil } }
private func hubFileURLFromLoadedItem(_ item: NSSecureCoding?) -> URL? { if let url = item as? URL { return url.isFileURL ? url : nil }; if let nsurl = item as? NSURL, let url = nsurl as URL? { return url.isFileURL ? url : nil }; if let data = item as? Data { if let url = URL(dataRepresentation: data, relativeTo: nil), url.isFileURL { return url }; if let str = String(data: data, encoding: .utf8)?.trimmingCharacters(in: .whitespacesAndNewlines), let url = URL(string: str), url.isFileURL { return url } }; if let str = item as? String, let url = URL(string: str.trimmingCharacters(in: .whitespacesAndNewlines)), url.isFileURL { return url }; return nil }
func hubResolveDropProviders(_ providers: [NSItemProvider], completion: @escaping ([URL]) -> Void) { guard !providers.isEmpty else { return }; let group = DispatchGroup(); let lock = NSLock(); var ordered: [(Int, URL)] = []; for (idx, provider) in providers.enumerated() { group.enter(); hubResolveDropProvider(provider) { url in if let url { lock.lock(); ordered.append((idx, url)); lock.unlock() }; group.leave() } }; group.notify(queue: .main) { let urls = ordered.sorted { $0.0 < $1.0 }.map(\.1); guard !urls.isEmpty else { return }; completion(urls) } }
private func hubResolveDropProvider(_ provider: NSItemProvider, completion: @escaping (URL?) -> Void) {
    if provider.hasItemConformingToTypeIdentifier(UTType.fileURL.identifier) { provider.loadItem(forTypeIdentifier: UTType.fileURL.identifier, options: nil) { item, _ in if let url = hubFileURLFromLoadedItem(item) { DispatchQueue.main.async { completion(url) }; return }; provider.loadFileRepresentation(forTypeIdentifier: UTType.item.identifier) { tempURL, _ in let copied = tempURL.flatMap { hubCopyDropFileToTemp($0, preferredName: provider.suggestedName) }; DispatchQueue.main.async { completion(copied) } } }; return }; if provider.hasItemConformingToTypeIdentifier(UTType.image.identifier) { provider.loadFileRepresentation(forTypeIdentifier: UTType.image.identifier) { tempURL, _ in if let tempURL, let data = try? Data(contentsOf: tempURL), let fileURL = hubDroppedImageDataToTempURL(data) { DispatchQueue.main.async { completion(fileURL) }; return }; provider.loadItem(forTypeIdentifier: UTType.image.identifier, options: nil) { item, _ in let fileURL = hubDroppedItemToImageURL(item); DispatchQueue.main.async { completion(fileURL) } } }; return }
    let typeId = provider.registeredTypeIdentifiers.first ?? UTType.item.identifier; provider.loadFileRepresentation(forTypeIdentifier: typeId) { tempURL, _ in if let tempURL, let copied = hubCopyDropFileToTemp(tempURL, preferredName: provider.suggestedName) { DispatchQueue.main.async { completion(copied) }; return }; provider.loadItem(forTypeIdentifier: UTType.item.identifier, options: nil) { item, _ in let url = hubFileURLFromLoadedItem(item); DispatchQueue.main.async { completion(url) } } }
}
private func hubDroppedImageDataToTempURL(_ data: Data) -> URL? { let norm = hubNormalizeWebImageData(data, filename: "dropped-image.png", mimeType: "image/png"); let dir = FileManager.default.temporaryDirectory.appendingPathComponent("hub-drop-\(UUID().uuidString)", isDirectory: true); do { try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true); let url = dir.appendingPathComponent(norm.filename, isDirectory: false); try norm.data.write(to: url); return url } catch { return nil } }
private func hubDroppedItemToImageURL(_ item: Any?) -> URL? { switch item { case let image as PlatformImage: guard let png = hubPNGData(from: image) else { return nil }; return hubDroppedImageDataToTempURL(png); case let data as Data: return hubDroppedImageDataToTempURL(data); case let url as URL: guard let data = try? Data(contentsOf: url) else { return nil }; return hubDroppedImageDataToTempURL(data); default: return nil } }
#if canImport(AppKit)
@MainActor func hubPasteboardHasAttachments() -> Bool { guard let types = NSPasteboard.general.types else { return false }; return HubPasteboardMetadata.macHasAttachments(typeIdentifiers: types.map(\.rawValue)) }
@MainActor func hubReadPasteboardPlainText() -> String? {
    let text = NSPasteboard.general.string(forType: .string)
    return (text?.isEmpty == false) ? text : nil
}
@MainActor func hubExtractPasteboardAttachments() -> ([URL], [HubPasteboardImageInput])? { let pb = NSPasteboard.general; if let read = pb.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) as? [URL], !read.isEmpty { return (read, []) }; guard let types = pb.types, HubPasteboardMetadata.macHasAttachments(typeIdentifiers: types.map(\.rawValue)) else { return nil }; let preferredTypes: [(NSPasteboard.PasteboardType, String)] = [(.png, "png"), (NSPasteboard.PasteboardType(UTType.jpeg.identifier), "jpg"), (NSPasteboard.PasteboardType(UTType.gif.identifier), "gif"), (NSPasteboard.PasteboardType(UTType.webP.identifier), "webp"), (NSPasteboard.PasteboardType(UTType.heic.identifier), "heic"), (.tiff, "tiff")]; for (ptype, ext) in preferredTypes { if let raw = pb.data(forType: ptype), !raw.isEmpty { return ([], [.rawData(raw, ext)]) } }; if let nsImg = NSImage(pasteboard: pb) { return ([], [.image(nsImg)]) }; return nil }
#else
@MainActor
private final class HubIOSPasteboardAttachmentCache {
    static let shared = HubIOSPasteboardAttachmentCache()
    private var started = false
    private var cachedHasImages = false
    private var lastChangeCount: Int?
    private var refreshScheduled = false
    private var pendingForceRefresh = false
    private var tokens: [NSObjectProtocol] = []

    func hasImagesNonBlocking() -> Bool {
        if !started {
            started = true
            let nc = NotificationCenter.default
            tokens.append(nc.addObserver(forName: UIPasteboard.changedNotification, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.scheduleRefresh(force: true) }
            })
            tokens.append(nc.addObserver(forName: UIApplication.didBecomeActiveNotification, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.scheduleRefresh(force: false) }
            })
            scheduleRefresh(force: true)
        }
        return cachedHasImages
    }

    private func scheduleRefresh(force: Bool = false) {
        if force {
            pendingForceRefresh = true
        }
        guard !refreshScheduled else { return }
        refreshScheduled = true
        // Defer to the next main-runloop turn so synchronous responder queries (e.g. canPerformAction)
        // never block, while keeping all UIPasteboard.general reads strictly on @MainActor.
        DispatchQueue.main.async { [weak self] in
            MainActor.assumeIsolated {
                guard let self else { return }
                let forceCheck = self.pendingForceRefresh
                self.pendingForceRefresh = false
                self.refreshScheduled = false
                let pb = UIPasteboard.general
                let changeCount = pb.changeCount
                if !forceCheck, let last = self.lastChangeCount, last == changeCount {
                    return
                }
                self.lastChangeCount = changeCount
                self.cachedHasImages = HubPasteboardMetadata.iosHasImageAttachment(
                    hasImages: pb.hasImages,
                    hasStrings: pb.hasStrings
                )
            }
        }
    }
}
@MainActor func hubPasteboardHasAttachments() -> Bool { HubIOSPasteboardAttachmentCache.shared.hasImagesNonBlocking() }
@MainActor func hubReadPasteboardPlainText() -> String? {
    let text = UIPasteboard.general.string
    return (text?.isEmpty == false) ? text : nil
}
@MainActor func hubExtractPasteboardAttachments() -> ([URL], [HubPasteboardImageInput])? {
    let pb = UIPasteboard.general
    guard pb.hasImages else { return nil }
    if pb.hasStrings {
        let plain = pb.string
        let hasNonEmpty = !(plain?.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ?? true)
        guard HubPasteboardMetadata.iosHasImageAttachment(hasImages: true, hasStrings: true, hasNonEmptyPlainText: hasNonEmpty) else {
            return nil
        }
    }
    let preferredTypes: [(String, String)] = [(UTType.jpeg.identifier, "jpg"), (UTType.png.identifier, "png"), (UTType.gif.identifier, "gif"), (UTType.webP.identifier, "webp"), (UTType.heic.identifier, "heic")]
    for (tid, ext) in preferredTypes {
        if let raw = pb.data(forPasteboardType: tid), !raw.isEmpty { return ([], [.rawData(raw, ext)]) }
    }
    if let imgs = pb.images, !imgs.isEmpty { return ([], imgs.map { .image($0) }) }
    if let img = pb.image { return ([], [.image(img)]) }
    return nil
}
#endif

@MainActor
final class HubComposerAttachmentDragCoordinator {
    static let shared = HubComposerAttachmentDragCoordinator()
    private(set) var activeDrag: HubComposerImageDragPayload?
    private(set) var dragStartedAt: Date?

    var currentDragIfFresh: HubComposerImageDragPayload? {
        guard let drag = activeDrag, let started = dragStartedAt else { return nil }
        if Date().timeIntervalSince(started) > 120 {
            clearDrag()
            return nil
        }
        return drag
    }

    func beginDrag(_ payload: HubComposerImageDragPayload) {
        activeDrag = payload
        dragStartedAt = Date()
    }

    func clearDrag() {
        activeDrag = nil
        dragStartedAt = nil
    }
}

private func hubSanitizeDragComponent(_ raw: String, fallback: String) -> String {
    let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty else { return fallback }
    let replaced = trimmed.replacingOccurrences(of: "/", with: "_")
        .replacingOccurrences(of: ":", with: "_")
        .replacingOccurrences(of: "\0", with: "")
    if replaced.isEmpty || replaced == "." || replaced == ".." {
        return fallback
    }
    return replaced
}

private func hubWriteComposerDragTempImage(data: Data, attachmentId: String, filename: String) -> URL? {
    let rootDir = FileManager.default.temporaryDirectory
        .appendingPathComponent("pebble-composer-drag", isDirectory: true)
    let safeId = hubSanitizeDragComponent(attachmentId, fallback: UUID().uuidString)
    let safeName = hubSanitizeDragComponent(filename, fallback: "image.png")
    let itemDir = rootDir.appendingPathComponent(safeId, isDirectory: true)
    let fileURL = itemDir.appendingPathComponent(safeName, isDirectory: false)
    guard fileURL.standardizedFileURL.path.hasPrefix(itemDir.standardizedFileURL.path + "/") else {
        return nil
    }
    do {
        try FileManager.default.createDirectory(at: itemDir, withIntermediateDirectories: true)
        let existingSize = (try? fileURL.resourceValues(forKeys: [.fileSizeKey]))?.fileSize
        if existingSize != data.count {
            try data.write(to: fileURL, options: .atomic)
        }
    } catch {
        return nil
    }
    Task.detached(priority: .utility) {
        let fm = FileManager.default
        guard let children = try? fm.contentsOfDirectory(
            at: rootDir,
            includingPropertiesForKeys: [.contentModificationDateKey],
            options: [.skipsHiddenFiles]
        ) else { return }
        let cutoff = Date().addingTimeInterval(-3600)
        for child in children where child.lastPathComponent != safeId {
            if let mod = (try? child.resourceValues(forKeys: [.contentModificationDateKey]))?.contentModificationDate,
               mod < cutoff {
                try? fm.removeItem(at: child)
            }
        }
    }
    return fileURL
}

@MainActor
func hubMakeComposerImageDragProvider(
    payload: HubComposerImageDragPayload,
    imageData: Data?,
    previewImage: PlatformImage?
) -> NSItemProvider {
    HubComposerAttachmentDragCoordinator.shared.beginDrag(payload)
    let provider = NSItemProvider()
    if let encoded = payload.encodedData() {
        provider.registerDataRepresentation(
            forTypeIdentifier: HubComposerImageDragPayload.utType.identifier,
            visibility: .ownProcess
        ) { completion in
            completion(encoded, nil)
            return nil
        }
    }
    let resolvedBytes: Data? = {
        if let imageData, !imageData.isEmpty { return imageData }
        if let previewImage, let png = hubPNGData(from: previewImage), !png.isEmpty { return png }
        return nil
    }()
    if let clip = HubImageClipboardPayload.build(
        data: resolvedBytes,
        mimeType: payload.mimeType,
        filename: payload.filename
    ) {
        let stem = (clip.filename as NSString).deletingPathExtension
        if !stem.isEmpty {
            provider.suggestedName = stem
        }
        if let tempURL = hubWriteComposerDragTempImage(
            data: clip.data,
            attachmentId: payload.attachmentId,
            filename: clip.filename
        ) {
            provider.registerFileRepresentation(
                forTypeIdentifier: clip.utTypeIdentifier,
                fileOptions: [],
                visibility: .all
            ) { completion in
                completion(tempURL, false, nil)
                return nil
            }
            provider.registerObject(tempURL as NSURL, visibility: .all)
        } else {
            let rawData = clip.data
            provider.registerDataRepresentation(
                forTypeIdentifier: clip.utTypeIdentifier,
                visibility: .all
            ) { completion in
                completion(rawData, nil)
                return nil
            }
        }
        if clip.utTypeIdentifier != UTType.png.identifier && clip.utTypeIdentifier != UTType.jpeg.identifier {
            let rawData = clip.data
            provider.registerDataRepresentation(
                forTypeIdentifier: UTType.png.identifier,
                visibility: .all
            ) { completion in
                if let cg = hubCreateOrientedCGImage(from: rawData),
                   let png = hubPNGData(from: cg) {
                    completion(png, nil)
                } else {
                    completion(nil, NSError(domain: NSCocoaErrorDomain, code: NSFileReadCorruptFileError))
                }
                return nil
            }
        }
    }
    return provider
}
