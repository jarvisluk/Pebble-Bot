import Foundation
import ImageIO
import ObjectiveC
import SwiftUI
import UniformTypeIdentifiers
#if canImport(UIKit)
import PhotosUI
import UIKit
#elseif canImport(AppKit)
import AppKit
#endif

struct HubPickedPhotoPlaceholder: Sendable {
    let localId: String
    let filename: String
}

struct HubPickedPhoto: Sendable {
    let data: Data
    let filename: String
    let mimeType: String
}

enum HubPasteboardImageInput: @unchecked Sendable {
    case rawData(Data, String)
    case image(PlatformImage)
}

@MainActor
struct HubPickerAnchor {
    #if canImport(UIKit)
    weak var view: UIView?
    init(view: UIView? = nil) {
        self.view = view
    }
    #else
    init() {}
    #endif
}

func hubDecodePreviewImageSync(from data: Data, maxPixelSize: Int = 160) -> PlatformImage? {
    guard !data.isEmpty, let src = CGImageSourceCreateWithData(data as CFData, nil) else {
        return nil
    }
    let opts: [CFString: Any] = [
        kCGImageSourceCreateThumbnailFromImageAlways: true,
        kCGImageSourceCreateThumbnailWithTransform: true,
        kCGImageSourceShouldCacheImmediately: true,
        kCGImageSourceThumbnailMaxPixelSize: maxPixelSize,
    ]
    guard let cg = CGImageSourceCreateThumbnailAtIndex(src, 0, opts as CFDictionary)
        ?? CGImageSourceCreateImageAtIndex(src, 0, [kCGImageSourceShouldCacheImmediately: true] as CFDictionary) else {
        return nil
    }
    #if canImport(UIKit)
    return UIImage(cgImage: cg)
    #elseif canImport(AppKit)
    return NSImage(cgImage: cg, size: NSSize(width: cg.width, height: cg.height))
    #endif
}

func hubPNGData(from image: PlatformImage) -> Data? {
    #if canImport(AppKit)
    if let cg = image.cgImage(forProposedRect: nil, context: nil, hints: nil) {
        return hubPNGData(from: cg)
    }
    return nil
    #else
    return image.pngData()
    #endif
}

func hubNormalizePasteboardImage(
    _ input: HubPasteboardImageInput,
    filenameBase: String
) -> (data: Data, filename: String, mimeType: String, preview: PlatformImage?)? {
    switch input {
    case let .rawData(raw, extHint):
        let fallbackName = extHint.isEmpty ? "\(filenameBase).png" : "\(filenameBase).\(extHint)"
        let fallbackMime = UTType(filenameExtension: extHint)?.preferredMIMEType ?? "image/png"
        let norm = hubNormalizeWebImageData(raw, filename: fallbackName, mimeType: fallbackMime)
        let preview = hubDecodePreviewImageSync(from: norm.data, maxPixelSize: 160)
        return (norm.data, norm.filename, norm.mimeType, preview)
    case let .image(img):
        #if canImport(UIKit)
        if let cg = img.cgImage, !hubImageHasAlpha(cg), let jpg = img.jpegData(compressionQuality: 0.86) {
            let preview = hubDecodePreviewImageSync(from: jpg, maxPixelSize: 160)
            return (jpg, "\(filenameBase).jpg", "image/jpeg", preview)
        }
        if let png = img.pngData() {
            let preview = hubDecodePreviewImageSync(from: png, maxPixelSize: 160)
            return (png, "\(filenameBase).png", "image/png", preview)
        }
        return nil
        #elseif canImport(AppKit)
        if let cg = img.cgImage(forProposedRect: nil, context: nil, hints: nil) {
            if !hubImageHasAlpha(cg), let jpg = hubJPEGData(from: cg, quality: 0.86) {
                let preview = hubDecodePreviewImageSync(from: jpg, maxPixelSize: 160)
                return (jpg, "\(filenameBase).jpg", "image/jpeg", preview)
            }
            if let png = hubPNGData(from: cg) {
                let preview = hubDecodePreviewImageSync(from: png, maxPixelSize: 160)
                return (png, "\(filenameBase).png", "image/png", preview)
            }
        }
        return nil
        #endif
    }
}

#if canImport(UIKit)
private var hubPickerCoordinatorAssocKey: UInt8 = 0

@MainActor
private final class HubIOSPickerPresenter {
    static let shared = HubIOSPickerPresenter()

    private weak var activePicker: UIViewController?
    private var isPresentationInFlight = false
    private var pendingToken: UUID?

    func clearIfActive(_ picker: UIViewController) {
        if activePicker === picker {
            activePicker = nil
            isPresentationInFlight = false
        }
    }

    func present(
        from sourceView: UIView?,
        makePicker: @escaping @MainActor () -> UIViewController,
        onError: @escaping @MainActor (String) -> Void
    ) {
        if isPresentationInFlight {
            return
        }
        if let current = activePicker,
           current.presentingViewController != nil || current.isBeingPresented {
            return
        }
        let token = UUID()
        pendingToken = token
        DispatchQueue.main.async { [weak self] in
            guard let self, self.pendingToken == token else { return }
            let picker = makePicker()
            self.attemptPresent(
                token: token,
                sourceView: sourceView,
                picker: picker,
                waitAttempt: 0,
                onError: onError
            )
        }
    }

    private func resolveNormalWindow(from sourceView: UIView?) -> UIWindow? {
        if let win = sourceView?.window,
           win.windowLevel == .normal,
           !win.isHidden,
           win.rootViewController != nil {
            return win
        }
        let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
        let activeScenes = scenes.filter { $0.activationState == .foregroundActive }
        let orderedScenes = activeScenes.isEmpty ? scenes : activeScenes
        let normalWindows = orderedScenes
            .flatMap(\.windows)
            .filter { $0.windowLevel == .normal && !$0.isHidden && $0.rootViewController != nil }
        return normalWindows.first(where: \.isKeyWindow)
            ?? normalWindows.first
            ?? orderedScenes.flatMap(\.windows).first(where: { !$0.isHidden && $0.rootViewController != nil })
    }

    private func topPresenter(from sourceView: UIView?) -> UIViewController? {
        guard var top = resolveNormalWindow(from: sourceView)?.rootViewController else {
            return nil
        }
        while let presented = top.presentedViewController, !presented.isBeingDismissed {
            top = presented
        }
        return top
    }

    private func attemptPresent(
        token: UUID,
        sourceView: UIView?,
        picker: UIViewController,
        waitAttempt: Int,
        onError: @escaping @MainActor (String) -> Void
    ) {
        guard pendingToken == token else { return }
        guard let top = topPresenter(from: sourceView) else {
            pendingToken = nil
            onError(L.t("uploadFailed"))
            return
        }
        if top is PHPickerViewController || top is UIDocumentPickerViewController {
            pendingToken = nil
            return
        }
        let child = top.presentedViewController
        let coordinator = child?.transitionCoordinator ?? top.transitionCoordinator
        let decision = HubPickerPresentationGate.decide(
            hasPresentedChild: child != nil,
            childIsBeingDismissed: child?.isBeingDismissed == true,
            hasTransitionCoordinator: coordinator != nil,
            presenterIsBeingDismissed: top.isBeingDismissed,
            attempt: waitAttempt
        )
        switch decision {
        case .presentNow:
            pendingToken = nil
            activePicker = picker
            isPresentationInFlight = true
            top.present(picker, animated: true) { [weak self, weak picker] in
                guard let self else { return }
                if let picker, self.activePicker === picker {
                    self.isPresentationInFlight = false
                } else if self.activePicker == nil {
                    self.isPresentationInFlight = false
                }
            }
            DispatchQueue.main.asyncAfter(deadline: .now() + .seconds(4)) { [weak self, weak picker] in
                guard let self, let picker, self.activePicker === picker, self.isPresentationInFlight else { return }
                if picker.presentingViewController == nil && picker.viewIfLoaded?.window == nil {
                    self.activePicker = nil
                }
                self.isPresentationInFlight = false
            }
        case .waitForCoordinator:
            if let coordinator {
                coordinator.animate(alongsideTransition: nil) { [weak self] _ in
                    DispatchQueue.main.async {
                        self?.attemptPresent(
                            token: token,
                            sourceView: sourceView,
                            picker: picker,
                            waitAttempt: waitAttempt + 1,
                            onError: onError
                        )
                    }
                }
            } else {
                DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(35)) { [weak self] in
                    self?.attemptPresent(
                        token: token,
                        sourceView: sourceView,
                        picker: picker,
                        waitAttempt: waitAttempt + 1,
                        onError: onError
                    )
                }
            }
        case .retryAfterDelay:
            DispatchQueue.main.asyncAfter(deadline: .now() + .milliseconds(35)) { [weak self] in
                self?.attemptPresent(
                    token: token,
                    sourceView: sourceView,
                    picker: picker,
                    waitAttempt: waitAttempt + 1,
                    onError: onError
                )
            }
        case .fail:
            pendingToken = nil
            onError(L.t("uploadFailed"))
        }
    }
}

@MainActor
private final class HubPhotoPickerCoordinator: NSObject, PHPickerViewControllerDelegate, UIAdaptivePresentationControllerDelegate {
    private let onStarted: ([HubPickedPhotoPlaceholder]) -> Void
    private let onItemReady: (String, HubPickedPhoto, PlatformImage?) -> Void
    private let onItemFailed: (String, String) -> Void
    private var completed = false

    init(
        onStarted: @escaping ([HubPickedPhotoPlaceholder]) -> Void,
        onItemReady: @escaping (String, HubPickedPhoto, PlatformImage?) -> Void,
        onItemFailed: @escaping (String, String) -> Void
    ) {
        self.onStarted = onStarted
        self.onItemReady = onItemReady
        self.onItemFailed = onItemFailed
    }

    func presentationControllerDidDismiss(_ presentationController: UIPresentationController) {
        completed = true
        HubIOSPickerPresenter.shared.clearIfActive(presentationController.presentedViewController)
    }

    func picker(_ picker: PHPickerViewController, didFinishPicking results: [PHPickerResult]) {
        HubIOSPickerPresenter.shared.clearIfActive(picker)
        picker.dismiss(animated: true)
        guard !completed else { return }
        completed = true
        guard !results.isEmpty else { return }

        let ts = Int(Date().timeIntervalSince1970)
        var workItems: [(placeholder: HubPickedPhotoPlaceholder, provider: NSItemProvider)] = []
        workItems.reserveCapacity(results.count)
        for (idx, res) in results.enumerated() {
            let suggested = (res.itemProvider.suggestedName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let name = suggested.isEmpty ? "photo_\(ts)_\(idx).jpg" : suggested
            let placeholder = HubPickedPhotoPlaceholder(localId: UUID().uuidString, filename: name)
            workItems.append((placeholder, res.itemProvider))
        }

        let placeholders = workItems.map(\.placeholder)
        onStarted(placeholders)

        let onItemReady = self.onItemReady
        let onItemFailed = self.onItemFailed
        let itemsToLoad = workItems
        let maxConcurrent = 3

        Task.detached(priority: .userInitiated) {
            await withTaskGroup(of: Void.self) { group in
                var nextIndex = 0
                let initial = min(maxConcurrent, itemsToLoad.count)
                while nextIndex < initial {
                    let item = itemsToLoad[nextIndex]
                    nextIndex += 1
                    group.addTask {
                        await Self.processSinglePhoto(
                            placeholder: item.placeholder,
                            provider: item.provider,
                            onItemReady: onItemReady,
                            onItemFailed: onItemFailed
                        )
                    }
                }
                while await group.next() != nil {
                    if nextIndex < itemsToLoad.count {
                        let item = itemsToLoad[nextIndex]
                        nextIndex += 1
                        group.addTask {
                            await Self.processSinglePhoto(
                                placeholder: item.placeholder,
                                provider: item.provider,
                                onItemReady: onItemReady,
                                onItemFailed: onItemFailed
                            )
                        }
                    }
                }
            }
        }
    }

    private static func processSinglePhoto(
        placeholder: HubPickedPhotoPlaceholder,
        provider: NSItemProvider,
        onItemReady: @escaping @MainActor (String, HubPickedPhoto, PlatformImage?) -> Void,
        onItemFailed: @escaping @MainActor (String, String) -> Void
    ) async {
        if let loaded = await loadPickedPhoto(from: provider, fallbackName: placeholder.filename) {
            await MainActor.run {
                onItemReady(placeholder.localId, loaded.photo, loaded.preview)
            }
        } else {
            await MainActor.run {
                onItemFailed(placeholder.localId, L.t("uploadFailed"))
            }
        }
    }

    private static func loadPickedPhoto(
        from provider: NSItemProvider,
        fallbackName: String
    ) async -> (photo: HubPickedPhoto, preview: PlatformImage?)? {
        let preferredTypes = [
            UTType.jpeg.identifier,
            UTType.png.identifier,
            UTType.gif.identifier,
            UTType.webP.identifier,
            UTType.heic.identifier,
            UTType.image.identifier,
        ]
        for typeId in preferredTypes where provider.hasItemConformingToTypeIdentifier(typeId) {
            if let fileData = await loadFileData(from: provider, typeIdentifier: typeId) {
                let rawName = fileData.filename.isEmpty ? fallbackName : fileData.filename
                let ext = (rawName as NSString).pathExtension
                let mime = UTType(filenameExtension: ext)?.preferredMIMEType
                    ?? UTType(typeId)?.preferredMIMEType
                    ?? "image/jpeg"
                let norm = hubNormalizeWebImageData(fileData.data, filename: rawName, mimeType: mime)
                let preview = hubDecodePreviewImageSync(from: norm.data, maxPixelSize: 160)
                return (HubPickedPhoto(data: norm.data, filename: norm.filename, mimeType: norm.mimeType), preview)
            }
        }
        if provider.canLoadObject(ofClass: UIImage.self),
           let image = await loadUIImage(from: provider) {
            if let jpg = image.jpegData(compressionQuality: 0.86) {
                let preview = hubDecodePreviewImageSync(from: jpg, maxPixelSize: 160)
                return (
                    HubPickedPhoto(data: jpg, filename: hubReplaceFilenameExtension(fallbackName, newExt: "jpg"), mimeType: "image/jpeg"),
                    preview
                )
            }
            if let png = image.pngData() {
                let preview = hubDecodePreviewImageSync(from: png, maxPixelSize: 160)
                return (
                    HubPickedPhoto(data: png, filename: hubReplaceFilenameExtension(fallbackName, newExt: "png"), mimeType: "image/png"),
                    preview
                )
            }
        }
        return nil
    }

    private static func loadFileData(from provider: NSItemProvider, typeIdentifier: String) async -> (data: Data, filename: String)? {
        await withCheckedContinuation { cont in
            provider.loadFileRepresentation(forTypeIdentifier: typeIdentifier) { url, _ in
                guard let url, let data = try? Data(contentsOf: url), !data.isEmpty else {
                    cont.resume(returning: nil)
                    return
                }
                cont.resume(returning: (data, url.lastPathComponent))
            }
        }
    }

    private static func loadUIImage(from provider: NSItemProvider) async -> UIImage? {
        await withCheckedContinuation { cont in
            provider.loadObject(ofClass: UIImage.self) { obj, _ in
                cont.resume(returning: obj as? UIImage)
            }
        }
    }
}

@MainActor
private final class HubDocumentPickerCoordinator: NSObject, UIDocumentPickerDelegate, UIAdaptivePresentationControllerDelegate {
    private let onPicked: ([URL]) -> Void

    init(onPicked: @escaping ([URL]) -> Void) {
        self.onPicked = onPicked
    }

    func documentPicker(_ controller: UIDocumentPickerViewController, didPickDocumentsAt urls: [URL]) {
        HubIOSPickerPresenter.shared.clearIfActive(controller)
        if !urls.isEmpty {
            onPicked(urls)
        }
    }

    func documentPickerWasCancelled(_ controller: UIDocumentPickerViewController) {
        HubIOSPickerPresenter.shared.clearIfActive(controller)
    }

    func presentationControllerDidDismiss(_ presentationController: UIPresentationController) {
        HubIOSPickerPresenter.shared.clearIfActive(presentationController.presentedViewController)
    }
}

private final class HubAttachmentUIButton: UIButton {
    var photoLibraryLabel: String = ""
    var chooseFileLabel: String = ""
    var pasteClipboardLabel: String = ""
    var highlightFillColor: UIColor = .clear
    var lastForegroundColor: UIColor?
    var lastDynamicTypeSize: DynamicTypeSize?
    var onPickPhotos: ((HubPickerAnchor) -> Void)?
    var onPickFiles: ((HubPickerAnchor) -> Void)?
    var onPasteClipboard: (() -> Void)?

    override init(frame: CGRect) {
        super.init(frame: frame)
        showsMenuAsPrimaryAction = true
        isPointerInteractionEnabled = true
        contentHorizontalAlignment = .center
        contentVerticalAlignment = .center
        configurationUpdateHandler = { [weak self] btn in
            guard let self else { return }
            var cfg = btn.configuration ?? .plain()
            var bg = UIBackgroundConfiguration.clear()
            bg.cornerRadius = platformMinHitTarget / 2
            bg.backgroundColor = btn.isHighlighted ? self.highlightFillColor : .clear
            cfg.background = bg
            btn.configuration = cfg
        }
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) is not supported")
    }

    override var intrinsicContentSize: CGSize {
        CGSize(width: platformMinHitTarget, height: platformMinHitTarget)
    }

    func rebuildMenu() {
        var actions: [UIAction] = [
            UIAction(title: photoLibraryLabel, image: UIImage(systemName: "photo")) { [weak self] _ in
                guard let self else { return }
                self.onPickPhotos?(HubPickerAnchor(view: self))
            },
            UIAction(title: chooseFileLabel, image: UIImage(systemName: "doc")) { [weak self] _ in
                guard let self else { return }
                self.onPickFiles?(HubPickerAnchor(view: self))
            },
        ]
        if UIPasteboard.general.hasImages {
            actions.append(
                UIAction(title: pasteClipboardLabel, image: UIImage(systemName: "doc.on.clipboard")) { [weak self] _ in
                    self?.onPasteClipboard?()
                }
            )
        }
        menu = UIMenu(children: actions)
    }

    override func contextMenuInteraction(
        _ interaction: UIContextMenuInteraction,
        configurationForMenuAtLocation location: CGPoint
    ) -> UIContextMenuConfiguration? {
        rebuildMenu()
        return super.contextMenuInteraction(interaction, configurationForMenuAtLocation: location)
    }
}

private struct HubIOSAttachmentMenuButton: UIViewRepresentable {
    @Environment(\.palette) private var p
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    var attachLabel: String
    var photoLibraryLabel: String
    var chooseFileLabel: String
    var pasteClipboardLabel: String
    var onPickPhotos: @MainActor (HubPickerAnchor) -> Void
    var onPickFiles: @MainActor (HubPickerAnchor) -> Void
    var onPasteClipboard: @MainActor () -> Void

    func makeUIView(context: Context) -> HubAttachmentUIButton {
        let btn = HubAttachmentUIButton(type: .system)
        apply(to: btn, forceRebuildMenu: true)
        return btn
    }

    func updateUIView(_ btn: HubAttachmentUIButton, context: Context) {
        apply(to: btn, forceRebuildMenu: false)
    }

    func sizeThatFits(_ proposal: ProposedViewSize, uiView: HubAttachmentUIButton, context: Context) -> CGSize? {
        CGSize(width: platformMinHitTarget, height: platformMinHitTarget)
    }

    private func apply(to btn: HubAttachmentUIButton, forceRebuildMenu: Bool) {
        let fgColor = UIColor(p.text)
        let hlColor = UIColor(p.s1)
        if btn.lastForegroundColor != fgColor || btn.lastDynamicTypeSize != dynamicTypeSize {
            var cfg = btn.configuration ?? .plain()
            cfg.contentInsets = .zero
            cfg.baseForegroundColor = fgColor
            let symFont = AppFont.platformFont(.cardTitle, weight: .semibold, for: dynamicTypeSize)
            cfg.image = UIImage(systemName: "plus", withConfiguration: UIImage.SymbolConfiguration(font: symFont))
            btn.configuration = cfg
            btn.lastForegroundColor = fgColor
            btn.lastDynamicTypeSize = dynamicTypeSize
        }
        if btn.highlightFillColor != hlColor {
            btn.highlightFillColor = hlColor
        }
        let labelsChanged = btn.photoLibraryLabel != photoLibraryLabel
            || btn.chooseFileLabel != chooseFileLabel
            || btn.pasteClipboardLabel != pasteClipboardLabel
        btn.photoLibraryLabel = photoLibraryLabel
        btn.chooseFileLabel = chooseFileLabel
        btn.pasteClipboardLabel = pasteClipboardLabel
        btn.onPickPhotos = onPickPhotos
        btn.onPickFiles = onPickFiles
        btn.onPasteClipboard = onPasteClipboard
        if btn.accessibilityLabel != attachLabel {
            btn.accessibilityLabel = attachLabel
        }
        if btn.accessibilityIdentifier != "chat.composer.attach" {
            btn.accessibilityIdentifier = "chat.composer.attach"
        }
        if forceRebuildMenu || labelsChanged {
            btn.rebuildMenu()
        }
    }
}
#endif

#if canImport(AppKit)
@MainActor
private var hubIsPresentingMacOpenPanel = false
#endif

struct HubAttachmentMenuButton: View {
    @Environment(\.palette) private var p
    var inDesktopSidebar: Bool
    var attachLabel: String
    var helpLabel: String
    var photoLibraryLabel: String
    var chooseFileLabel: String
    var pasteClipboardLabel: String
    var onPickPhotos: @MainActor (HubPickerAnchor) -> Void
    var onPickFiles: @MainActor (HubPickerAnchor) -> Void
    var onPasteClipboard: @MainActor () -> Void

    #if canImport(AppKit)
    @State private var macClipboardHasAttachments = false
    @State private var macPasteboardChangeCount = -1
    #endif

    var body: some View {
        #if canImport(UIKit)
        HubIOSAttachmentMenuButton(
            attachLabel: attachLabel,
            photoLibraryLabel: photoLibraryLabel,
            chooseFileLabel: chooseFileLabel,
            pasteClipboardLabel: pasteClipboardLabel,
            onPickPhotos: onPickPhotos,
            onPickFiles: onPickFiles,
            onPasteClipboard: onPasteClipboard
        )
        .frame(width: platformMinHitTarget, height: platformMinHitTarget)
        #else
        Group {
            if macClipboardHasAttachments {
                Menu {
                    Button {
                        onPickFiles(HubPickerAnchor())
                    } label: {
                        Label(chooseFileLabel, systemImage: "doc")
                    }
                    Button {
                        onPasteClipboard()
                    } label: {
                        Label(pasteClipboardLabel, systemImage: "doc.on.clipboard")
                    }
                } label: {
                    Image(systemName: "plus")
                        .font(AppFont.font(.cardTitle, weight: .semibold))
                        .foregroundStyle(p.text)
                        .frame(width: composerInlineActionSize, height: composerInlineActionSize)
                        .contentShape(Circle())
                }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .buttonStyle(.plain)
                .help(helpLabel)
                .accessibilityLabel(attachLabel)
                .accessibilityIdentifier("chat.composer.attach")
            } else {
                Button {
                    onPickFiles(HubPickerAnchor())
                } label: {
                    Image(systemName: "plus")
                        .font(AppFont.font(.cardTitle, weight: .semibold))
                        .frame(width: platformMinHitTarget, height: platformMinHitTarget)
                        .contentShape(Circle())
                }
                .composerInlineIconButton(onCard: inDesktopSidebar)
                .help(helpLabel)
                .accessibilityLabel(attachLabel)
                .accessibilityIdentifier("chat.composer.attach")
            }
        }
        .onAppear { refreshMacPasteboardState() }
        .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
            refreshMacPasteboardState()
        }
        #endif
    }

    #if canImport(AppKit)
    private func refreshMacPasteboardState() {
        let count = NSPasteboard.general.changeCount
        guard count != macPasteboardChangeCount else { return }
        macPasteboardChangeCount = count
        macClipboardHasAttachments = hubPasteboardHasAttachments()
    }
    #endif
}

@MainActor
func hubPresentPhotoPicker(
    from anchor: HubPickerAnchor? = nil,
    maxSelectionCount: Int = 5,
    onStarted: @escaping @MainActor ([HubPickedPhotoPlaceholder]) -> Void,
    onItemReady: @escaping @MainActor (String, HubPickedPhoto, PlatformImage?) -> Void,
    onItemFailed: @escaping @MainActor (String, String) -> Void,
    onError: @escaping @MainActor (String) -> Void
) {
    #if canImport(UIKit)
    HubIOSPickerPresenter.shared.present(from: anchor?.view, makePicker: {
        var config = PHPickerConfiguration()
        config.filter = .images
        config.selectionLimit = maxSelectionCount
        config.selection = .ordered
        config.preferredAssetRepresentationMode = .current
        let picker = PHPickerViewController(configuration: config)
        let coord = HubPhotoPickerCoordinator(
            onStarted: onStarted,
            onItemReady: onItemReady,
            onItemFailed: onItemFailed
        )
        objc_setAssociatedObject(picker, &hubPickerCoordinatorAssocKey, coord, .OBJC_ASSOCIATION_RETAIN_NONATOMIC)
        picker.delegate = coord
        picker.presentationController?.delegate = coord
        return picker
    }, onError: onError)
    #endif
}

@MainActor
func hubPresentFilePicker(
    from anchor: HubPickerAnchor? = nil,
    allowsMultipleSelection: Bool = true,
    onPicked: @escaping @MainActor ([URL]) -> Void,
    onError: @escaping @MainActor (String) -> Void
) {
    #if canImport(UIKit)
    HubIOSPickerPresenter.shared.present(from: anchor?.view, makePicker: {
        let picker = UIDocumentPickerViewController(forOpeningContentTypes: [.item], asCopy: false)
        picker.allowsMultipleSelection = allowsMultipleSelection
        picker.shouldShowFileExtensions = true
        let coord = HubDocumentPickerCoordinator(onPicked: onPicked)
        objc_setAssociatedObject(picker, &hubPickerCoordinatorAssocKey, coord, .OBJC_ASSOCIATION_RETAIN_NONATOMIC)
        picker.delegate = coord
        picker.presentationController?.delegate = coord
        return picker
    }, onError: onError)
    #elseif canImport(AppKit)
    guard !hubIsPresentingMacOpenPanel else { return }
    hubIsPresentingMacOpenPanel = true
    DispatchQueue.main.async {
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = allowsMultipleSelection
        panel.canChooseFiles = true
        panel.canChooseDirectories = false
        let finish: (NSApplication.ModalResponse) -> Void = { resp in
            hubIsPresentingMacOpenPanel = false
            if resp == .OK, !panel.urls.isEmpty {
                onPicked(panel.urls)
            }
        }
        if let window = NSApp.keyWindow ?? NSApp.mainWindow, window.attachedSheet == nil {
            panel.beginSheetModal(for: window, completionHandler: finish)
        } else {
            panel.begin(completionHandler: finish)
        }
    }
    #endif
}

private func hubCopyDropFileToTemp(_ sourceURL: URL, preferredName: String? = nil) -> URL? {
    let dir = FileManager.default.temporaryDirectory
        .appendingPathComponent("hub-drop-\(UUID().uuidString)", isDirectory: true)
    do {
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let rawName = (preferredName ?? "").isEmpty ? sourceURL.lastPathComponent : preferredName!
        let safeName = rawName.isEmpty ? "file" : rawName.replacingOccurrences(of: "/", with: "_")
        let dst = dir.appendingPathComponent(safeName, isDirectory: false)
        try FileManager.default.copyItem(at: sourceURL, to: dst)
        return dst
    } catch {
        return nil
    }
}

private func hubFileURLFromLoadedItem(_ item: NSSecureCoding?) -> URL? {
    if let url = item as? URL {
        return url.isFileURL ? url : nil
    }
    if let nsurl = item as? NSURL, let url = nsurl as URL? {
        return url.isFileURL ? url : nil
    }
    if let data = item as? Data {
        if let url = URL(dataRepresentation: data, relativeTo: nil), url.isFileURL {
            return url
        }
        if let str = String(data: data, encoding: .utf8)?.trimmingCharacters(in: .whitespacesAndNewlines),
           let url = URL(string: str), url.isFileURL {
            return url
        }
    }
    if let str = item as? String,
       let url = URL(string: str.trimmingCharacters(in: .whitespacesAndNewlines)),
       url.isFileURL {
        return url
    }
    return nil
}

func hubResolveDropProviders(_ providers: [NSItemProvider], completion: @escaping ([URL]) -> Void) {
    guard !providers.isEmpty else { return }
    let group = DispatchGroup()
    let lock = NSLock()
    var ordered: [(Int, URL)] = []
    for (idx, provider) in providers.enumerated() {
        group.enter()
        hubResolveDropProvider(provider) { url in
            if let url {
                lock.lock()
                ordered.append((idx, url))
                lock.unlock()
            }
            group.leave()
        }
    }
    group.notify(queue: .main) {
        let urls = ordered.sorted { $0.0 < $1.0 }.map(\.1)
        guard !urls.isEmpty else { return }
        completion(urls)
    }
}

private func hubResolveDropProvider(_ provider: NSItemProvider, completion: @escaping (URL?) -> Void) {
    if provider.hasItemConformingToTypeIdentifier(UTType.fileURL.identifier) {
        provider.loadItem(forTypeIdentifier: UTType.fileURL.identifier, options: nil) { item, _ in
            if let url = hubFileURLFromLoadedItem(item) {
                DispatchQueue.main.async { completion(url) }
                return
            }
            provider.loadFileRepresentation(forTypeIdentifier: UTType.item.identifier) { tempURL, _ in
                let copied = tempURL.flatMap { hubCopyDropFileToTemp($0, preferredName: provider.suggestedName) }
                DispatchQueue.main.async { completion(copied) }
            }
        }
        return
    }
    if provider.hasItemConformingToTypeIdentifier(UTType.image.identifier) {
        provider.loadFileRepresentation(forTypeIdentifier: UTType.image.identifier) { tempURL, _ in
            if let tempURL, let data = try? Data(contentsOf: tempURL), let fileURL = hubDroppedImageDataToTempURL(data) {
                DispatchQueue.main.async { completion(fileURL) }
                return
            }
            provider.loadItem(forTypeIdentifier: UTType.image.identifier, options: nil) { item, _ in
                let fileURL = hubDroppedItemToImageURL(item)
                DispatchQueue.main.async { completion(fileURL) }
            }
        }
        return
    }
    let typeId = provider.registeredTypeIdentifiers.first ?? UTType.item.identifier
    provider.loadFileRepresentation(forTypeIdentifier: typeId) { tempURL, _ in
        if let tempURL, let copied = hubCopyDropFileToTemp(tempURL, preferredName: provider.suggestedName) {
            DispatchQueue.main.async { completion(copied) }
            return
        }
        provider.loadItem(forTypeIdentifier: UTType.item.identifier, options: nil) { item, _ in
            let url = hubFileURLFromLoadedItem(item)
            DispatchQueue.main.async { completion(url) }
        }
    }
}

private func hubDroppedImageDataToTempURL(_ data: Data) -> URL? {
    let norm = hubNormalizeWebImageData(data, filename: "dropped-image.png", mimeType: "image/png")
    let dir = FileManager.default.temporaryDirectory
        .appendingPathComponent("hub-drop-\(UUID().uuidString)", isDirectory: true)
    do {
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let url = dir.appendingPathComponent(norm.filename, isDirectory: false)
        try norm.data.write(to: url)
        return url
    } catch {
        return nil
    }
}

private func hubDroppedItemToImageURL(_ item: Any?) -> URL? {
    switch item {
    case let image as PlatformImage:
        guard let png = hubPNGData(from: image) else { return nil }
        return hubDroppedImageDataToTempURL(png)
    case let data as Data:
        return hubDroppedImageDataToTempURL(data)
    case let url as URL:
        guard let data = try? Data(contentsOf: url) else { return nil }
        return hubDroppedImageDataToTempURL(data)
    default:
        return nil
    }
}

#if canImport(AppKit)

@MainActor
func hubPasteboardHasAttachments() -> Bool {
    guard let types = NSPasteboard.general.types else { return false }
    return HubPasteboardMetadata.macHasAttachments(typeIdentifiers: types.map(\.rawValue))
}

@MainActor
func hubExtractPasteboardAttachments() -> ([URL], [HubPasteboardImageInput])? {
    let pb = NSPasteboard.general
    if let read = pb.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) as? [URL],
       !read.isEmpty {
        return (read, [])
    }
    guard let types = pb.types, HubPasteboardMetadata.macHasAttachments(typeIdentifiers: types.map(\.rawValue)) else {
        return nil
    }
    let preferredTypes: [(NSPasteboard.PasteboardType, String)] = [
        (.png, "png"),
        (NSPasteboard.PasteboardType(UTType.jpeg.identifier), "jpg"),
        (NSPasteboard.PasteboardType(UTType.gif.identifier), "gif"),
        (NSPasteboard.PasteboardType(UTType.webP.identifier), "webp"),
        (NSPasteboard.PasteboardType(UTType.heic.identifier), "heic"),
        (.tiff, "tiff"),
    ]
    for (ptype, ext) in preferredTypes {
        if let raw = pb.data(forType: ptype), !raw.isEmpty {
            return ([], [.rawData(raw, ext)])
        }
    }
    if let nsImg = NSImage(pasteboard: pb) {
        return ([], [.image(nsImg)])
    }
    return nil
}

#else

@MainActor
func hubPasteboardHasAttachments() -> Bool {
    UIPasteboard.general.hasImages
}

@MainActor
func hubExtractPasteboardAttachments() -> ([URL], [HubPasteboardImageInput])? {
    let pb = UIPasteboard.general
    guard pb.hasImages else { return nil }
    let preferredTypes: [(String, String)] = [
        (UTType.jpeg.identifier, "jpg"),
        (UTType.png.identifier, "png"),
        (UTType.gif.identifier, "gif"),
        (UTType.webP.identifier, "webp"),
        (UTType.heic.identifier, "heic"),
    ]
    for (tid, ext) in preferredTypes {
        if let raw = pb.data(forPasteboardType: tid), !raw.isEmpty {
            return ([], [.rawData(raw, ext)])
        }
    }
    if let imgs = pb.images, !imgs.isEmpty {
        return ([], imgs.map { .image($0) })
    }
    if let img = pb.image {
        return ([], [.image(img)])
    }
    return nil
}

#endif
