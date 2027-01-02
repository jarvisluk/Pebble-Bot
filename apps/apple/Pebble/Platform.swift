import AVFAudio; import AVKit; import Darwin; import ImageIO; import LocalAuthentication; import Observation; import PDFKit; import SwiftUI; import UniformTypeIdentifiers
#if os(iOS)
import Photos
import SafariServices
#endif
import VideoToolbox; import WebKit
#if os(iOS)
import StoreKit
#endif
#if canImport(UIKit)
import UIKit; typealias PlatformImage = UIImage
typealias PlatformColor = UIColor
#elseif canImport(AppKit)
import AppKit; import IOKit.ps; typealias PlatformImage = NSImage
typealias PlatformColor = NSColor
#endif
extension Image {
    init(platform img: PlatformImage) {
        #if canImport(UIKit)
        self.init(uiImage: img)
        #elseif canImport(AppKit)
        self.init(nsImage: img)
        #endif
    }
}
@MainActor func platformRenderAvatarMenuImage<V: View>(size: CGFloat, @ViewBuilder content: () -> V) -> PlatformImage? {
    let renderer = ImageRenderer(content: content() .frame(width: size, height: size))
    #if canImport(UIKit)
    renderer.scale = 3.0
    return renderer.uiImage?.withRenderingMode(.alwaysOriginal)
    #elseif canImport(AppKit)
    renderer.scale = 2.0; guard let img = renderer.nsImage else { return nil }; img.size = NSSize(width: size, height: size); img.isTemplate = false
    return img
    #endif
}
#if os(iOS)
func detectPlatformAppleDistributionChannel(storeKitEnvironment: StoreKitAppEnvironment? = nil) -> AppleDistributionChannel {
    let isSimulator: Bool = {
        #if targetEnvironment(simulator)
        return true
        #else
        return false
        #endif
    }()
    let isDebug: Bool = {
        #if DEBUG
        return true
        #else
        return false
        #endif
    }()
    let hasProvision = Bundle.main.path(forResource: "embedded", ofType: "mobileprovision") != nil
    let receiptName = Bundle.main.appStoreReceiptURL?.lastPathComponent
    return resolveAppleDistributionChannel(
        isMacOS: false,
        isSimulator: isSimulator,
        isDebug: isDebug,
        hasEmbeddedMobileProvision: hasProvision,
        appTransactionEnvironment: storeKitEnvironment,
        receiptLastPathComponent: receiptName
    )
}

var platformAppleDistributionChannel: AppleDistributionChannel {
    detectPlatformAppleDistributionChannel(storeKitEnvironment: nil)
}

func platformResolveStoreKitEnvironment() async -> StoreKitAppEnvironment? {
    #if targetEnvironment(simulator) || DEBUG
    return nil
    #else
    guard Bundle.main.path(forResource: "embedded", ofType: "mobileprovision") == nil else {
        return nil
    }
    guard let result = try? await AppTransaction.shared else {
        return nil
    }
    let tx: AppTransaction
    switch result {
    case .verified(let verified): tx = verified
    case .unverified(let unverified, _): tx = unverified
    }
    switch tx.environment {
    case .production: return .production
    case .sandbox: return .sandbox
    case .xcode: return .xcode
    default: return nil
    }
    #endif
}
#else
func detectPlatformAppleDistributionChannel(storeKitEnvironment _: StoreKitAppEnvironment? = nil) -> AppleDistributionChannel {
    .macOS
}

var platformAppleDistributionChannel: AppleDistributionChannel { .macOS }

func platformResolveStoreKitEnvironment() async -> StoreKitAppEnvironment? { nil }
#endif
enum AppFont {
    enum Role {
        case caption
        case secondary
        case body
        case cardTitle
        case title
        case hero
    }
    #if os(macOS)
    static let caption: CGFloat = 11; static let secondary: CGFloat = 12; static let body: CGFloat = 13; static let cardTitle: CGFloat = 13; static let title: CGFloat = 15
    static let hero: CGFloat = 17
    #else
    static let caption: CGFloat = 12; static let secondary: CGFloat = 15; static let body: CGFloat = 17; static let cardTitle: CGFloat = 17; static let title: CGFloat = 20
    static let hero: CGFloat = 22
    #endif
    static func pointSize(for role: Role) -> CGFloat {
        switch role {
        case .caption: return caption
        case .secondary: return secondary
        case .body: return body
        case .cardTitle: return cardTitle
        case .title: return title
        case .hero: return hero
        }
    }
    #if !os(macOS)
    static func textStyle(for role: Role) -> Font.TextStyle {
        switch role {
        case .caption: return .caption
        case .secondary: return .subheadline
        case .body: return .body
        case .cardTitle: return .headline
        case .title: return .title3
        case .hero: return .title2
        }
    }
    #endif
    static func font(_ role: Role, weight: Font.Weight? = nil, design: Font.Design? = nil) -> Font {
        #if os(macOS)
        return .system(size: pointSize(for: role), weight: weight ?? .regular, design: design ?? .default)
        #else
        return .system(textStyle(for: role), design: design, weight: weight ?? .regular)
        #endif
    }
    static var sectionHeader: Font {
        #if os(macOS)
        return .system(size: secondary, weight: .semibold)
        #else
        return .system(.footnote, weight: .semibold)
        #endif
    }
    #if canImport(UIKit)
    static func uiTextStyle(for role: Role) -> UIFont.TextStyle {
        switch role {
        case .caption: return .caption1
        case .secondary: return .subheadline
        case .body: return .body
        case .cardTitle: return .headline
        case .title: return .title3
        case .hero: return .title2
        }
    }
    static func platformFont(_ role: Role, weight: UIFont.Weight = .regular, for dynamicTypeSize: DynamicTypeSize? = nil) -> UIFont {
        let base = UIFont.systemFont(ofSize: pointSize(for: role), weight: weight); let metrics = UIFontMetrics(forTextStyle: uiTextStyle(for: role))
        if let dynamicTypeSize { let traits = UITraitCollection(preferredContentSizeCategory: UIContentSizeCategory(dynamicTypeSize)); return metrics.scaledFont(for: base, compatibleWith: traits) }
        return metrics.scaledFont(for: base)
    }
    static func platformMonospacedFont(_ role: Role, weight: UIFont.Weight = .regular, for dynamicTypeSize: DynamicTypeSize? = nil) -> UIFont {
        let base = UIFont.monospacedSystemFont(ofSize: pointSize(for: role), weight: weight); let metrics = UIFontMetrics(forTextStyle: uiTextStyle(for: role))
        if let dynamicTypeSize { let traits = UITraitCollection(preferredContentSizeCategory: UIContentSizeCategory(dynamicTypeSize)); return metrics.scaledFont(for: base, compatibleWith: traits) }
        return metrics.scaledFont(for: base)
    }
    static func scaledPointSize(_ role: Role, for dynamicTypeSize: DynamicTypeSize) -> CGFloat { let traits = UITraitCollection(preferredContentSizeCategory: UIContentSizeCategory(dynamicTypeSize)); return UIFontMetrics(forTextStyle: uiTextStyle(for: role)).scaledValue(for: pointSize(for: role), compatibleWith: traits) }
    #elseif canImport(AppKit)
    static func platformFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont { NSFont.systemFont(ofSize: pointSize(for: role), weight: weight) }; static func platformMonospacedFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont { NSFont.monospacedSystemFont(ofSize: pointSize(for: role), weight: weight) }
    static func scaledPointSize(_ role: Role, for _: DynamicTypeSize) -> CGFloat { pointSize(for: role) }
    #endif
}
var platformSeparatorColor: Color {
    #if canImport(UIKit)
    return Color(uiColor: .separator)
    #elseif canImport(AppKit)
    return Color(nsColor: .separatorColor)
    #else
    return Color.gray.opacity(0.3)
    #endif
}
func platformColorToHex(_ c: Color) -> String? {
    var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 0
    #if canImport(UIKit)
    guard UIColor(c).getRed(&r, green: &g, blue: &b, alpha: &a) else { return nil }
    #elseif canImport(AppKit)
    guard let srgb = NSColor(c).usingColorSpace(.sRGB) else { return nil }
    srgb.getRed(&r, green: &g, blue: &b, alpha: &a)
    #endif
    let ri = max(0, min(255, Int((r * 255).rounded()))); let gi = max(0, min(255, Int((g * 255).rounded()))); let bi = max(0, min(255, Int((b * 255).rounded()))); return String(format: "#%02x%02x%02x", ri, gi, bi)
}
func copyToClipboard(_ s: String) {
    #if canImport(UIKit)
    UIPasteboard.general.string = s
    #elseif canImport(AppKit)
    let pb = NSPasteboard.general
    pb.clearContents()
    pb.setString(s, forType: .string)
    #endif
}
func readClipboardString() -> String {
    #if canImport(UIKit)
    return UIPasteboard.general.string ?? ""
    #elseif canImport(AppKit)
    return NSPasteboard.general.string(forType: .string) ?? ""
    #else
    return ""
    #endif
}
func readClipboardChangeCount() -> Int {
    #if canImport(UIKit)
    return UIPasteboard.general.changeCount
    #elseif canImport(AppKit)
    return NSPasteboard.general.changeCount
    #else
    return 0
    #endif
}
func openExternalURL(_ url: URL) {
    guard isAllowedExternalWebURL(url) else { return }
    #if canImport(UIKit)
    UIApplication.shared.open(url)
    #elseif canImport(AppKit)
    NSWorkspace.shared.open(url)
    #endif
}
@MainActor
func openApplePasswordsApp() {
    #if os(iOS)
    if let url = URL(string: "passwords://") {
        UIApplication.shared.open(url)
    }
    #elseif os(macOS)
    let appURL = URL(fileURLWithPath: "/System/Applications/Passwords.app")
    if FileManager.default.fileExists(atPath: appURL.path) {
        NSWorkspace.shared.openApplication(at: appURL, configuration: NSWorkspace.OpenConfiguration())
    } else if let url = URL(string: "passwords://") {
        NSWorkspace.shared.open(url)
    }
    #endif
}
#if os(iOS)
@MainActor
private final class InAppSafariAuthPresenter: NSObject, SFSafariViewControllerDelegate, UIAdaptivePresentationControllerDelegate {
    static let shared = InAppSafariAuthPresenter()

    private weak var activeSafari: SFSafariViewController?
    private var activeURL: URL?
    private var onUserDismiss: (@MainActor () -> Void)?
    private var pendingURL: URL?
    private var pendingOnUserDismiss: (@MainActor () -> Void)?

    func present(_ url: URL, onUserDismiss: @escaping @MainActor () -> Void) {
        guard isAllowedExternalWebURL(url),
              let scheme = url.scheme?.lowercased(),
              scheme == "http" || scheme == "https" else { return }

        if let current = activeSafari, !current.isBeingDismissed {
            if activeURL == url {
                self.onUserDismiss = onUserDismiss
                return
            }
            pendingURL = url
            pendingOnUserDismiss = onUserDismiss
            activeSafari = nil
            activeURL = nil
            self.onUserDismiss = nil
            current.dismiss(animated: true) { [weak self] in
                Task { @MainActor in
                    guard let self, let nextURL = self.pendingURL else { return }
                    let nextDismiss = self.pendingOnUserDismiss
                    self.pendingURL = nil
                    self.pendingOnUserDismiss = nil
                    self.presentImmediately(nextURL, onUserDismiss: nextDismiss ?? {})
                }
            }
            return
        }

        presentImmediately(url, onUserDismiss: onUserDismiss)
    }

    func dismiss() {
        pendingURL = nil
        pendingOnUserDismiss = nil
        guard let current = activeSafari else {
            activeURL = nil
            onUserDismiss = nil
            return
        }
        activeSafari = nil
        activeURL = nil
        onUserDismiss = nil
        if !current.isBeingDismissed {
            current.dismiss(animated: true)
        }
    }

    private func presentImmediately(_ url: URL, onUserDismiss: @escaping @MainActor () -> Void) {
        guard let presenter = resolveTopPresenter() else {
            UIApplication.shared.open(url)
            return
        }
        let config = SFSafariViewController.Configuration()
        config.entersReaderIfAvailable = false
        config.barCollapsingEnabled = true
        let safari = SFSafariViewController(url: url, configuration: config)
        safari.dismissButtonStyle = .done
        safari.modalPresentationStyle = .pageSheet
        safari.delegate = self
        safari.presentationController?.delegate = self
        activeSafari = safari
        activeURL = url
        self.onUserDismiss = onUserDismiss
        presenter.present(safari, animated: true)
    }

    private func resolveTopPresenter() -> UIViewController? {
        let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
        let activeScenes = scenes.filter { $0.activationState == .foregroundActive }
        let orderedScenes = activeScenes.isEmpty ? scenes : activeScenes
        let normalWindows = orderedScenes.flatMap(\.windows).filter {
            $0.windowLevel == .normal && !$0.isHidden && $0.rootViewController != nil
        }
        let root = normalWindows.first(where: \.isKeyWindow)?.rootViewController
            ?? normalWindows.first?.rootViewController
            ?? orderedScenes.flatMap(\.windows).first(where: { !$0.isHidden && $0.rootViewController != nil })?.rootViewController
        guard var top = root else { return nil }
        while let presented = top.presentedViewController, !presented.isBeingDismissed {
            top = presented
        }
        return top
    }

    nonisolated func safariViewControllerDidFinish(_ controller: SFSafariViewController) {
        MainActor.assumeIsolated {
            self.handleManualDismiss(from: controller)
        }
    }

    nonisolated func presentationControllerDidDismiss(_ presentationController: UIPresentationController) {
        MainActor.assumeIsolated {
            self.handleManualDismiss(from: presentationController.presentedViewController)
        }
    }

    private func handleManualDismiss(from controller: UIViewController) {
        guard activeSafari === controller else { return }
        let callback = onUserDismiss
        activeSafari = nil
        activeURL = nil
        onUserDismiss = nil
        callback?()
    }
}
#endif
@MainActor func platformPresentTailscaleAuthBrowser(_ url: URL, onUserDismiss: @escaping @MainActor () -> Void) {
    #if os(iOS)
    InAppSafariAuthPresenter.shared.present(url, onUserDismiss: onUserDismiss)
    #else
    openExternalURL(url)
    #endif
}
@MainActor func platformDismissTailscaleAuthBrowser() {
    #if os(iOS)
    InAppSafariAuthPresenter.shared.dismiss()
    #endif
}
private func platformHardwareMachineIdentifier() -> String {
    var info = utsname()
    uname(&info)
    let raw = withUnsafePointer(to: &info.machine) { ptr in
        ptr.withMemoryRebound(to: CChar.self, capacity: Int(_SYS_NAMELEN)) {
            String(cString: $0)
        }
    }
    let lowered = raw.lowercased()
    if lowered == "arm64" || lowered == "x86_64" || lowered == "i386" {
        if let simModel = ProcessInfo.processInfo.environment["SIMULATOR_MODEL_IDENTIFIER"]?.trimmingCharacters(in: .whitespacesAndNewlines),
           !simModel.isEmpty {
            return simModel
        }
    }
    return raw
}
@MainActor func platformMobileTailscaleHostname() -> String {
    #if os(iOS)
    return TailscaleMobileHostname.build(
        deviceName: UIDevice.current.name,
        machineIdentifier: platformHardwareMachineIdentifier(),
        isPad: UIDevice.current.userInterfaceIdiom == .pad
    )
    #else
    return TailscaleMobileHostname.build(
        deviceName: Host.current().localizedName ?? ProcessInfo.processInfo.hostName,
        machineIdentifier: platformHardwareMachineIdentifier(),
        isPad: false
    )
    #endif
}
extension View {
    @ViewBuilder func hubSecretInputSemantics(kind: String?, allowAutofill: Bool) -> some View {
        let normalized = (kind ?? "").lowercased()
        if allowAutofill {
            #if canImport(UIKit)
            switch normalized {
            case "username":
                self
                    .textContentType(.username).textInputAutocapitalization(.never).autocorrectionDisabled(true)
            case "email":
                self
                    .textContentType(.emailAddress).keyboardType(.emailAddress).textInputAutocapitalization(.never).autocorrectionDisabled(true)
            case "password":
                self
                    .textContentType(.password).textInputAutocapitalization(.never).autocorrectionDisabled(true)
            case "otp":
                self
                    .textContentType(.oneTimeCode).keyboardType(.numberPad).autocorrectionDisabled(true)
            default:
                self
                    .textInputAutocapitalization(.never).autocorrectionDisabled(true)
            }
            #else
            switch normalized {
            case "username": self.textContentType(.username).autocorrectionDisabled(true)
            case "email": self.textContentType(.emailAddress).autocorrectionDisabled(true)
            case "password": self.textContentType(.password).autocorrectionDisabled(true)
            case "otp": self.textContentType(.oneTimeCode).autocorrectionDisabled(true)
            default: self.autocorrectionDisabled(true)
            }
            #endif
        } else {
            #if canImport(UIKit)
            self
                .textInputAutocapitalization(.never).autocorrectionDisabled(true)
            #else
            self
                .autocorrectionDisabled(true)
            #endif
        }
    }
}
func openSystemSettingsURL(_ url: URL) {
    guard let scheme = url.scheme?.lowercased() else { return }
    #if canImport(UIKit)
    guard scheme == "app-settings" || url.absoluteString == UIApplication.openSettingsURLString else { return }
    UIApplication.shared.open(url)
    #elseif canImport(AppKit)
    guard scheme == "x-apple.systempreferences" else { return }
    NSWorkspace.shared.open(url)
    #endif
}
private func platformImageByteCost(_ image: PlatformImage) -> Int {
    #if canImport(UIKit)
    let scale = Int(max(1, image.scale))
    return max(1, Int(image.size.width) * scale * Int(image.size.height) * scale * 4)
    #elseif canImport(AppKit)
    if let rep = image.representations.first, rep.pixelsWide > 0, rep.pixelsHigh > 0 {
        return max(1, rep.pixelsWide * rep.pixelsHigh * 4)
    }
    return max(1, Int(image.size.width) * Int(image.size.height) * 4)
    #else
    return 1
    #endif
}
private func decodePlatformImageSync(from src: CGImageSource, maxPixelSize: Int?, knownMaxSide: Int?) -> PlatformImage? {
    var opts: [CFString: Any] = [
        kCGImageSourceCreateThumbnailFromImageAlways: true,
        kCGImageSourceCreateThumbnailWithTransform: true,
        kCGImageSourceShouldCacheImmediately: true
    ]
    if let maxPixelSize, maxPixelSize > 0 {
        opts[kCGImageSourceThumbnailMaxPixelSize] = maxPixelSize
    } else if let knownMaxSide, knownMaxSide > 0 {
        opts[kCGImageSourceThumbnailMaxPixelSize] = knownMaxSide
    } else if let props = CGImageSourceCopyPropertiesAtIndex(src, 0, nil) as? [CFString: Any],
              let w = props[kCGImagePropertyPixelWidth] as? Int,
              let h = props[kCGImagePropertyPixelHeight] as? Int,
              max(w, h) > 0 {
        opts[kCGImageSourceThumbnailMaxPixelSize] = max(w, h)
    }
    let cgImage = CGImageSourceCreateThumbnailAtIndex(src, 0, opts as CFDictionary)
        ?? CGImageSourceCreateImageAtIndex(src, 0, [kCGImageSourceShouldCacheImmediately: true] as CFDictionary)
    guard let cgImage else { return nil }
    #if canImport(UIKit)
    return UIImage(cgImage: cgImage)
    #elseif canImport(AppKit)
    return NSImage(cgImage: cgImage, size: NSSize(width: cgImage.width, height: cgImage.height))
    #endif
}
func decodePlatformImageSync(from data: Data, maxPixelSize: Int? = nil) -> PlatformImage? {
    guard !data.isEmpty else { return nil }
    guard let src = CGImageSourceCreateWithData(data as CFData, nil) else { return nil }
    return decodePlatformImageSync(from: src, maxPixelSize: maxPixelSize, knownMaxSide: nil)
}
func decodePlatformImage(from data: Data, maxPixelSize: Int? = nil) async -> PlatformImage? {
    guard !data.isEmpty else { return nil }; return await Task.detached(priority: .userInitiated) { decodePlatformImageSync(from: data, maxPixelSize: maxPixelSize) }.value
}
enum AuthMediaImageCache {
    private static let cache: NSCache<NSString, PlatformImage> = {
        let c = NSCache<NSString, PlatformImage>(); c.totalCostLimit = 64 * 1024 * 1024
        return c
    }()
    static func image(forKey key: String) -> PlatformImage? { cache.object(forKey: key as NSString) }
    static func removeAll() { cache.removeAllObjects() }
    static func insert(_ image: PlatformImage, forKey key: String) {
        cache.setObject(image, forKey: key as NSString, cost: platformImageByteCost(image))
    }
}
private struct HubCompactKey: EnvironmentKey { static let defaultValue = false }
private struct HubVerticalCompactKey: EnvironmentKey { static let defaultValue = false }
private struct HubWindowVisibleKey: EnvironmentKey { static let defaultValue = true }
private struct HubAppActiveKey: EnvironmentKey { static let defaultValue = true }
private struct HubDesktopKeepaliveKey: EnvironmentKey { static let defaultValue = true }
private struct HubDesktopBackgroundPausedKey: EnvironmentKey { static let defaultValue = false }
private struct HubDesktopStageOccludedKey: EnvironmentKey { static let defaultValue = false }
struct PebbleVisibilitySnapshot: Equatable, Sendable {
    let isMainWindowOpen: Bool
    let isMainContentVisible: Bool
    let isAnimationsActive: Bool
}
enum MacWindowBackgroundTrimAction: Equatable, Sendable {
    case none
    case cancelPendingTrim
    case scheduleHiddenGraceTrim
    case trimForClosedWindow
}
enum PebbleVisibilityPolicy {
    static func resolve(
        isWindowlessSession: Bool,
        hasVisibleWindow: Bool,
        isMiniaturized: Bool,
        isOccluded: Bool,
        isAppHidden: Bool,
        isAppActive: Bool,
        isRegressionMode: Bool = false
    ) -> PebbleVisibilitySnapshot {
        if isRegressionMode {
            return PebbleVisibilitySnapshot(isMainWindowOpen: true, isMainContentVisible: true, isAnimationsActive: isAppActive)
        }
        let open = !isWindowlessSession && hasVisibleWindow
        let visible = open && !isMiniaturized && !isOccluded && !isAppHidden
        let animate = visible && isAppActive
        return PebbleVisibilitySnapshot(
            isMainWindowOpen: open,
            isMainContentVisible: visible,
            isAnimationsActive: animate
        )
    }
    static func trimAction(from prev: PebbleVisibilitySnapshot, to next: PebbleVisibilitySnapshot) -> MacWindowBackgroundTrimAction {
        if next.isMainContentVisible {
            return .cancelPendingTrim
        }
        if prev.isMainWindowOpen && !next.isMainWindowOpen {
            return .trimForClosedWindow
        }
        if prev.isMainContentVisible && !next.isMainContentVisible {
            return .scheduleHiddenGraceTrim
        }
        return .none
    }
}
func platformReleaseMallocMemory() {
    #if os(macOS)
    CATransaction.flush()
    #endif
    malloc_zone_pressure_relief(nil, 0)
}
extension EnvironmentValues {
    var hubCompact: Bool {
        get { self[HubCompactKey.self] }
        set { self[HubCompactKey.self] = newValue }
    }
    var hubVerticalCompact: Bool {
        get { self[HubVerticalCompactKey.self] }
        set { self[HubVerticalCompactKey.self] = newValue }
    }
    var hubWindowVisible: Bool {
        get { self[HubWindowVisibleKey.self] }
        set { self[HubWindowVisibleKey.self] = newValue }
    }
    var hubAppActive: Bool {
        get { self[HubAppActiveKey.self] }
        set { self[HubAppActiveKey.self] = newValue }
    }
    var hubDesktopKeepalive: Bool {
        get { self[HubDesktopKeepaliveKey.self] }
        set { self[HubDesktopKeepaliveKey.self] = newValue }
    }
    var hubDesktopBackgroundPaused: Bool {
        get { self[HubDesktopBackgroundPausedKey.self] }
        set { self[HubDesktopBackgroundPausedKey.self] = newValue }
    }
    var hubDesktopStageOccluded: Bool {
        get { self[HubDesktopStageOccludedKey.self] }
        set { self[HubDesktopStageOccludedKey.self] = newValue }
    }
}
func hubIsCompactSizeClass(horizontalIsCompact: Bool, verticalIsCompact: Bool) -> Bool { horizontalIsCompact }; func hubIsCompactLandscape(compact: Bool, verticalIsCompact: Bool = false, size: CGSize) -> Bool { platformIsTouch && (compact || verticalIsCompact) && size.width > size.height && size.height > 0 }
var platformNotificationSettingsURL: URL? {
    #if os(iOS)
    return URL(string: UIApplication.openSettingsURLString)
    #elseif os(macOS)
    return URL(string: "x-apple.systempreferences:com.apple.Notifications-Settings.extension")
    #else
    return nil
    #endif
}
var platformAppSettingsURL: URL? {
    #if os(iOS)
    return URL(string: UIApplication.openSettingsURLString)
    #elseif os(macOS)
    return URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy")
    #else
    return nil
    #endif
}
var platformSwitchControlSize: ControlSize {
    #if os(macOS)
    return .small
    #else
    return .regular
    #endif
}
var platformIsTouch: Bool {
    #if os(iOS)
    return true
    #else
    return false
    #endif
}
var platformSupportsEmbeddedTailscale: Bool {
    #if os(iOS)
    return true
    #else
    return false
    #endif
}
var platformControlSize: ControlSize {
    return .regular
}
var platformMinHitTarget: CGFloat {
    #if os(macOS)
    return 28
    #else
    return 44
    #endif
}
var platformStageTabHeight: CGFloat {
    #if os(macOS)
    return 32
    #else
    return 44
    #endif
}
var platformStageTabCloseWidth: CGFloat {
    #if os(macOS)
    return 28
    #else
    return 44
    #endif
}
var platformStageWideUsesInlineToolbarTabs: Bool {
    #if os(macOS)
    return true
    #else
    return false
    #endif
}
var platformStageWideUsesElasticSplit: Bool {
    return false
}
var platformStageExpandedHeaderHeight: CGFloat {
    #if os(macOS)
    return 44
    #else
    return 58
    #endif
}
var platformSearchBarHeight: CGFloat {
    #if os(macOS)
    return 32
    #else
    return 44
    #endif
}
var platformProgressControlSize: ControlSize {
    #if os(macOS)
    return .small
    #else
    return .regular
    #endif
}
var platformInlineProgressControlSize: ControlSize {
    #if os(macOS)
    return .mini
    #else
    return .small
    #endif
}
var platformSupportsPhotoPicker: Bool {
    #if os(iOS)
    return true
    #else
    return false
    #endif
}
var platformNotificationSectionTitleKey: String {
    #if os(iOS)
    return "pushSection"
    #else
    return "pushSectionMac"
    #endif
}
func normalizeShortGitCommit(_ raw: String?) -> String {
    let s = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    if s.isEmpty || s == "unknown" || s.hasPrefix("$(") { return "" }
    return String(s.prefix(8))
}
func formatVersionWithCommit(_ version: String?, commit: String?) -> String {
    let ver = (version ?? "").trimmingCharacters(in: .whitespacesAndNewlines); guard !ver.isEmpty else { return "—" }; let sha = normalizeShortGitCommit(commit); return sha.isEmpty ? ver : "\(ver) (\(sha))"
}
var platformAppVersionString: String {
    let info = Bundle.main.infoDictionary; let ver = (info?["CFBundleShortVersionString"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""; let build = (info?["CFBundleVersion"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""; let sha = normalizeShortGitCommit(info?["PebbleGitCommit"] as? String)
    if ver.isEmpty { return "1.0.0" }
    var meta: [String] = []
    if !build.isEmpty && build != ver { meta.append(build) }
    if !sha.isEmpty { meta.append(sha) }
    if !meta.isEmpty { return "\(ver) (\(meta.joined(separator: " · ")))" }
    return ver
}
var platformCurrentShortVersion: String { let info = Bundle.main.infoDictionary; let ver = (info?["CFBundleShortVersionString"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""; return ver.isEmpty ? "0.1.0" : ver }
@MainActor func platformManagedHostLabel(hub: HubStore) -> String? {
    #if os(macOS)
    guard hub.managedMode else { return nil }; let label = hub.t("macModeLocalTag")
    switch hub.connState {
    case .connecting: return "\(label) · \(hub.t("connectingShort"))"
    case .unauthorized: return "\(label) · \(hub.t("needsToken"))"
    case .error: return "\(label) · \(hub.t("connLost"))"
    case .connected: return hub.online ? label : "\(label) · \(hub.t("reconnecting"))"
    case .idle: return hub.t("disconnected")
    }
    #else
    return nil
    #endif
}
struct PlatformNotificationExtrasRows: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p
    var body: some View {
        #if os(iOS)
        let la = LiveActivityManager.shared; let pm = PushManager.shared
        LabeledContent(hub.t("pushLiveActivity")) { Text(la.activitiesEnabled ? hub.t("pushEnabled") : hub.t("pushDisabled")).foregroundStyle(la.activitiesEnabled ? p.sageInk : p.mute) }
        LabeledContent(hub.t("pushServerChannel")) { Text(pushModeLabel(pm.serverStatus.mode)).foregroundStyle(pm.serverStatus.configured ? p.sageInk : p.mute) }
        #else
        EmptyView()
        #endif
    }
    private func pushModeLabel(_ mode: String) -> String {
        switch mode {
        case "direct": return hub.t("pushModeDirect")
        case "relay": return hub.t("pushModeRelay")
        default: return hub.t("pushModeDisabled")
        }
    }
}
struct PlatformMacMenuBarRow: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p
    var body: some View {
        #if os(macOS)
        @Bindable var h = hub
        let launchMgr = MacLaunchAtLoginManager.shared
        Toggle(hub.t("macShowMenuBar"), isOn: $h.showMenuBarIcon).tint(p.sageInk)
        Toggle(hub.t("macLaunchAtLogin"), isOn: Binding(
            get: { launchMgr.isEnabled },
            set: { next in
                launchMgr.setEnabled(next) {
                    if !hub.showMenuBarIcon { hub.showMenuBarIcon = true }
                }
            }
        )).tint(p.sageInk)
        VStack(alignment: .leading, spacing: 2) {
            Toggle(hub.t("macStartWithoutWindow"), isOn: Binding(
                get: { launchMgr.startWithoutWindow },
                set: { next in
                    launchMgr.setStartWithoutWindow(next) {
                        if !hub.showMenuBarIcon { hub.showMenuBarIcon = true }
                    }
                }
            )).tint(p.sageInk).disabled(!launchMgr.isEnabled)
            Text(hub.t("macStartWithoutWindowDesc")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
        }
        .onAppear { launchMgr.refreshStatus() }
        if launchMgr.requiresApproval {
            HStack(spacing: 8) {
                Text(hub.t("macLaunchNeedsApproval")).font(AppFont.font(.caption)).foregroundStyle(p.busyInk)
                Spacer(minLength: 8)
                Button(hub.t("macOpenLoginItems")) { launchMgr.openSystemSettingsLoginItems() }
                    .buttonStyle(.bordered).controlSize(platformControlSize)
            }
        }
        if !launchMgr.lastError.isEmpty {
            Text(launchMgr.lastError).font(AppFont.font(.caption)).foregroundStyle(p.pinkInk)
        }
        #else
        EmptyView()
        #endif
    }
}
struct PlatformDesktopHostModeSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    #if os(macOS)
    @State private var confirmReset = false
    #endif
    var body: some View {
        #if os(macOS)
        let host = DesktopHostManager.shared; let snap = host.snapshot
        Section(hub.t("macHostSection")) {
            LabeledContent(hub.t("macCurrentMode")) {
                HStack(spacing: 6) {
                    if host.daemonOutdated { Tag(text: hub.t("nodeOutdatedTag"), bg: p.pink, fg: p.pinkInk) }
                    Text(hub.t("macModeLocalTag")).foregroundStyle(.secondary)
                }
            }
            if !snap.dataDir.isEmpty {
                LabeledContent(hub.t("macDataDir")) { Text(snap.dataDir).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle) }
            }
            Button(hub.t("macOpenDataDir")) { host.openDataDir() }
            Button(hub.t("ubPermReopenBtn")) { NotificationCenter.default.post(name: .hubOpenUnboxPermissions, object: nil) }
            Button(hub.t("macSwitchMode")) { confirmReset = true }
        }
        .alert(hub.t("macSwitchModeConfirmTitle"), isPresented: $confirmReset) {
            Button(hub.t("cancel"), role: .cancel) {}
            Button(hub.t("macSwitchMode")) {
                Task { await host.resetMode() }
            }
        } message: { Text(hub.t("macSwitchModeConfirmDesc")) }
        #else
        EmptyView()
        #endif
    }
}
#if os(macOS)
private final class MacSeamlessTitlebarView: NSView {
    weak var appliedWindow: NSWindow?
    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        applyIfNeeded()
    }
    func applyIfNeeded() {
        guard let window, appliedWindow !== window else { return }; appliedWindow = window
        DispatchQueue.main.async { [weak window] in
            guard let window else { return }
            if #unavailable(macOS 26.0) {
                if !window.titlebarAppearsTransparent { window.titlebarAppearsTransparent = true }
            }
            if window.titlebarSeparatorStyle != .none { window.titlebarSeparatorStyle = .none }
            if window.toolbarStyle != .unified { window.toolbarStyle = .unified }
        }
    }
}
private struct MacSeamlessTitlebarBridge: NSViewRepresentable {
    func makeNSView(context: Context) -> MacSeamlessTitlebarView { MacSeamlessTitlebarView() }; func updateNSView(_ nsView: MacSeamlessTitlebarView, context: Context) { nsView.applyIfNeeded() }
}
private final class MacToolbarItemWidthSyncView: NSView {
    var targetWidth: CGFloat = 0 { didSet { if abs(oldValue - targetWidth) > 0.5 || trackedItemView == nil { scheduleSync() } } }
    private weak var trackedItemView: NSView?
    private var widthConstraint: NSLayoutConstraint?
    private var pendingSync = false
    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        if window == nil { detachConstraint() } else { scheduleSync() }
    }
    deinit { widthConstraint?.isActive = false }
    private func detachConstraint() {
        widthConstraint?.isActive = false; widthConstraint = nil; trackedItemView = nil
    }
    func scheduleSync() {
        guard !pendingSync else { return }; pendingSync = true
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }; self.pendingSync = false; self.applySync()
        }
    }
    private func applySync() {
        guard let window, targetWidth > 1 else { return }
        guard let itemView = window.toolbar?.items.compactMap(\.view).first(where: { self.isDescendant(of: $0) }) else { return }
        if !itemView.clipsToBounds { itemView.clipsToBounds = true }
        var changed = false
        if trackedItemView !== itemView {
            widthConstraint?.isActive = false
            let c = itemView.widthAnchor.constraint(equalToConstant: targetWidth)
            c.priority = .defaultHigh
            c.isActive = true
            widthConstraint = c
            trackedItemView = itemView
            changed = true
        } else if let c = widthConstraint, abs(c.constant - targetWidth) > 0.5 {
            c.constant = targetWidth
            changed = true
        }
        guard changed else { return }
        itemView.invalidateIntrinsicContentSize()
        itemView.needsLayout = true
        itemView.superview?.needsLayout = true
        itemView.superview?.superview?.needsLayout = true
    }
}
private struct MacToolbarItemWidthSync: NSViewRepresentable {
    var targetWidth: CGFloat
    func makeNSView(context: Context) -> MacToolbarItemWidthSyncView { let v = MacToolbarItemWidthSyncView(); v.targetWidth = targetWidth; return v }
    func updateNSView(_ nsView: MacToolbarItemWidthSyncView, context: Context) { nsView.targetWidth = targetWidth }
}
private struct MacSeamlessWindowToolbarModifier: ViewModifier {
    func body(content: Content) -> some View {
        if #available(macOS 26.0, *) {
            content
                .background(MacSeamlessTitlebarBridge())
        } else if #available(macOS 15.0, *) {
            content
                .toolbarBackgroundVisibility(.hidden, for: .windowToolbar).background(MacSeamlessTitlebarBridge())
        } else {
            content
                .background(MacSeamlessTitlebarBridge())
        }
    }
}
private struct MacTopScrollFadeModifier: ViewModifier {
    var fadeColor: Color; @State private var topInset: CGFloat = 0
    func body(content: Content) -> some View {
        content
            .background {
                GeometryReader { geo in
                    Color.clear
                        .onAppear { topInset = geo.safeAreaInsets.top }.onChange(of: geo.safeAreaInsets.top) { _, next in
                            if abs(next - topInset) > 0.5 { topInset = next }
                        }
                }
            }
            .overlay(alignment: .top) {
                if topInset > 1 { LinearGradient(stops: [.init(color: fadeColor.opacity(0.88), location: 0), .init(color: fadeColor.opacity(0.68), location: 0.28), .init(color: fadeColor.opacity(0.40), location: 0.56), .init(color: fadeColor.opacity(0.16), location: 0.80), .init(color: fadeColor.opacity(0), location: 1)], startPoint: .top, endPoint: .bottom).frame(height: topInset + 8).ignoresSafeArea(edges: .top).allowsHitTesting(false) }
            }
    }
}
private struct MacClearInitialFocusBridge: NSViewRepresentable {
    final class Coordinator { var didClear = false }
    func makeCoordinator() -> Coordinator { Coordinator() }
    func makeNSView(context: Context) -> NSView {
        let view = NSView()
        scheduleClear(for: view, coordinator: context.coordinator)
        return view
    }
    func updateNSView(_ nsView: NSView, context: Context) { scheduleClear(for: nsView, coordinator: context.coordinator) }
    private func scheduleClear(for view: NSView, coordinator: Coordinator) {
        guard !coordinator.didClear else { return }
        DispatchQueue.main.async { [weak view] in
            guard let window = view?.window, !coordinator.didClear else { return }; coordinator.didClear = true
            window.makeFirstResponder(nil)
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) { [weak window] in window?.makeFirstResponder(nil) }
        }
    }
}
private final class MacWindowObserverView: NSView {
    var onVisibilityChange: ((Bool) -> Void)?
    private weak var observedWindow: NSWindow?
    private var tokens: [NSObjectProtocol] = []
    private var revealGraceUntil: CFAbsoluteTime = 0
    deinit { removeObservers() }
    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        bindWindow(window)
        DispatchQueue.main.async { [weak self] in self?.evaluateVisibility() }
    }
    private func removeObservers() {
        let nc = NotificationCenter.default
        for t in tokens { nc.removeObserver(t) }
        tokens.removeAll()
        observedWindow = nil
    }
    private func bindWindow(_ win: NSWindow?) {
        guard win !== observedWindow || tokens.isEmpty else { return }
        removeObservers()
        observedWindow = win; let nc = NotificationCenter.default
        tokens.append(nc.addObserver(forName: .hubMacWindowRevealing, object: nil, queue: .main) { [weak self] _ in
            guard let self else { return }
            self.revealGraceUntil = CFAbsoluteTimeGetCurrent() + 0.6
            self.onVisibilityChange?(true)
        })
        tokens.append(nc.addObserver(forName: NSApplication.didHideNotification, object: NSApp, queue: .main) { [weak self] _ in self?.revealGraceUntil = 0; self?.evaluateVisibility() })
        tokens.append(nc.addObserver(forName: NSApplication.didUnhideNotification, object: NSApp, queue: .main) { [weak self] _ in self?.evaluateVisibility() })
        guard let win else { return }; let names: [Notification.Name] = [NSWindow.didChangeOcclusionStateNotification, NSWindow.didMiniaturizeNotification, NSWindow.didDeminiaturizeNotification]
        for name in names {
            tokens.append(nc.addObserver(forName: name, object: win, queue: .main) { [weak self] _ in self?.evaluateVisibility() })
        }
        tokens.append(nc.addObserver(forName: NSWindow.willCloseNotification, object: win, queue: .main) { [weak self] _ in self?.revealGraceUntil = 0; self?.onVisibilityChange?(false) })
    }
    func evaluateVisibility() {
        guard let win = window else { return }; let isVisible = !(NSApp?.isHidden ?? false) && win.isVisible && !win.isMiniaturized && win.occlusionState.contains(.visible)
        if !isVisible && CFAbsoluteTimeGetCurrent() < revealGraceUntil { return }
        if isVisible { revealGraceUntil = 0 }
        onVisibilityChange?(isVisible)
    }
}
private struct MacWindowVisibilityBridge: NSViewRepresentable {
    @Binding var visible: Bool
    func makeNSView(context: Context) -> MacWindowObserverView {
        let view = MacWindowObserverView()
        view.onVisibilityChange = { next in
            DispatchQueue.main.async {
                if visible != next { visible = next }
            }
        }
        return view
    }
    func updateNSView(_ nsView: MacWindowObserverView, context: Context) {
        nsView.onVisibilityChange = { next in
            DispatchQueue.main.async {
                if visible != next { visible = next }
            }
        }
    }
}
private struct MacWindowVisibilityModifier: ViewModifier {
    @State private var visible = true
    @State private var appActive = NSApp?.isActive ?? true
    @State private var screenLocked = false
    @State private var displayAsleep = false
    func body(content: Content) -> some View {
        let effectiveVisible = visible && !screenLocked && !displayAsleep
        content
            .environment(\.hubWindowVisible, effectiveVisible)
            .environment(\.hubAppActive, appActive && !screenLocked && !displayAsleep)
            .environment(\.hubDesktopKeepalive, effectiveVisible)
            .environment(\.hubDesktopBackgroundPaused, screenLocked || displayAsleep)
            .environment(\.pebbleStageAnimationsActive, effectiveVisible && appActive && PebbleEnergyBudget.shared.allowsPrimaryAnimation)
            .environment(\.pebbleStageAnimationInterval, PebbleEnergyBudget.shared.animationInterval)
            .background(MacWindowVisibilityBridge(visible: $visible))
            .onReceive(NotificationCenter.default.publisher(for: .hubMacWindowRevealing)) { _ in
                if !visible { visible = true }
            }
            .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
                if !appActive { appActive = true }
            }
            .onReceive(NotificationCenter.default.publisher(for: NSApplication.didResignActiveNotification)) { _ in
                if appActive { appActive = false }
            }
            .onReceive(DistributedNotificationCenter.default().publisher(for: Notification.Name("com.apple.screenIsLocked"))) { _ in
                if !screenLocked { screenLocked = true }
            }
            .onReceive(DistributedNotificationCenter.default().publisher(for: Notification.Name("com.apple.screenIsUnlocked"))) { _ in
                if screenLocked { screenLocked = false }
            }
            .onReceive(NSWorkspace.shared.notificationCenter.publisher(for: NSWorkspace.screensDidSleepNotification)) { _ in
                if !displayAsleep { displayAsleep = true }
            }
            .onReceive(NSWorkspace.shared.notificationCenter.publisher(for: NSWorkspace.screensDidWakeNotification)) { _ in
                if displayAsleep { displayAsleep = false }
            }
    }
}
@MainActor @Observable
final class MacWindowVisibilityMonitor {
    private(set) var snapshot: PebbleVisibilitySnapshot
    private(set) var isAppActive: Bool
    @ObservationIgnored var onVisibilityTransition: ((_ prev: PebbleVisibilitySnapshot, _ next: PebbleVisibilitySnapshot) -> Void)?
    @ObservationIgnored private let isRegressionMode: Bool
    @ObservationIgnored private weak var window: NSWindow?
    @ObservationIgnored private var closingWindowID: ObjectIdentifier?
    @ObservationIgnored private var appObservers: [NSObjectProtocol] = []
    @ObservationIgnored private var distributedObservers: [NSObjectProtocol] = []
    @ObservationIgnored private var workspaceObservers: [NSObjectProtocol] = []
    @ObservationIgnored private var windowObservers: [NSObjectProtocol] = []
    @ObservationIgnored private var hasOpenWindow: Bool
    @ObservationIgnored private var screenLocked: Bool = false
    @ObservationIgnored private var displayAsleep: Bool = false
    @ObservationIgnored private var revealGraceUntil: CFAbsoluteTime = 0

    init(isRegressionMode: Bool = false) {
        self.isRegressionMode = isRegressionMode
        let windowless = !isRegressionMode && MacLaunchAtLoginManager.shared.isWindowlessSession
        let active = NSApp?.isActive ?? true
        self.hasOpenWindow = !windowless
        self.isAppActive = active
        self.snapshot = PebbleVisibilityPolicy.resolve(
            isWindowlessSession: windowless,
            hasVisibleWindow: !windowless,
            isMiniaturized: false,
            isOccluded: false,
            isAppHidden: NSApp?.isHidden ?? false,
            isAppActive: active,
            isRegressionMode: isRegressionMode
        )
        installAppObservers()
    }

    deinit {
        for obs in appObservers { NotificationCenter.default.removeObserver(obs) }
        for obs in distributedObservers { DistributedNotificationCenter.default().removeObserver(obs) }
        for obs in workspaceObservers { NSWorkspace.shared.notificationCenter.removeObserver(obs) }
        for obs in windowObservers { NotificationCenter.default.removeObserver(obs) }
    }

    func attachWindow(_ nextWindow: NSWindow) {
        let nextID = ObjectIdentifier(nextWindow)
        if window === nextWindow {
            if closingWindowID != nextID {
                recompute()
            }
            return
        }
        removeWindowObservers()
        window = nextWindow
        if closingWindowID != nextID {
            closingWindowID = nil
            let windowless = !isRegressionMode && MacLaunchAtLoginManager.shared.isWindowlessSession
            if !windowless && nextWindow.isVisible {
                hasOpenWindow = true
            }
        }
        let nc = NotificationCenter.default
        let names: [Notification.Name] = [
            NSWindow.willCloseNotification,
            NSWindow.didMiniaturizeNotification,
            NSWindow.didDeminiaturizeNotification,
            NSWindow.didChangeOcclusionStateNotification,
            NSWindow.didBecomeKeyNotification,
            NSWindow.didBecomeMainNotification
        ]
        for name in names {
            let token = nc.addObserver(forName: name, object: nextWindow, queue: .main) { [weak self] note in
                MainActor.assumeIsolated {
                    guard let self else { return }
                    let winID = ObjectIdentifier(nextWindow)
                    if note.name == NSWindow.willCloseNotification {
                        self.closingWindowID = winID
                        self.revealGraceUntil = 0
                        self.hasOpenWindow = false
                    } else if note.name == NSWindow.didBecomeKeyNotification
                                || note.name == NSWindow.didBecomeMainNotification
                                || note.name == NSWindow.didDeminiaturizeNotification {
                        if self.closingWindowID == winID {
                            self.closingWindowID = nil
                        }
                        if self.isRegressionMode || !MacLaunchAtLoginManager.shared.isWindowlessSession {
                            self.hasOpenWindow = true
                        }
                    } else if note.name == NSWindow.didChangeOcclusionStateNotification {
                        if self.closingWindowID == winID { return }
                    }
                    self.recompute()
                }
            }
            windowObservers.append(token)
        }
        recompute()
    }

    func markWindowRevealing() {
        closingWindowID = nil
        revealGraceUntil = CFAbsoluteTimeGetCurrent() + 0.6
        hasOpenWindow = true
        recompute()
    }

    func markWindowClosed() {
        removeWindowObservers()
        window = nil
        closingWindowID = nil
        revealGraceUntil = 0
        hasOpenWindow = false
        recompute()
    }

    private func installAppObservers() {
        let nc = NotificationCenter.default
        let names: [Notification.Name] = [
            NSApplication.didBecomeActiveNotification,
            NSApplication.didResignActiveNotification,
            NSApplication.didHideNotification,
            NSApplication.didUnhideNotification,
            .hubMacWindowRevealing
        ]
        for name in names {
            let token = nc.addObserver(forName: name, object: nil, queue: .main) { [weak self] note in
                MainActor.assumeIsolated {
                    guard let self else { return }
                    if note.name == .hubMacWindowRevealing {
                        self.closingWindowID = nil
                        self.revealGraceUntil = CFAbsoluteTimeGetCurrent() + 0.6
                        self.hasOpenWindow = true
                    } else if note.name == NSApplication.didHideNotification {
                        self.revealGraceUntil = 0
                    }
                    self.recompute()
                }
            }
            appObservers.append(token)
        }
        let dnc = DistributedNotificationCenter.default()
        distributedObservers.append(dnc.addObserver(forName: Notification.Name("com.apple.screenIsLocked"), object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.screenLocked = true
                self.recompute()
            }
        })
        distributedObservers.append(dnc.addObserver(forName: Notification.Name("com.apple.screenIsUnlocked"), object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.screenLocked = false
                self.recompute()
            }
        })
        let wnc = NSWorkspace.shared.notificationCenter
        workspaceObservers.append(wnc.addObserver(forName: NSWorkspace.screensDidSleepNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.displayAsleep = true
                self.recompute()
            }
        })
        workspaceObservers.append(wnc.addObserver(forName: NSWorkspace.screensDidWakeNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.displayAsleep = false
                self.recompute()
            }
        })
    }

    private func removeWindowObservers() {
        for obs in windowObservers { NotificationCenter.default.removeObserver(obs) }
        windowObservers.removeAll()
    }

    func recompute() {
        let windowless = !isRegressionMode && MacLaunchAtLoginManager.shared.isWindowlessSession
        if windowless {
            hasOpenWindow = false
        }
        let inRevealGrace = CFAbsoluteTimeGetCurrent() < revealGraceUntil
        let isMini = window?.isMiniaturized ?? false
        let rawOccluded: Bool = {
            guard let w = window else { return false }
            return !w.occlusionState.contains(.visible)
        }()
        let screenUnavailable = screenLocked || displayAsleep
        let effectiveOccluded = (inRevealGrace ? false : rawOccluded) || screenUnavailable
        if !rawOccluded && !isMini && hasOpenWindow {
            revealGraceUntil = 0
        }
        let active = (NSApp?.isActive ?? true) && !screenUnavailable
        if isAppActive != active { isAppActive = active }
        let next = PebbleVisibilityPolicy.resolve(
            isWindowlessSession: windowless,
            hasVisibleWindow: hasOpenWindow,
            isMiniaturized: isMini,
            isOccluded: effectiveOccluded,
            isAppHidden: NSApp?.isHidden ?? false,
            isAppActive: active,
            isRegressionMode: isRegressionMode
        )
        let prev = snapshot
        if next != prev {
            snapshot = next
            onVisibilityTransition?(prev, next)
        }
    }
}
final class MacWindowVisibilityAttachNSView: NSView {
    let monitor: MacWindowVisibilityMonitor
    private weak var lastAttachedWindow: NSWindow?
    init(monitor: MacWindowVisibilityMonitor) {
        self.monitor = monitor
        super.init(frame: .zero)
    }
    @available(*, unavailable)
    required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }
    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        attachCurrentWindowIfNeeded()
    }
    func attachCurrentWindowIfNeeded() {
        guard let win = window else {
            lastAttachedWindow = nil
            return
        }
        guard lastAttachedWindow !== win else { return }
        lastAttachedWindow = win
        let monitor = self.monitor
        DispatchQueue.main.async { [weak self, weak win] in
            MainActor.assumeIsolated {
                guard let self, let win, self.window === win else { return }
                monitor.attachWindow(win)
            }
        }
    }
}
struct MacWindowVisibilityAttachView: NSViewRepresentable {
    let monitor: MacWindowVisibilityMonitor
    func makeNSView(context: Context) -> MacWindowVisibilityAttachNSView { MacWindowVisibilityAttachNSView(monitor: monitor) }
    func updateNSView(_ nsView: MacWindowVisibilityAttachNSView, context: Context) {
        nsView.attachCurrentWindowIfNeeded()
    }
}
private final class MacEscapeKeyMonitorView: NSView {
    var active: Bool = false { didSet { updateMonitor() } }
    var onEscape: (() -> Void)?
    private var monitor: Any?
    deinit { removeMonitor() }
    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        updateMonitor()
    }
    private func removeMonitor() {
        if let monitor {
            NSEvent.removeMonitor(monitor)
            self.monitor = nil
        }
    }
    private func updateMonitor() {
        guard active, window != nil else {
            removeMonitor()
            return
        }
        guard monitor == nil else { return }
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
            MainActor.assumeIsolated {
                guard let self, self.active, event.keyCode == 53 else { return event }
                let mods = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
                guard mods.isEmpty else { return event }
                guard let win = self.window,
                      win.isKeyWindow,
                      NSApp.modalWindow == nil,
                      win.attachedSheet == nil,
                      !win.isSheet,
                      !(win is NSPanel) else { return event }
                if let children = win.childWindows, children.contains(where: { $0.isVisible }) { return event }
                if let fr = win.firstResponder, fr is NSText || fr is NSTextView { return event }
                DispatchQueue.main.async { [weak self] in self?.onEscape?() }
                return nil
            }
        }
    }
}
private struct MacEscapeKeyBridge: NSViewRepresentable {
    var active: Bool
    var onEscape: () -> Void
    func makeNSView(context: Context) -> MacEscapeKeyMonitorView {
        let v = MacEscapeKeyMonitorView()
        v.onEscape = onEscape
        v.active = active
        return v
    }
    func updateNSView(_ nsView: MacEscapeKeyMonitorView, context: Context) {
        nsView.onEscape = onEscape
        nsView.active = active
    }
}
#else
private struct IOSWindowVisibilityModifier: ViewModifier {
    @Environment(\.scenePhase) private var scenePhase
    @State private var desktopKeepalive = true
    @State private var bgGraceTask: Task<Void, Never>?
    @State private var bgTaskId: UIBackgroundTaskIdentifier = .invalid
    func body(content: Content) -> some View {
        let visible = scenePhase != .background
        let bgPaused = (scenePhase == .background) && desktopKeepalive
        content
            .environment(\.hubWindowVisible, visible)
            .environment(\.hubAppActive, scenePhase == .active)
            .environment(\.hubDesktopKeepalive, desktopKeepalive)
            .environment(\.hubDesktopBackgroundPaused, bgPaused)
            .environment(\.pebbleStageAnimationsActive, scenePhase == .active && PebbleEnergyBudget.shared.allowsPrimaryAnimation)
            .environment(\.pebbleStageAnimationInterval, PebbleEnergyBudget.shared.animationInterval)
            .onChange(of: scenePhase) { _, next in
                handleScenePhaseChange(next)
            }
            .onDisappear {
                endBackgroundKeepalive(keepAlive: false)
            }
    }
    private func handleScenePhaseChange(_ next: ScenePhase) {
        if next == .background {
            guard bgGraceTask == nil else { return }
            desktopKeepalive = true
            endBackgroundTaskOnly()
            bgTaskId = UIApplication.shared.beginBackgroundTask(withName: "PebbleDesktopKeepalive") {
                Task { @MainActor in
                    endBackgroundKeepalive(keepAlive: false)
                }
            }
            let graceNs = UInt64(DesktopSessionTiming.backgroundKeepaliveGraceSec * 1_000_000_000)
            bgGraceTask = Task { @MainActor in
                try? await Task.sleep(nanoseconds: graceNs)
                guard !Task.isCancelled else { return }
                endBackgroundKeepalive(keepAlive: false)
            }
        } else {
            endBackgroundKeepalive(keepAlive: true)
        }
    }
    private func endBackgroundTaskOnly() {
        if bgTaskId != .invalid {
            let id = bgTaskId
            bgTaskId = .invalid
            UIApplication.shared.endBackgroundTask(id)
        }
    }
    private func endBackgroundKeepalive(keepAlive: Bool) {
        bgGraceTask?.cancel()
        bgGraceTask = nil
        endBackgroundTaskOnly()
        if desktopKeepalive != keepAlive { desktopKeepalive = keepAlive }
    }
}
#endif
extension ToolbarItemPlacement {
    static var hubLeading: ToolbarItemPlacement {
        #if os(iOS)
        return .topBarLeading
        #else
        return .navigation
        #endif
    }
    static var hubTrailing: ToolbarItemPlacement {
        #if os(iOS)
        return .topBarTrailing
        #else
        return .primaryAction
        #endif
    }
    static var hubSidebarLeading: ToolbarItemPlacement {
        #if os(iOS)
        return .topBarLeading
        #else
        return .automatic
        #endif
    }
    static var hubSidebarTrailing: ToolbarItemPlacement {
        #if os(iOS)
        return .topBarTrailing
        #else
        return .automatic
        #endif
    }
    static var hubChatTitle: ToolbarItemPlacement {
        #if os(iOS)
        return .topBarLeading
        #else
        return .principal
        #endif
    }
    static var hubStageTabs: ToolbarItemPlacement {
        #if os(iOS)
        return .topBarLeading
        #else
        return .navigation
        #endif
    }
}
struct HubLeadingToolbarSpacer: ToolbarContent {
    var body: some ToolbarContent {
        #if os(iOS)
        if #available(iOS 26.0, *) { ToolbarSpacer(.fixed, placement: .topBarLeading) }
        #elseif os(macOS)
        if #available(macOS 26.0, *) { ToolbarSpacer(.fixed, placement: .navigation) }
        #endif
    }
}
struct HubSidebarStageToolbar<Back: View, Switcher: View, Toggle: View>: ToolbarContent {
    var visible: Bool; var hasSwitcher: Bool
    @ViewBuilder var back: () -> Back
    @ViewBuilder var switcher: () -> Switcher
    @ViewBuilder var toggle: () -> Toggle
    var body: some ToolbarContent {
        if visible {
            #if os(iOS)
            ToolbarItem(placement: .topBarLeading) { back() }
            if hasSwitcher {
                if #available(iOS 26.0, *) { ToolbarSpacer(.fixed, placement: .topBarLeading) }
                ToolbarItem(placement: .topBarLeading) { switcher() }
            }
            ToolbarItem(placement: .topBarTrailing) { toggle() }
            #elseif os(macOS)
            ToolbarItem(placement: .automatic) { back() }
            if hasSwitcher {
                if #available(macOS 26.0, *) { ToolbarSpacer(.fixed, placement: .automatic) }
                ToolbarItem(placement: .automatic) { switcher() }
            }
            if #available(macOS 26.0, *) { ToolbarSpacer(.flexible, placement: .automatic) }
            ToolbarItem(placement: .automatic) { toggle() }
            #endif
        }
    }
}
struct HubSplitLeadingToolbar<First: View, Second: View, Third: View>: ToolbarContent {
    var capsuleSlot: Int = 2
    @ViewBuilder var first: () -> First
    @ViewBuilder var second: () -> Second
    @ViewBuilder var third: () -> Third
    init(capsuleSlot: Int = 2, @ViewBuilder first: @escaping () -> First, @ViewBuilder second: @escaping () -> Second, @ViewBuilder third: @escaping () -> Third) { self.capsuleSlot = capsuleSlot; self.first = first; self.second = second; self.third = third }
    init(@ViewBuilder first: @escaping () -> First, @ViewBuilder second: @escaping () -> Second) where Third == EmptyView {
        self.capsuleSlot = 0; self.first = first; self.second = second; self.third = { EmptyView() }
    }
    var body: some ToolbarContent {
        #if os(iOS)
        ToolbarItem(placement: .topBarLeading) { first() }
        if #available(iOS 26.0, *) { ToolbarSpacer(.fixed, placement: .topBarLeading) }
        ToolbarItem(placement: .topBarLeading) { second() }
        if Third.self != EmptyView.self {
            if #available(iOS 26.0, *) { ToolbarSpacer(.fixed, placement: .topBarLeading) }
            ToolbarItem(placement: .topBarLeading) { third() }
        }
        #elseif os(macOS)
        ToolbarItem(placement: .navigation) { first() }
        if #available(macOS 26.0, *) { ToolbarSpacer(.fixed, placement: .navigation) }
        ToolbarItem(placement: .navigation) { second() }
        if Third.self != EmptyView.self {
            if #available(macOS 26.0, *) { ToolbarSpacer(.fixed, placement: .navigation) }
            ToolbarItem(placement: .navigation) { third() }
        }
        #endif
    }
}
extension ToolbarContent {
    @ToolbarContentBuilder
    func hubSharedBackgroundHidden() -> some ToolbarContent {
        #if os(iOS)
        if #available(iOS 26.0, *) { self.sharedBackgroundVisibility(.hidden) } else { self }
        #elseif os(macOS)
        if #available(macOS 26.0, *) { self.sharedBackgroundVisibility(.hidden) } else { self }
        #else
        self
        #endif
    }
}
struct HubToolbarImageMenu<MenuContent: View>: View {
    let title: String; let image: PlatformImage?; let fallbackSystemImage: String; let helpText: String
    @ViewBuilder var content: () -> MenuContent
    var body: some View {
        #if os(macOS)
        Menu { content() } label: {
            Label { Text(title) } icon: {
                if let image { Image(platform: image).renderingMode(.original) } else { Image(systemName: fallbackSystemImage) }
            }.labelStyle(.iconOnly)
        }.menuIndicator(.visible).help("\(helpText): \(title)").accessibilityLabel(helpText).accessibilityValue(title)
        #else
        Menu { content() } label: {
            HStack(spacing: 3) {
                if let image { Image(platform: image).renderingMode(.original) } else { Image(systemName: fallbackSystemImage) }
                Image(systemName: "chevron.down").font(AppFont.font(.caption, weight: .semibold)).dynamicTypeSize(...DynamicTypeSize.large).foregroundStyle(.secondary)
            }
        }.accessibilityLabel(helpText).accessibilityValue(title)
        #endif
    }
}
private struct HubMaxWidthHuggingLayout: Layout {
    var maxWidth: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        guard let child = subviews.first else { return .zero }
        let limit = max(0, maxWidth)
        let proposedW: CGFloat = proposal.width.map { min($0, limit) } ?? limit
        let size = child.sizeThatFits(ProposedViewSize(width: proposedW, height: proposal.height))
        return CGSize(width: min(size.width, limit), height: size.height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard let child = subviews.first else { return }
        let limit = min(bounds.width, max(0, maxWidth))
        child.place(
            at: CGPoint(x: bounds.minX, y: bounds.midY),
            anchor: .leading,
            proposal: ProposedViewSize(width: limit, height: bounds.height)
        )
    }
}
extension View {
    @ViewBuilder func inlineNavTitle() -> some View {
        #if os(iOS)
        self.navigationBarTitleDisplayMode(.inline)
        #else
        self
        #endif
    }
    @ViewBuilder func hubSettingsNavTitleDisplayMode(compact: Bool) -> some View {
        #if os(iOS)
        self.navigationBarTitleDisplayMode(compact ? .large : .inline)
        #else
        self
        #endif
    }
    @ViewBuilder func hubCompactSearchable(enabled: Bool, text: Binding<String>, prompt: String) -> some View {
        #if os(iOS)
        if enabled {
            self.searchable(text: text, placement: .navigationBarDrawer(displayMode: .automatic), prompt: prompt)
        } else {
            self
        }
        #else
        self
        #endif
    }
    @ViewBuilder func hubHiddenNavBar(_ hidden: Bool) -> some View {
        #if os(iOS)
        self.toolbar(hidden ? .hidden : .automatic, for: .navigationBar)
        #else
        self
        #endif
    }
    @ViewBuilder func hubChatTopScrollEdge(fadeColor: Color? = nil) -> some View {
        #if os(iOS) || os(macOS)
        if #available(iOS 26.0, macOS 26.0, *) { self.scrollEdgeEffectStyle(.soft, for: .top) } else {
            #if os(macOS)
            if let fadeColor { self.modifier(MacTopScrollFadeModifier(fadeColor: fadeColor)) } else { self }
            #else
            self
            #endif
        }
        #else
        self
        #endif
    }
    @ViewBuilder func hubNavPrincipalPill(interactive: Bool = true) -> some View {
        #if os(iOS)
        if #available(iOS 26.0, *) {
            if interactive {
                self
                    .padding(.horizontal, 12).padding(.vertical, 8).frame(minHeight: 44).glassEffect(.regular.interactive(), in: Capsule())
            } else {
                self
                    .padding(.horizontal, 12).padding(.vertical, 8).frame(minHeight: 44).glassEffect(.regular, in: Capsule())
            }
        } else {
            self
                .padding(.horizontal, 6).frame(minHeight: 44)
        }
        #else
        self
            .padding(.horizontal, 6).fixedSize(horizontal: true, vertical: false)
        #endif
    }
    @ViewBuilder func hubNavLeadingTitleCap(maxWidth: CGFloat?) -> some View {
        #if os(iOS)
        if let maxWidth, maxWidth.isFinite, maxWidth > 0 {
            HubMaxWidthHuggingLayout(maxWidth: maxWidth) {
                self
            }
        } else {
            self
        }
        #else
        self
        #endif
    }
    @ViewBuilder func noAutocap() -> some View {
        #if os(iOS)
        self.textInputAutocapitalization(.never)
        #else
        self
        #endif
    }
    @ViewBuilder func numberPadKeyboard() -> some View {
        #if os(iOS)
        self.keyboardType(.numberPad)
        #else
        self
        #endif
    }
    @ViewBuilder func urlKeyboard() -> some View {
        #if os(iOS)
        self.keyboardType(.URL).textContentType(.URL)
        #else
        self
        #endif
    }
    func hubTouchTarget(minWidth: CGFloat? = nil, minHeight: CGFloat? = nil, alignment: Alignment = .center) -> some View {
        self
            .frame(minWidth: minWidth ?? platformMinHitTarget, minHeight: minHeight ?? platformMinHitTarget, alignment: alignment).contentShape(Rectangle())
    }
    func hubCompactPillHitTarget() -> some View {
        self
            .frame(minHeight: platformMinHitTarget).contentShape(Rectangle())
    }
    @ViewBuilder func hubKeyboardDoneToolbar() -> some View {
        #if os(iOS)
        self.toolbar {
            ToolbarItemGroup(placement: .keyboard) {
                Spacer()
                Button(L.t("done")) { hubDismissKeyboard() }
            }
        }
        #else
        self
        #endif
    }
    @ViewBuilder func hubCompactMediumDetents(_ compact: Bool) -> some View {
        if compact { self.presentationDetents([.medium, .large]) } else { self }
    }
    @ViewBuilder func hubCompactFitDetents(
        _ compact: Bool,
        height: CGFloat,
        selection: Binding<PresentationDetent>? = nil,
        allowLarge: Bool = true
    ) -> some View {
        if compact {
            let clamped = max(96, height)
            let detents: Set<PresentationDetent> = allowLarge ? [.height(clamped), .large] : [.height(clamped)]
            if let selection {
                self.presentationDetents(detents, selection: selection)
            } else {
                self.presentationDetents(detents)
            }
        } else {
            #if os(iOS)
            if #available(iOS 18.0, *) {
                self.presentationSizing(.fitted)
            } else {
                self
            }
            #else
            self
            #endif
        }
    }
    @ViewBuilder func hubListSectionSpacing(_ spacing: CGFloat) -> some View {
        #if os(iOS)
        self.listSectionSpacing(spacing)
        #else
        self
        #endif
    }
    @ViewBuilder func glassRowContainer(spacing: CGFloat = 10) -> some View {
        #if os(iOS)
        if #available(iOS 26.0, *) {
            GlassEffectContainer(spacing: spacing) { self }
        } else { self }
        #else
        self
        #endif
    }
    @ViewBuilder func hubStageFloatingBarBackground(fallbackFill: Color) -> some View {
        #if os(iOS)
        if #available(iOS 26.0, *) { self.glassEffect(.regular.interactive(), in: Capsule()) } else { self.background(fallbackFill, in: Capsule()) }
        #else
        self.background(fallbackFill, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
        #endif
    }
    @ViewBuilder func hubStageFloatingCircleBackground(fallbackFill: Color) -> some View {
        #if os(iOS)
        if #available(iOS 26.0, *) { self.glassEffect(.regular.interactive(), in: Circle()) } else { self.background(fallbackFill, in: Circle()) }
        #else
        self.background(fallbackFill, in: Circle())
        #endif
    }
    @ViewBuilder func macSeamlessWindowToolbar() -> some View {
        #if os(macOS)
        modifier(MacSeamlessWindowToolbarModifier())
        #else
        self
        #endif
    }
    @ViewBuilder func macRestoreWindowToolbar() -> some View {
        #if os(macOS)
        self.toolbar(.visible, for: .windowToolbar)
        #else
        self
        #endif
    }
    @ViewBuilder func hubBorderlessMenu() -> some View {
        #if os(macOS)
        self.menuStyle(.borderlessButton)
        #else
        self.buttonStyle(.borderless)
        #endif
    }
    @ViewBuilder func hubSheetFrame(width: CGFloat, height: CGFloat) -> some View {
        #if os(macOS)
        self.frame(minWidth: min(width, 360), idealWidth: width, maxWidth: width, minHeight: min(height, 360), idealHeight: height, maxHeight: height)
        #else
        self
        #endif
    }
    @ViewBuilder func hubHoverEffect() -> some View {
        #if os(iOS)
        self.hoverEffect(.highlight)
        #else
        self
        #endif
    }
    @ViewBuilder func hubDropAttachments(isTargeted: Binding<Bool>? = nil, onDrop: @escaping ([URL]) -> Void) -> some View {
        self.onDrop(
            of: [.fileURL, .image, .item],
            delegate: HubExternalAttachmentDropDelegate(isTargeted: isTargeted, onDrop: onDrop)
        )
    }
    @ViewBuilder func hubComposerImageShortcuts(
        selectedAttachmentId: String?,
        validImageAttachmentIds: [String],
        hasModalOverlay: @escaping () -> Bool,
        onCopy: @escaping (String) -> Void,
        onCut: @escaping (String) -> Void,
        onClearSelection: @escaping () -> Void
    ) -> some View {
        #if os(macOS)
        self.background(
            MacComposerImageShortcutBridge(
                selectedAttachmentId: selectedAttachmentId,
                validImageAttachmentIds: validImageAttachmentIds,
                hasModalOverlay: hasModalOverlay,
                onCopy: onCopy,
                onCut: onCut,
                onClearSelection: onClearSelection
            ).allowsHitTesting(false)
        )
        #else
        self
        #endif
    }
    @ViewBuilder func hubTrackCommandModifier(_ isHeld: Binding<Bool>) -> some View {
        #if os(macOS)
        self.modifier(MacCommandModifierTracker(isHeld: isHeld))
        #else
        self
        #endif
    }
    @ViewBuilder func hubClearInitialFocus() -> some View {
        #if os(macOS)
        self.background(MacClearInitialFocusBridge())
        #else
        self
        #endif
    }
    @ViewBuilder func hubTrackWindowVisibility() -> some View {
        #if os(macOS)
        modifier(MacWindowVisibilityModifier())
        #else
        modifier(IOSWindowVisibilityModifier())
        #endif
    }
    @ViewBuilder func hubOnMacEscape(active: Bool, action: @escaping () -> Void) -> some View {
        #if os(macOS)
        self.background(MacEscapeKeyBridge(active: active, onEscape: action))
        #else
        self
        #endif
    }
    @ViewBuilder func hubCompactHorizontalSizeClassOverride(_ compact: Bool, fallback: UserInterfaceSizeClass?) -> some View {
        #if os(iOS)
        self.environment(\.horizontalSizeClass, compact ? .compact : fallback)
        #else
        self
        #endif
    }
    @ViewBuilder func hubDesktopChromeHidden(_ hidden: Bool, hideNavBar: Bool = false, hideWindowToolbar: Bool = false) -> some View {
        #if os(macOS)
        self.toolbar((hidden || hideWindowToolbar) ? .hidden : .visible, for: .windowToolbar)
        #elseif os(iOS)
        if #available(iOS 18.0, *) {
            self
                .toolbarVisibility((hidden || hideNavBar) ? .hidden : .visible, for: .navigationBar)
                .statusBarHidden(hidden)
                .persistentSystemOverlays(hidden ? .hidden : .automatic)
        } else {
            self
                .toolbar((hidden || hideNavBar) ? .hidden : .visible, for: .navigationBar)
                .statusBarHidden(hidden)
                .persistentSystemOverlays(hidden ? .hidden : .automatic)
        }
        #else
        self
        #endif
    }
    @ViewBuilder func hubStageFullscreenEdges(_ fullscreen: Bool) -> some View {
        if fullscreen { self.ignoresSafeArea(.container, edges: .all) } else { self }
    }
    @ViewBuilder func hubRemoveSidebarToggle() -> some View {
        #if os(iOS) || os(macOS)
        self.toolbar(removing: .sidebarToggle)
        #else
        self
        #endif
    }
    @ViewBuilder func hubStageNavigationBarBackground(_ color: Color, visible: Bool) -> some View {
        #if os(iOS)
        if #available(iOS 18.0, *) {
            self
                .toolbarBackground(color, for: .navigationBar)
                .toolbarBackgroundVisibility(visible ? .visible : .hidden, for: .navigationBar)
        } else {
            self
                .toolbarBackground(color, for: .navigationBar)
                .toolbarBackground(visible ? .visible : .hidden, for: .navigationBar)
        }
        #else
        self
        #endif
    }
    @ViewBuilder func hubStageToolbarTabFrame(tabCount: Int, maxWidth: CGFloat? = nil, contentWidth: CGFloat = 0) -> some View {
        let cap = max(140, maxWidth ?? 560); let fallback = min(cap, CGFloat(max(tabCount, 1)) * 136 + 52)
        let resolved = contentWidth > 1 ? min(cap, max(contentWidth, 88)) : fallback
        #if os(macOS)
        self.frame(width: resolved, alignment: .leading).clipped().background(MacToolbarItemWidthSync(targetWidth: resolved))
        #else
        self.frame(width: resolved, alignment: .leading).clipped()
        #endif
    }
    @ViewBuilder func hubBindWindowFullscreen(controller: PlatformWindowFullscreenController, onSystemChange: @escaping (Bool) -> Void) -> some View {
        #if os(macOS)
        self.background(MacWindowFullscreenBridge(controller: controller, onSystemChange: onSystemChange))
        #else
        self
        #endif
    }
    @ViewBuilder func hubDesktopWindowFit(enabled: Bool = true, hostKey: String = "local", videoWidth: Int, videoHeight: Int, preserveToolbar: Bool = false) -> some View {
        #if os(macOS)
        self.background {
            if enabled {
                MacDesktopWindowFitBridge(hostKey: hostKey, videoWidth: videoWidth, videoHeight: videoHeight, preserveToolbar: preserveToolbar)
                    .frame(width: 0, height: 0)
            }
        }
        #else
        self
        #endif
    }
}
func platformRemoteSpaceTooltip(_ label: String, shortcut: String) -> String {
    #if os(macOS)
    return "\(label) (\(shortcut))"
    #else
    return label
    #endif
}
var platformPrefersDedicatedDesktopWindow: Bool {
    #if os(macOS)
    return true
    #else
    return false
    #endif
}
var platformSupportsDisplayFullscreen: Bool {
    #if os(macOS)
    return true
    #else
    return false
    #endif
}
@MainActor @Observable
final class PlatformWindowFullscreenController {
    private(set) var isSystemFullscreen: Bool = false
    @ObservationIgnored fileprivate var onApply: ((Bool) -> Void)?
    @ObservationIgnored fileprivate var readWindowFullscreen: (() -> Bool)?
    var currentWindowFullscreen: Bool {
        let tracked = isSystemFullscreen
        return readWindowFullscreen?() ?? tracked
    }
    func setSystemFullscreen(_ active: Bool) { onApply?(active) }
    func syncFromWindow(_ active: Bool) {
        if isSystemFullscreen != active { isSystemFullscreen = active }
    }
}
#if os(macOS)
final class MacWindowFullscreenObserverView: NSView {
    weak var controller: PlatformWindowFullscreenController? {
        didSet {
            guard controller !== oldValue else { return }
            bindController()
        }
    }
    var onSystemChange: ((Bool) -> Void)?
    private weak var observedWindow: NSWindow?
    private var tokens: [NSObjectProtocol] = []; private var isTransitioning = false; private var isEnteringFullScreen = false
    private var desiredFullScreen: Bool?; private var transitionFallbackWork: DispatchWorkItem?
    deinit {
        transitionFallbackWork?.cancel()
        removeObservers()
    }
    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        bindWindow(window)
        bindController()
        DispatchQueue.main.async { [weak self] in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.controller?.syncFromWindow(self.isWindowFullScreen)
                self.reconcileDesiredIfNeeded()
            }
        }
    }
    private var isWindowFullScreen: Bool {
        guard let win = window else { return false }; return win.styleMask.contains(.fullScreen)
    }
    private var effectiveWindowFullScreen: Bool {
        if isTransitioning { return isEnteringFullScreen }
        return isWindowFullScreen
    }
    private func bindController() {
        guard let controller else { return }
        controller.onApply = { [weak self] want in self?.applyDesiredFullScreen(want) }
        controller.readWindowFullscreen = { [weak self] in self?.effectiveWindowFullScreen ?? false }
        DispatchQueue.main.async { [weak self, weak controller] in
            MainActor.assumeIsolated {
                guard let self, let controller, self.controller === controller else { return }
                controller.syncFromWindow(self.isWindowFullScreen)
            }
        }
    }
    private func removeObservers() {
        let nc = NotificationCenter.default
        for t in tokens { nc.removeObserver(t) }
        tokens.removeAll()
        observedWindow = nil
    }
    private func scheduleTransitionFallback() {
        transitionFallbackWork?.cancel()
        let item = DispatchWorkItem { [weak self] in
            MainActor.assumeIsolated {
                guard let self, self.isTransitioning else { return }; self.isTransitioning = false; self.isEnteringFullScreen = false; self.desiredFullScreen = nil; let active = self.isWindowFullScreen
                self.controller?.syncFromWindow(active)
                self.onSystemChange?(active)
            }
        }
        transitionFallbackWork = item; DispatchQueue.main.asyncAfter(deadline: .now() + 1.5, execute: item)
    }
    private func bindWindow(_ win: NSWindow?) {
        guard win !== observedWindow || tokens.isEmpty else { return }
        removeObservers()
        observedWindow = win; guard let win else { return }; let nc = NotificationCenter.default
        tokens.append(nc.addObserver(forName: NSWindow.willEnterFullScreenNotification, object: win, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.isTransitioning = true
                self.isEnteringFullScreen = true
                self.scheduleTransitionFallback()
            }
        })
        tokens.append(nc.addObserver(forName: NSWindow.didEnterFullScreenNotification, object: win, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.transitionFallbackWork?.cancel()
                self.transitionFallbackWork = nil
                self.isTransitioning = false
                self.isEnteringFullScreen = false
                self.controller?.syncFromWindow(true)
                self.onSystemChange?(true)
                self.reconcileDesiredIfNeeded()
            }
        })
        tokens.append(nc.addObserver(forName: NSWindow.willExitFullScreenNotification, object: win, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.isTransitioning = true
                self.isEnteringFullScreen = false
                self.scheduleTransitionFallback()
            }
        })
        tokens.append(nc.addObserver(forName: NSWindow.didExitFullScreenNotification, object: win, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated {
                guard let self else { return }
                self.transitionFallbackWork?.cancel()
                self.transitionFallbackWork = nil
                self.isTransitioning = false
                self.isEnteringFullScreen = false
                self.controller?.syncFromWindow(false)
                self.onSystemChange?(false)
                self.reconcileDesiredIfNeeded()
            }
        })
    }
    private func applyDesiredFullScreen(_ want: Bool) {
        desiredFullScreen = want
        reconcileDesiredIfNeeded()
    }
    private func reconcileDesiredIfNeeded() {
        guard let want = desiredFullScreen, let win = window else { return }
        if isTransitioning { return }
        let current = win.styleMask.contains(.fullScreen)
        if current == want {
            desiredFullScreen = nil
            controller?.syncFromWindow(current)
            return
        }
        desiredFullScreen = nil; isTransitioning = true; isEnteringFullScreen = want
        scheduleTransitionFallback()
        if want && !win.collectionBehavior.contains(.fullScreenPrimary) && !win.collectionBehavior.contains(.fullScreenAuxiliary) { win.collectionBehavior.insert(.fullScreenPrimary) }
        win.toggleFullScreen(nil)
    }
}
struct MacWindowFullscreenBridge: NSViewRepresentable {
    var controller: PlatformWindowFullscreenController
    var onSystemChange: (Bool) -> Void
    func makeNSView(context: Context) -> MacWindowFullscreenObserverView {
        let view = MacWindowFullscreenObserverView()
        view.controller = controller
        view.onSystemChange = onSystemChange
        return view
    }
    func updateNSView(_ nsView: MacWindowFullscreenObserverView, context: Context) {
        applyUpdate(to: nsView)
    }
    func applyUpdate(to nsView: MacWindowFullscreenObserverView) {
        if nsView.controller !== controller {
            nsView.controller = controller
        }
        nsView.onSystemChange = onSystemChange
    }
}
#endif
// MARK: - Remote Desktop Standalone Window Sizing & Persistence (1:1 Default + Manual Resize Memory)
enum DesktopWindowSizing {
    static let defaultMaxFraction: CGFloat = 0.92
    static let defaultMinShortSide: CGFloat = 320
    static let minAspectRatio: CGFloat = 0.25
    static let maxAspectRatio: CGFloat = 6.0
    static let fallbackSize = CGSize(width: 1280, height: 720)
    static func normalizeHostKey(_ rawKey: String) -> String {
        let trimmed = rawKey.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return trimmed.isEmpty ? "local" : trimmed
    }
    static func defaultsKey(prefix: String, hostKey: String) -> String {
        "\(prefix).\(normalizeHostKey(hostKey))"
    }
    static func validAspectRatio(videoWidth: Int, videoHeight: Int) -> CGFloat? {
        guard videoWidth > 0, videoHeight > 0 else { return nil }
        let ratio = CGFloat(videoWidth) / CGFloat(videoHeight)
        guard ratio.isFinite, ratio >= minAspectRatio, ratio <= maxAspectRatio else { return nil }
        return ratio
    }
    static func maxBounds(for visibleFrame: CGRect, maxFraction: CGFloat = defaultMaxFraction) -> CGSize {
        let fraction = min(max(maxFraction, 0.25), 1.0)
        let maxW = max(320, floor(max(visibleFrame.width, 320) * fraction))
        let maxH = max(240, floor(max(visibleFrame.height, 240) * fraction))
        return CGSize(width: maxW, height: maxH)
    }
    static func aspectClampedMinSize(
        videoWidth: Int,
        videoHeight: Int,
        visibleFrame: CGRect,
        maxFraction: CGFloat = defaultMaxFraction,
        minShortSide: CGFloat = defaultMinShortSide
    ) -> CGSize {
        let bounds = maxBounds(for: visibleFrame, maxFraction: maxFraction)
        guard let aspect = validAspectRatio(videoWidth: videoWidth, videoHeight: videoHeight) else {
            return CGSize(width: min(420, bounds.width), height: min(280, bounds.height))
        }
        if aspect >= 1.0 {
            let minH = min(minShortSide, bounds.height)
            let minW = min(round(minH * aspect), bounds.width)
            return CGSize(width: minW, height: minH)
        } else {
            let minW = min(minShortSide, bounds.width)
            let minH = min(round(minW / aspect), bounds.height)
            return CGSize(width: minW, height: minH)
        }
    }
    /// Computes the initial 1:1 logical proportion of the remote desktop frame,
    /// proportionally clamped to fit inside `visibleFrame * maxFraction` without clipping.
    static func initialOneToOneSize(
        videoWidth: Int,
        videoHeight: Int,
        visibleFrame: CGRect,
        maxFraction: CGFloat = defaultMaxFraction,
        minShortSide: CGFloat = defaultMinShortSide
    ) -> CGSize {
        let bounds = maxBounds(for: visibleFrame, maxFraction: maxFraction)
        guard let aspect = validAspectRatio(videoWidth: videoWidth, videoHeight: videoHeight) else {
            return clampedSavedSize(fallbackSize, visibleFrame: visibleFrame, maxFraction: maxFraction, minShortSide: minShortSide)
        }
        let minSize = aspectClampedMinSize(
            videoWidth: videoWidth,
            videoHeight: videoHeight,
            visibleFrame: visibleFrame,
            maxFraction: maxFraction,
            minShortSide: minShortSide
        )
        var targetW = CGFloat(videoWidth)
        var targetH = CGFloat(videoHeight)
        if targetW > bounds.width {
            let scale = bounds.width / targetW
            targetW = bounds.width
            targetH = targetH * scale
        }
        if targetH > bounds.height {
            let scale = bounds.height / targetH
            targetH = bounds.height
            targetW = targetW * scale
        }
        let clampedW = min(bounds.width, max(minSize.width, round(targetW)))
        let clampedH = min(bounds.height, max(minSize.height, round(clampedW / aspect)))
        return CGSize(width: clampedW, height: clampedH)
    }
    /// Clamps a manually resized saved window size so it always fits inside the current screen's visibleFrame.
    static func clampedSavedSize(
        _ saved: CGSize,
        visibleFrame: CGRect,
        maxFraction: CGFloat = defaultMaxFraction,
        minShortSide: CGFloat = defaultMinShortSide
    ) -> CGSize {
        let bounds = maxBounds(for: visibleFrame, maxFraction: maxFraction)
        var targetW = saved.width
        var targetH = saved.height
        guard targetW.isFinite, targetH.isFinite, targetW > 0, targetH > 0 else {
            return clampedSavedSize(fallbackSize, visibleFrame: visibleFrame, maxFraction: maxFraction, minShortSide: minShortSide)
        }
        let aspect = targetW / targetH
        if targetW > bounds.width {
            targetW = bounds.width
            targetH = targetW / aspect
        }
        if targetH > bounds.height {
            targetH = bounds.height
            targetW = targetH * aspect
        }
        let minW = min(minShortSide, bounds.width)
        let minH = min(min(240, minShortSide), bounds.height)
        return CGSize(
            width: min(bounds.width, max(minW, round(targetW))),
            height: min(bounds.height, max(minH, round(targetH)))
        )
    }
    /// Saved manual resize always takes precedence over the default 1:1 size.
    static func resolveWindowSize(
        savedSize: CGSize?,
        videoWidth: Int,
        videoHeight: Int,
        visibleFrame: CGRect,
        maxFraction: CGFloat = defaultMaxFraction,
        minShortSide: CGFloat = defaultMinShortSide
    ) -> CGSize {
        if let savedSize, savedSize.width.isFinite, savedSize.height.isFinite, savedSize.width > 0, savedSize.height > 0 {
            return clampedSavedSize(savedSize, visibleFrame: visibleFrame, maxFraction: maxFraction, minShortSide: minShortSide)
        }
        return initialOneToOneSize(
            videoWidth: videoWidth,
            videoHeight: videoHeight,
            visibleFrame: visibleFrame,
            maxFraction: maxFraction,
            minShortSide: minShortSide
        )
    }
    static func centeredFrame(size: CGSize, around referenceCenter: CGPoint, visibleFrame: CGRect) -> CGRect {
        let clampedW = min(size.width, max(1, visibleFrame.width))
        let clampedH = min(size.height, max(1, visibleFrame.height))
        var originX = round(referenceCenter.x - clampedW / 2.0)
        var originY = round(referenceCenter.y - clampedH / 2.0)
        originX = min(max(originX, visibleFrame.minX), max(visibleFrame.minX, visibleFrame.maxX - clampedW))
        originY = min(max(originY, visibleFrame.minY), max(visibleFrame.minY, visibleFrame.maxY - clampedH))
        return CGRect(x: originX, y: originY, width: clampedW, height: clampedH)
    }
    /// Computes the outer frame size needed to display `contentSize` cleanly below a window's titlebar.
    static func frameSize(forContentSize contentSize: CGSize, titlebarHeight: CGFloat) -> CGSize {
        let inset = titlebarHeight.isFinite ? max(0, titlebarHeight) : 0
        return CGSize(width: contentSize.width, height: contentSize.height + inset)
    }
    /// Computes the remote content size from an outer frame size by subtracting the titlebar height.
    static func contentSize(forFrameSize frameSize: CGSize, titlebarHeight: CGFloat) -> CGSize {
        let inset = titlebarHeight.isFinite ? max(0, titlebarHeight) : 0
        return CGSize(width: frameSize.width, height: max(1, frameSize.height - inset))
    }
    /// Windowed mode must respect the titlebar safe area so the remote menu bar is never clipped or blurred.
    static func shouldIgnoreSafeArea(isFullScreen: Bool) -> Bool {
        isFullScreen
    }

    #if os(macOS)
    private final class WeakWindowBox {
        weak var window: NSWindow?
        init(_ window: NSWindow) { self.window = window }
    }

    @MainActor
    private static var registeredWindows: [String: WeakWindowBox] = [:]

    /// Clears aspect-ratio locking safely on macOS AppKit windows.
    /// Never assign `window.contentAspectRatio = .zero`: AppKit leaves `resizeIncrements` at `(0, 0)`,
    /// which causes `_NSExitFullScreenTransitionController` to compute a NaN frame and throw
    /// `NSInternalInconsistencyException` (`NSWindow.m:1086`) when exiting full screen.
    @MainActor
    static func clearContentAspectRatio(on window: NSWindow) {
        window.contentResizeIncrements = NSSize(width: 1, height: 1)
    }

    struct WindowFitSnapshot: Equatable {
        let contentMinSize: NSSize
        let titleVisibility: NSWindow.TitleVisibility
        let titlebarAppearsTransparent: Bool
        let hadFullSizeContentView: Bool
    }

    @MainActor
    static func captureWindowFitState(from window: NSWindow) -> WindowFitSnapshot {
        WindowFitSnapshot(
            contentMinSize: window.contentMinSize,
            titleVisibility: window.titleVisibility,
            titlebarAppearsTransparent: window.titlebarAppearsTransparent,
            hadFullSizeContentView: window.styleMask.contains(.fullSizeContentView)
        )
    }

    @MainActor
    static func restoreWindowFitState(_ snapshot: WindowFitSnapshot?, on window: NSWindow, didHideToolbar: Bool = false) {
        clearContentAspectRatio(on: window)
        if !window.styleMask.contains(.fullScreen) {
            if let snapshot {
                if window.titleVisibility != snapshot.titleVisibility {
                    window.titleVisibility = snapshot.titleVisibility
                }
                if window.titlebarAppearsTransparent != snapshot.titlebarAppearsTransparent {
                    window.titlebarAppearsTransparent = snapshot.titlebarAppearsTransparent
                }
                if snapshot.hadFullSizeContentView && !window.styleMask.contains(.fullSizeContentView) {
                    window.styleMask.insert(.fullSizeContentView)
                }
            }
            if didHideToolbar, let toolbar = window.toolbar, !toolbar.isVisible {
                toolbar.isVisible = true
            }
        }
        if let snapshot {
            window.contentMinSize = snapshot.contentMinSize
        }
    }

    /// Applies a 1:1 content aspect ratio lock when positive dimensions are given, or cleanly unlocks resizing.
    @MainActor
    static func applyContentAspectRatio(videoWidth: Int, videoHeight: Int, unlocked: Bool, to window: NSWindow) {
        if !unlocked, videoWidth > 0, videoHeight > 0 {
            window.contentAspectRatio = NSSize(width: CGFloat(videoWidth), height: CGFloat(videoHeight))
        } else {
            clearContentAspectRatio(on: window)
        }
    }

    @MainActor
    static func registerRemoteDesktopWindow(_ window: NSWindow, forHost hostKey: String) {
        let key = normalizeHostKey(hostKey)
        registeredWindows[key] = WeakWindowBox(window)
    }

    @MainActor
    static func unregisterRemoteDesktopWindow(_ window: NSWindow) {
        registeredWindows = registeredWindows.filter { $0.value.window != nil && $0.value.window !== window }
    }

    /// Safely dismisses a standalone remote-desktop window even if it is currently in native macOS Full Screen.
    /// Exits full screen first so AppKit tears down the Full Screen Space cleanly before closing the window.
    @MainActor
    static func dismissRemoteDesktopWindowSafely(hostKey: String, dismiss: @escaping @MainActor () -> Void) {
        let key = normalizeHostKey(hostKey)
        let candidate = registeredWindows[key]?.window
            ?? NSApp?.keyWindow
            ?? NSApp?.mainWindow
        guard let window = candidate, window.styleMask.contains(.fullScreen) else {
            dismiss()
            return
        }
        clearContentAspectRatio(on: window)
        var didFinish = false
        var observer: NSObjectProtocol?
        let finish: @MainActor () -> Void = {
            guard !didFinish else { return }
            didFinish = true
            if let observer {
                NotificationCenter.default.removeObserver(observer)
            }
            observer = nil
            DispatchQueue.main.async {
                dismiss()
            }
        }
        observer = NotificationCenter.default.addObserver(
            forName: NSWindow.didExitFullScreenNotification,
            object: window,
            queue: .main
        ) { _ in
            MainActor.assumeIsolated {
                finish()
            }
        }
        DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) {
            finish()
        }
        window.toggleFullScreen(nil)
    }
    #endif
}
final class DesktopWindowSizeStore {
    private let defaults: UserDefaults
    private let keyPrefix: String
    init(defaults: UserDefaults = .standard, keyPrefix: String) {
        self.defaults = defaults
        self.keyPrefix = keyPrefix
    }
    func savedSize(forHost hostKey: String) -> CGSize? {
        let key = DesktopWindowSizing.defaultsKey(prefix: keyPrefix, hostKey: hostKey)
        guard let dict = defaults.dictionary(forKey: key),
              let w = dict["width"] as? Double,
              let h = dict["height"] as? Double,
              w.isFinite, h.isFinite, w > 0, h > 0 else {
            return nil
        }
        return CGSize(width: w, height: h)
    }
    func saveSize(_ size: CGSize, forHost hostKey: String) {
        guard size.width.isFinite, size.height.isFinite, size.width > 0, size.height > 0 else { return }
        let key = DesktopWindowSizing.defaultsKey(prefix: keyPrefix, hostKey: hostKey)
        defaults.set(["width": Double(round(size.width)), "height": Double(round(size.height))], forKey: key)
    }
    func clearSize(forHost hostKey: String) {
        let key = DesktopWindowSizing.defaultsKey(prefix: keyPrefix, hostKey: hostKey)
        defaults.removeObject(forKey: key)
    }
}
#if os(macOS)
private final class MacDesktopWindowFitView: NSView {
    private static let sizeStore = DesktopWindowSizeStore(keyPrefix: "pebble.desktop.windowSize")
    private weak var managedWindow: NSWindow?
    private var capturedWindowState: DesktopWindowSizing.WindowFitSnapshot?
    private var didHideToolbar = false
    private var preserveToolbar = false
    private var currentHostKey: String = "local"
    private var currentResolution: (Int, Int) = (0, 0)
    private var lastAppliedSignature: String?
    private var tokens: [NSObjectProtocol] = []
    private var isTransitioningFullScreen = false
    private var isApplyingProgrammaticResize = false
    private var hasUserResizedInSession = false
    private var didDetach = false
    deinit {
        removeObservers()
    }
    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        if let window {
            attach(to: window)
            applySizeAsync(force: true)
        } else {
            detachWindowIfNeeded()
        }
    }
    func update(hostKey: String, videoWidth: Int, videoHeight: Int, preserveToolbar: Bool = false) {
        let normalizedHost = DesktopWindowSizing.normalizeHostKey(hostKey)
        let hostChanged = currentHostKey != normalizedHost
        let resolutionChanged = currentResolution.0 != videoWidth || currentResolution.1 != videoHeight
        let toolbarModeChanged = self.preserveToolbar != preserveToolbar
        self.preserveToolbar = preserveToolbar
        if hostChanged {
            currentHostKey = normalizedHost
            hasUserResizedInSession = false
            lastAppliedSignature = nil
        }
        currentResolution = (videoWidth, videoHeight)
        guard let window else { return }
        let needsAttach = managedWindow !== window
        if needsAttach {
            attach(to: window)
        } else if hostChanged {
            DesktopWindowSizing.registerRemoteDesktopWindow(window, forHost: currentHostKey)
        }
        guard needsAttach || hostChanged || resolutionChanged || toolbarModeChanged else { return }
        applySizeAsync(force: needsAttach || hostChanged || toolbarModeChanged)
    }
    private func attach(to window: NSWindow) {
        guard managedWindow !== window else { return }
        detachWindowIfNeeded()
        removeObservers()
        didDetach = false
        isTransitioningFullScreen = false
        isApplyingProgrammaticResize = false
        capturedWindowState = DesktopWindowSizing.captureWindowFitState(from: window)
        didHideToolbar = false
        managedWindow = window
        DesktopWindowSizing.registerRemoteDesktopWindow(window, forHost: currentHostKey)
        let nc = NotificationCenter.default
        tokens.append(nc.addObserver(forName: NSWindow.willEnterFullScreenNotification, object: window, queue: .main) { [weak self] _ in
            guard let self, let win = self.managedWindow else { return }
            self.isTransitioningFullScreen = true
            DesktopWindowSizing.clearContentAspectRatio(on: win)
            win.contentMinSize = NSSize(width: 420, height: 280)
        })
        tokens.append(nc.addObserver(forName: NSWindow.didEnterFullScreenNotification, object: window, queue: .main) { [weak self] _ in
            self?.isTransitioningFullScreen = false
        })
        tokens.append(nc.addObserver(forName: NSWindow.willExitFullScreenNotification, object: window, queue: .main) { [weak self] _ in
            self?.isTransitioningFullScreen = true
        })
        tokens.append(nc.addObserver(forName: NSWindow.didExitFullScreenNotification, object: window, queue: .main) { [weak self] _ in
            guard let self, let win = self.managedWindow else { return }
            self.isTransitioningFullScreen = false
            self.lastAppliedSignature = nil
            // Defer chrome & frame restoration to the next runloop tick so AppKit completes
            // _NSExitFullScreenTransitionController teardown before any styleMask or setFrame change.
            DispatchQueue.main.async { [weak self, weak win] in
                guard let self, let win, self.managedWindow === win, !self.didDetach else { return }
                guard !self.isTransitioningFullScreen, !win.styleMask.contains(.fullScreen) else { return }
                self.applyWindowedChrome(to: win)
                self.applyResolvedSize(to: win, animate: false, force: true)
            }
        })
        tokens.append(nc.addObserver(forName: NSWindow.didEndLiveResizeNotification, object: window, queue: .main) { [weak self] _ in
            guard let self, let win = self.managedWindow else { return }
            guard !self.isApplyingProgrammaticResize,
                  !self.isTransitioningFullScreen,
                  !win.styleMask.contains(.fullScreen) else { return }
            self.hasUserResizedInSession = true
            let titlebarHeight = max(0, win.frame.height - win.contentLayoutRect.height)
            let contentSize = DesktopWindowSizing.contentSize(forFrameSize: win.frame.size, titlebarHeight: titlebarHeight)
            Self.sizeStore.saveSize(contentSize, forHost: self.currentHostKey)
        })
    }
    private func removeObservers() {
        let nc = NotificationCenter.default
        for token in tokens { nc.removeObserver(token) }
        tokens.removeAll()
    }
    private func applySizeAsync(force: Bool) {
        guard let window = managedWindow, !isTransitioningFullScreen, !window.styleMask.contains(.fullScreen) else { return }
        DispatchQueue.main.async { [weak self, weak window] in
            guard let self, let window, self.managedWindow === window, !self.didDetach else { return }
            guard !self.isTransitioningFullScreen, !window.styleMask.contains(.fullScreen) else { return }
            self.applyWindowedChrome(to: window)
            self.applyResolvedSize(to: window, animate: !force, force: force)
        }
    }
    private func applyWindowedChrome(to window: NSWindow) {
        guard !isTransitioningFullScreen, !window.styleMask.contains(.fullScreen) else { return }
        if !preserveToolbar, window.toolbar?.isVisible == true {
            didHideToolbar = true
            window.toolbar?.isVisible = false
        } else if preserveToolbar, let toolbar = window.toolbar, !toolbar.isVisible {
            toolbar.isVisible = true
        }
        if window.titleVisibility != .hidden {
            window.titleVisibility = .hidden
        }
        // Keep the macOS titlebar opaque and strictly above contentView in windowed mode
        // so traffic lights never overlap or blur the remote desktop menu bar.
        if window.titlebarAppearsTransparent {
            window.titlebarAppearsTransparent = false
        }
        if window.styleMask.contains(.fullSizeContentView) {
            window.styleMask.remove(.fullSizeContentView)
        }
    }
    private func applyResolvedSize(to window: NSWindow, animate: Bool, force: Bool) {
        guard !isTransitioningFullScreen, !window.styleMask.contains(.fullScreen) else { return }
        let saved = Self.sizeStore.savedSize(forHost: currentHostKey)
        let signature = "\(currentHostKey):\(currentResolution.0)x\(currentResolution.1):\(saved != nil ? "saved" : "auto")"
        if !force && lastAppliedSignature == signature {
            return
        }
        lastAppliedSignature = signature
        let screenVisible = window.screen?.visibleFrame
            ?? NSScreen.main?.visibleFrame
            ?? NSRect(x: 0, y: 0, width: 1440, height: 900)
        let titlebarHeight = max(0, window.frame.height - window.contentLayoutRect.height)
        let contentVisible = CGRect(
            x: screenVisible.minX,
            y: screenVisible.minY,
            width: screenVisible.width,
            height: max(240, screenVisible.height - titlebarHeight)
        )
        let minSize = DesktopWindowSizing.aspectClampedMinSize(
            videoWidth: currentResolution.0,
            videoHeight: currentResolution.1,
            visibleFrame: contentVisible
        )
        window.contentMinSize = NSSize(width: minSize.width, height: minSize.height)
        DesktopWindowSizing.applyContentAspectRatio(
            videoWidth: currentResolution.0,
            videoHeight: currentResolution.1,
            unlocked: saved != nil || hasUserResizedInSession,
            to: window
        )
        if hasUserResizedInSession && !force {
            return
        }
        let targetContentSize = DesktopWindowSizing.resolveWindowSize(
            savedSize: saved,
            videoWidth: currentResolution.0,
            videoHeight: currentResolution.1,
            visibleFrame: contentVisible
        )
        let targetFrameSize = DesktopWindowSizing.frameSize(forContentSize: targetContentSize, titlebarHeight: titlebarHeight)
        let currentFrame = window.frame
        let newFrame = DesktopWindowSizing.centeredFrame(
            size: targetFrameSize,
            around: CGPoint(x: currentFrame.midX, y: currentFrame.midY),
            visibleFrame: screenVisible
        )
        if abs(newFrame.width - currentFrame.width) > 1.0 || abs(newFrame.height - currentFrame.height) > 1.0 {
            isApplyingProgrammaticResize = true
            window.setFrame(newFrame, display: true, animate: animate)
            DispatchQueue.main.async { [weak self] in
                self?.isApplyingProgrammaticResize = false
            }
        }
    }
    func detachWindowIfNeeded() {
        guard !didDetach else { return }
        didDetach = true
        isTransitioningFullScreen = false
        isApplyingProgrammaticResize = false
        removeObservers()
        if let managedWindow {
            DesktopWindowSizing.unregisterRemoteDesktopWindow(managedWindow)
            DesktopWindowSizing.restoreWindowFitState(
                capturedWindowState,
                on: managedWindow,
                didHideToolbar: didHideToolbar
            )
        }
        capturedWindowState = nil
        didHideToolbar = false
        managedWindow = nil
        lastAppliedSignature = nil
    }
}
private struct MacDesktopWindowFitBridge: NSViewRepresentable {
    let hostKey: String
    let videoWidth: Int
    let videoHeight: Int
    let preserveToolbar: Bool
    func makeNSView(context: Context) -> MacDesktopWindowFitView {
        let view = MacDesktopWindowFitView()
        view.update(hostKey: hostKey, videoWidth: videoWidth, videoHeight: videoHeight, preserveToolbar: preserveToolbar)
        return view
    }
    func updateNSView(_ nsView: MacDesktopWindowFitView, context: Context) {
        nsView.update(hostKey: hostKey, videoWidth: videoWidth, videoHeight: videoHeight, preserveToolbar: preserveToolbar)
    }
    static func dismantleNSView(_ nsView: MacDesktopWindowFitView, coordinator: ()) {
        nsView.detachWindowIfNeeded()
    }
}
#endif
var platformInspectorUsesWindowToolbarTitle: Bool {
    #if os(macOS)
    return true
    #else
    return false
    #endif
}
extension View {
    @ViewBuilder func hubInspectorToolbarTitle(_ title: String?) -> some View {
        #if os(macOS)
        self.toolbar {
            if let title, !title.isEmpty {
                if #available(macOS 26.0, *) {
                    ToolbarItem(placement: .principal) { Text(title).font(AppFont.font(.cardTitle, weight: .semibold)).foregroundStyle(.primary).lineLimit(1).padding(.horizontal, 10).fixedSize(horizontal: true, vertical: false) }.sharedBackgroundVisibility(.hidden)
                } else {
                    ToolbarItem(placement: .principal) { Text(title).font(AppFont.font(.cardTitle, weight: .semibold)).foregroundStyle(.primary).lineLimit(1).padding(.horizontal, 10).fixedSize(horizontal: true, vertical: false) }
                }
            }
        }
        #else
        self
        #endif
    }
    @ViewBuilder func hubSplitInspector<Panel: View>(isPresented: Binding<Bool>, @ViewBuilder panel: @escaping () -> Panel) -> some View { self.inspector(isPresented: isPresented, content: panel) }
}
func normalizeThemePref(_ raw: String?) -> String {
    switch raw {
    case "light", "dark": return raw!
    default: return "system"
    }
}
@MainActor @Observable
final class PlatformAppearance {
    static let shared = PlatformAppearance()
    private(set) var systemDark: Bool
    #if os(macOS)
    @ObservationIgnored private var appearanceObservation: NSKeyValueObservation?
    @ObservationIgnored private var themeNotificationToken: NSObjectProtocol?
    private init() {
        systemDark = Self.readSystemDark()
        themeNotificationToken = DistributedNotificationCenter.default().addObserver(forName: Notification.Name("AppleInterfaceThemeChangedNotification"), object: nil, queue: .main) { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }; let dark = Self.readSystemDark()
                if self.systemDark != dark { self.systemDark = dark }
            }
        }
        installAppObserverIfNeeded()
    }
    func installAppObserverIfNeeded() {
        guard appearanceObservation == nil, let app = NSApp else { return }
        appearanceObservation = app.observe(\.effectiveAppearance, options: [.new]) { [weak self] app, _ in
            Task { @MainActor [weak self] in
                guard let self, app.appearance == nil else { return }; let dark = app.effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
                if self.systemDark != dark { self.systemDark = dark }
            }
        }
    }
    func applyNativeAppearance(themePref: String) {
        installAppObserverIfNeeded()
        guard let app = NSApp else { return }
    let desired: NSAppearance?
        switch normalizeThemePref(themePref) {
        case "light": desired = NSAppearance(named: .aqua)
        case "dark": desired = NSAppearance(named: .darkAqua)
        default: desired = nil
        }
        if app.appearance?.name != desired?.name { app.appearance = desired }
    }
    func apply(themePref: String) {
        applyNativeAppearance(themePref: themePref)
        if normalizeThemePref(themePref) == "system" {
            let dark = Self.readSystemDark()
            if systemDark != dark { systemDark = dark }
        }
    }
    func updateSystemDark(_ dark: Bool) {
        if systemDark != dark { systemDark = dark }
    }
    private static func readSystemDark() -> Bool {
        if let app = NSApp, app.appearance == nil { return app.effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua }
        return UserDefaults.standard.string(forKey: "AppleInterfaceStyle") == "Dark"
    }
    #elseif os(iOS)
    private init() { systemDark = Self.readSystemDark() }
    func applyNativeAppearance(themePref: String, window: UIWindow? = nil) {
    let style: UIUserInterfaceStyle
        switch normalizeThemePref(themePref) {
        case "light": style = .light
        case "dark": style = .dark
        default: style = .unspecified
        }
        if let window, window.overrideUserInterfaceStyle != style { window.overrideUserInterfaceStyle = style }
        for scene in UIApplication.shared.connectedScenes {
            guard let windowScene = scene as? UIWindowScene else { continue }
            for win in windowScene.windows where win.overrideUserInterfaceStyle != style { win.overrideUserInterfaceStyle = style }
        }
    }
    func apply(themePref: String) {
        applyNativeAppearance(themePref: themePref)
        if normalizeThemePref(themePref) == "system" {
            let dark = Self.readSystemDark()
            if systemDark != dark { systemDark = dark }
        }
    }
    func syncSystemDark(from window: UIWindow? = nil) {
        let dark = Self.readSystemDark(preferredWindow: window)
        if systemDark != dark { systemDark = dark }
    }
    private static func readSystemDark(preferredWindow: UIWindow? = nil) -> Bool {
        if let style = preferredWindow?.windowScene?.traitCollection.userInterfaceStyle, style != .unspecified { return style == .dark }
        for scene in UIApplication.shared.connectedScenes {
            guard let windowScene = scene as? UIWindowScene else { continue }; let style = windowScene.traitCollection.userInterfaceStyle
            if style != .unspecified { return style == .dark }
        }
        return UITraitCollection.current.userInterfaceStyle == .dark
    }
    #else
    private init() { systemDark = false }
    func apply(themePref: String) {}
    #endif
    func resolvedDark(themePref: String, forceDark: Bool = false) -> Bool {
        if forceDark { return true }
        switch normalizeThemePref(themePref) {
        case "dark": return true
        case "light": return false
        default: return systemDark
        }
    }
}
#if os(macOS)
private final class MacThemeObserverView: NSView {
    var themePref: String = "system"; var forceDark: Bool = false
    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        apply(themePref: themePref, forceDark: forceDark)
        syncSystemDarkIfFollowing()
    }
    override func viewDidChangeEffectiveAppearance() {
        super.viewDidChangeEffectiveAppearance()
        syncSystemDarkIfFollowing()
    }
    func apply(themePref: String, forceDark: Bool) {
        self.themePref = themePref; self.forceDark = forceDark
        PlatformAppearance.shared.applyNativeAppearance(themePref: themePref)
        if let win = window {
            let desired: NSAppearance? = forceDark ? NSAppearance(named: .darkAqua) : nil
            if win.appearance?.name != desired?.name { win.appearance = desired }
        }
        syncSystemDarkIfFollowing()
    }
    private func syncSystemDarkIfFollowing() {
        guard !forceDark,
              normalizeThemePref(themePref) == "system",
              NSApp?.appearance == nil,
              window?.appearance == nil else { return }
        let dark = effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua; DispatchQueue.main.async { PlatformAppearance.shared.updateSystemDark(dark) }
    }
}
private struct MacThemeObserverBridge: NSViewRepresentable {
    var themePref: String; var forceDark: Bool
    func makeNSView(context: Context) -> MacThemeObserverView {
        let view = MacThemeObserverView()
        view.apply(themePref: themePref, forceDark: forceDark)
        return view
    }
    func updateNSView(_ nsView: MacThemeObserverView, context: Context) { nsView.apply(themePref: themePref, forceDark: forceDark) }
}
#elseif os(iOS)
private final class IOSThemeObserverView: UIView {
    var themePref: String = "system"
    private var traitRegistration: (any UITraitChangeRegistration)?
    override init(frame: CGRect) {
        super.init(frame: frame)
        isHidden = true; isUserInteractionEnabled = false
        traitRegistration = registerForTraitChanges([UITraitUserInterfaceStyle.self]) { (view: IOSThemeObserverView, _) in
            DispatchQueue.main.async { [weak view] in PlatformAppearance.shared.syncSystemDark(from: view?.window) }
        }
    }
    required init?(coder: NSCoder) { fatalError("init(coder:) has not been implemented") }
    override func didMoveToWindow() {
        super.didMoveToWindow()
        PlatformAppearance.shared.applyNativeAppearance(themePref: themePref, window: window)
        DispatchQueue.main.async { [weak self] in PlatformAppearance.shared.syncSystemDark(from: self?.window) }
    }
    func apply(themePref: String) {
        self.themePref = themePref
        PlatformAppearance.shared.applyNativeAppearance(themePref: themePref, window: window)
    }
}
private struct IOSThemeObserverBridge: UIViewRepresentable {
    var themePref: String
    func makeUIView(context: Context) -> IOSThemeObserverView {
        let view = IOSThemeObserverView()
        view.apply(themePref: themePref)
        return view
    }
    func updateUIView(_ uiView: IOSThemeObserverView, context: Context) { uiView.apply(themePref: themePref) }
}
#endif
extension View {
    @ViewBuilder func hubApplyTheme(_ themePref: String, forceDark: Bool = false) -> some View {
        #if os(macOS)
        self.background(MacThemeObserverBridge(themePref: themePref, forceDark: forceDark))
        #elseif os(iOS)
        self.background(IOSThemeObserverBridge(themePref: themePref))
        #else
        self
        #endif
    }
}
extension View {
    @ViewBuilder func hubChatScrollAnchor() -> some View {
        if #available(iOS 18.0, macOS 15.0, *) { self.defaultScrollAnchor(.bottom, for: .initialOffset) } else { self.defaultScrollAnchor(.bottom) }
    }
}
@MainActor func hubDismissKeyboard() {
    #if os(iOS)
    UIApplication.shared.sendAction(#selector(UIResponder.resignFirstResponder), to: nil, from: nil, for: nil)
    #endif
}
@MainActor func platformResignTextInputFocus() {
    #if os(macOS)
    if let win = NSApp.keyWindow, win.firstResponder is NSText || win.firstResponder is NSTextView {
        win.makeFirstResponder(nil)
    }
    #else
    hubDismissKeyboard()
    #endif
}
@MainActor func platformOpenMainWindow() {
    #if os(macOS)
    NotificationCenter.default.post(name: .hubOpenMainWindow, object: nil)
    #endif
}
extension Notification.Name {
    static let hubFocusSearch = Notification.Name("pebble.focusSearch")
    static let hubFocusChatSearch = Notification.Name("pebble.focusChatSearch")
    static let hubOpenSettings = Notification.Name("pebble.openSettings")
    static let hubOpenVaultImport = Notification.Name("pebble.openVaultImport")
    static let hubNewBot = Notification.Name("pebble.newBot")
    static let hubOpenDesktop = Notification.Name("pebble.openDesktop")
    static let hubOpenUnboxPermissions = Notification.Name("pebble.openUnboxPermissions")
    #if os(macOS)
    static let hubOpenMainWindow = Notification.Name("pebble.openMainWindow")
    static let hubMacWindowRevealing = Notification.Name.pebbleMacWindowRevealing
    #endif
}
@MainActor func platformEvaluateOwnerAuth(reason: String) async -> LocalOwnerAuthOutcome {
    if Task.isCancelled { return .cancelled }
    let ctx = LAContext()
    var bioErr: NSError?
    let hasBiometry = ctx.canEvaluatePolicy(.deviceOwnerAuthenticationWithBiometrics, error: &bioErr)
    let method: String = {
        #if os(iOS)
        if hasBiometry {
            switch ctx.biometryType {
            case .faceID: return "ios_face_id"
            case .touchID: return "ios_touch_id"
            case .opticID: return "ios_optic_id"
            default: return "ios_passcode"
            }
        }
        return "ios_passcode"
        #else
        if hasBiometry {
            switch ctx.biometryType {
            case .touchID: return "macos_touch_id"
            case .opticID: return "macos_local_auth"
            default: return "macos_local_auth"
            }
        }
        return "macos_passcode"
        #endif
    }()

    var policyErr: NSError?
    guard ctx.canEvaluatePolicy(.deviceOwnerAuthentication, error: &policyErr) else {
        let msg = policyErr?.localizedDescription ?? ""
        if let nsErr = policyErr, nsErr.domain == LAErrorDomain, let code = LAError.Code(rawValue: nsErr.code) {
            switch code {
            case .biometryLockout:
                return .locked(msg)
            case .userCancel, .systemCancel, .appCancel:
                return .cancelled
            case .passcodeNotSet, .biometryNotAvailable, .biometryNotEnrolled:
                return .unavailable(msg)
            default:
                return .unavailable(msg)
            }
        }
        return .unavailable(msg)
    }

    return await VaultBiometricGuard.withExternalAuthPrompt {
        await withTaskCancellationHandler {
            await withCheckedContinuation { cont in
                ctx.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason) { ok, err in
                    if ok {
                        cont.resume(returning: .verified(method: method, verifiedAt: Date()))
                        return
                    }
                    let nsErr = err as NSError?
                    let msg = nsErr?.localizedDescription ?? ""
                    if let nsErr, nsErr.domain == LAErrorDomain, let code = LAError.Code(rawValue: nsErr.code) {
                        switch code {
                        case .userCancel, .systemCancel, .appCancel:
                            cont.resume(returning: .cancelled)
                        case .biometryLockout:
                            cont.resume(returning: .locked(msg))
                        case .passcodeNotSet, .biometryNotAvailable, .biometryNotEnrolled:
                            cont.resume(returning: .unavailable(msg))
                        default:
                            cont.resume(returning: .failed(msg))
                        }
                        return
                    }
                    cont.resume(returning: .failed(msg))
                }
            }
        } onCancel: {
            ctx.invalidate()
        }
    }
}
@MainActor func platformAuthenticateLocal(reason: String) async -> Bool {
    if case .verified = await platformEvaluateOwnerAuth(reason: reason) {
        return true
    }
    return false
}
var platformSupportsAppRelaunch: Bool {
    #if os(macOS)
    return true
    #else
    return false
    #endif
}
var platformSupportsCaptureShortcuts: Bool {
    #if os(macOS)
    return true
    #else
    return false
    #endif
}
var platformAppDidBecomeActiveNotification: Notification.Name {
    #if os(macOS)
    return NSApplication.didBecomeActiveNotification
    #else
    return UIApplication.didBecomeActiveNotification
    #endif
}
var platformDesktopClientName: String {
    #if os(macOS)
    return "macos"
    #else
    return "ios"
    #endif
}
var platformDiagSource: String {
    #if os(macOS)
    return "macos"
    #elseif canImport(UIKit)
    return UIDevice.current.userInterfaceIdiom == .pad ? "ipados" : "ios"
    #else
    return "ios"
    #endif
}
@MainActor var platformPresenceDeviceId: String {
    #if os(iOS)
    return PushManager.shared.deviceId
    #else
    let ident = PlatformDesktopIdentityStore.shared.snapshot()
    if !ident.nodeId.isEmpty { return ident.nodeId }
    if !ident.hostId.isEmpty { return ident.hostId }
    let key = "bothub.presence.deviceId"
    if let saved = UserDefaults.standard.string(forKey: key), !saved.isEmpty { return saved }
    let fresh = UUID().uuidString.lowercased()
    UserDefaults.standard.set(fresh, forKey: key)
    return fresh
    #endif
}
@MainActor var platformDiagDeviceName: String {
    #if os(macOS)
    return Host.current().localizedName ?? ProcessInfo.processInfo.hostName
    #elseif canImport(UIKit)
    return UIDevice.current.name
    #else
    return "Apple Device"
    #endif
}
var platformCanHostLocalDesktop: Bool {
    #if os(macOS)
    return true
    #else
    return false
    #endif
}
final class PlatformDesktopIdentityStore: @unchecked Sendable {
    static let shared = PlatformDesktopIdentityStore(); private let lock = NSLock(); private var _hostId = ""; private var _nodeId = ""
    func update(hostId: String, nodeId: String) {
        lock.lock()
        _hostId = hostId.trimmingCharacters(in: .whitespacesAndNewlines); _nodeId = nodeId.trimmingCharacters(in: .whitespacesAndNewlines)
        lock.unlock()
    }
    func snapshot() -> (hostId: String, nodeId: String) {
        lock.lock()
        let pair = (_hostId, _nodeId)
        lock.unlock()
        return pair
    }
}
@MainActor func platformOpenDesktopPrivacySettings(permission: String, hub: HubStore, target: String) {
    Task { _ = try? await hub.requestDesktopPermission(target: target, permission: permission, openSettings: true) }
    #if os(macOS)
    let isThisMac = hub.isLocalDesktopTarget(target) && (hub.effectiveClientSameHost ?? (hub.managedMode ? !hub.managedIsRemote : DesktopTargetResolver.isLoopbackURL(hub.baseURL)))
    if isThisMac {
    let pane: String
        switch permission {
        case "accessibility": pane = "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"
        default: pane = "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture"
        }
        if let url = URL(string: pane) { openSystemSettingsURL(url) }
        if PebblePermissionDragGuidePanel.supports(permission) {
            PermissionsManager.shared.fallbackHub = hub
            PermissionsManager.shared.startLiveMonitor()
            Task { await PermissionsManager.shared.refresh(silent: true) }
            PermissionsManager.shared.showDragGuide(for: permission)
        }
    }
    #endif
}
@MainActor func platformRelaunchPebbleApp() {
    #if os(macOS)
    let bundlePath = Bundle.main.bundleURL.path
    DesktopHostManager.shared.shutdown()
    let proc = Process(); proc.executableURL = URL(fileURLWithPath: "/bin/sh"); proc.arguments = ["-c", "sleep 0.4; /usr/bin/open -n \"$1\"", "_", bundlePath]
    try? proc.run()
    NSApp.terminate(nil)
    #endif
}
@MainActor func platformCanHotReloadLocalDesktopDaemon(hub: HubStore, target: String) -> Bool {
    #if os(macOS)
    return hub.managedMode && !hub.managedIsRemote && hub.isLocalDesktopTarget(target) && DesktopHostManager.shared.ready
    #else
    return false
    #endif
}
@MainActor func platformHotReloadLocalDesktopDaemon() async -> Bool {
    #if os(macOS)
    return await DesktopHostManager.shared.reloadDaemonForPermissions()
    #else
    return false
    #endif
}
@MainActor func platformRevealRunningAppInFinder() {
    #if os(macOS)
    NSWorkspace.shared.activateFileViewerSelecting([Bundle.main.bundleURL])
    #endif
}
let hubComposerMaxInputHeight: CGFloat = {
    #if canImport(AppKit)
    return 132
    #else
    return 156
    #endif
}()
enum HubComposerTextMetrics {
    static let textTopInset: CGFloat = 12
    static let textLeadingInset: CGFloat = 16
    static let textTrailingInset: CGFloat = 16
    static let textBottomInset: CGFloat = {
        #if canImport(AppKit)
        return 12
        #else
        return 8
        #endif
    }()
    static let ghostMaxLines: Int = 4
    static let ghostActionSpacing: CGFloat = 6
    static let ghostTouchTrailingInset: CGFloat = 4
    static let ghostPointerTrailingInset: CGFloat = 12

    static func ghostButtonsTopInset(lineHeight: CGFloat, minHitTarget: CGFloat = platformMinHitTarget) -> CGFloat {
        let firstLineCenterY = textTopInset + lineHeight / 2
        return max(0, (firstLineCenterY - minHitTarget / 2).rounded())
    }
}
/// Clamps composer ghost prediction height to `[minHeight, maxHeight]` without
/// SwiftUI `.frame(maxHeight:)` greedily expanding to `maxHeight` inside tall containers.
struct HubComposerGhostHeightLayout: Layout {
    var minHeight: CGFloat
    var maxHeight: CGFloat

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let boundedMin = max(0, minHeight)
        let boundedMax = max(boundedMin, maxHeight)
        let finiteProposalW = proposal.width.flatMap { $0.isFinite ? max(0, $0) : nil }
        guard let child = subviews.first else {
            return CGSize(width: finiteProposalW ?? 0, height: boundedMin)
        }
        let childSize = child.sizeThatFits(ProposedViewSize(width: finiteProposalW, height: boundedMax))
        let width = finiteProposalW ?? childSize.width
        let height = min(max(ceil(childSize.height), boundedMin), boundedMax)
        return CGSize(width: max(0, width), height: height)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        guard let child = subviews.first else { return }
        let width = bounds.width.isFinite ? max(0, bounds.width) : nil
        let height = bounds.height.isFinite ? max(0, bounds.height) : nil
        child.place(
            at: bounds.origin,
            anchor: .topLeading,
            proposal: ProposedViewSize(width: width, height: height)
        )
    }
}
struct HubComposerTextView: View {
    @Binding var text: String; var placeholder: String; var focusTrigger: Int = 0
    @Binding var pendingCursorOffset: Int?
    var minHeight: CGFloat = composerControlHeight; var maxHeight: CGFloat = hubComposerMaxInputHeight; var ghostPrediction: String = ""; var ghostAcceptLabel: String = ""; var ghostDismissLabel: String = ""; var onAcceptGhostPrediction: (() -> Void)? = nil; var onDismissGhostPrediction: (() -> Void)? = nil; var canSubmit: () -> Bool = { false }; var onSubmit: (Bool) -> Void = { _ in }; var onPasteAttachments: (([URL], [HubPasteboardImageInput], Int?) -> Void)? = nil; var onPasteText: ((String) -> Bool)? = nil; var onMarkedTextChange: ((Bool) -> Void)? = nil; var onFocusChange: ((Bool) -> Void)? = nil; var isUnfocusedLongPressEnabled: (() -> Bool)? = nil; var onUnfocusedLongPressStart: (() -> Void)? = nil; var onUnfocusedLongPressDrag: ((CGFloat) -> Void)? = nil; var onUnfocusedLongPressEnd: ((CGFloat, Bool) -> Void)? = nil; @Environment(\.palette) private var p; @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @State private var textHeight: CGFloat?
    @State private var hasMarkedText = false; private var resolvedMinHeight: CGFloat { max(minHeight, ceil(AppFont.scaledPointSize(.body, for: dynamicTypeSize) + 20)) }
    private var showsGhostPrediction: Bool { text.isEmpty && !hasMarkedText && !ghostPrediction.isEmpty }
    private var bodyLineHeight: CGFloat {
        #if canImport(AppKit)
        let font = AppFont.platformFont(.body)
        return ceil(font.ascender - font.descender + font.leading)
        #else
        return AppFont.platformFont(.body, for: dynamicTypeSize).lineHeight
        #endif
    }
    private var ghostButtonsTopInset: CGFloat {
        HubComposerTextMetrics.ghostButtonsTopInset(lineHeight: bodyLineHeight)
    }
    private var resolvedTextHeight: CGFloat {
        min(max(textHeight ?? resolvedMinHeight, resolvedMinHeight), maxHeight)
    }
    var body: some View {
        let hasGhostActions = onAcceptGhostPrediction != nil || onDismissGhostPrediction != nil
        // Keep `representable` attached to a single-identity `ZStack` (NOT a transparent `Group`),
        // so toggling `showsGhostPrediction` on the first IME keystroke never tears down and
        // recreates the underlying NSTextView/UITextView or cancels active marked-text composition.
        ZStack(alignment: .topLeading) {
            if showsGhostPrediction {
                HubComposerGhostHeightLayout(minHeight: resolvedMinHeight, maxHeight: maxHeight) {
                    HStack(alignment: .top, spacing: HubComposerTextMetrics.ghostActionSpacing) {
                        Text(ghostPrediction)
                            .font(AppFont.font(.body))
                            .foregroundStyle(p.mute)
                            .multilineTextAlignment(.leading)
                            .lineLimit(HubComposerTextMetrics.ghostMaxLines)
                            .truncationMode(.tail)
                            .padding(.top, HubComposerTextMetrics.textTopInset)
                            .padding(.bottom, HubComposerTextMetrics.textBottomInset)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .allowsHitTesting(false)
                            .accessibilityHidden(true)
                        if hasGhostActions {
                            HStack(spacing: platformIsTouch ? 0 : 4) {
                                if let accept = onAcceptGhostPrediction {
                                    Button {
                                        accept()
                                    } label: {
                                        if platformIsTouch {
                                            Image(systemName: "arrow.right.to.line")
                                                .font(AppFont.font(.secondary, weight: .semibold))
                                                .foregroundStyle(p.text2)
                                                .hubTouchTarget()
                                        } else {
                                            Text("Tab")
                                                .font(AppFont.font(.caption, weight: .medium, design: .monospaced))
                                                .foregroundStyle(p.text2)
                                                .lineLimit(1)
                                                .padding(.horizontal, 6)
                                                .padding(.vertical, 2)
                                                .background(p.s1, in: RoundedRectangle(cornerRadius: 5, style: .continuous))
                                                .overlay(RoundedRectangle(cornerRadius: 5, style: .continuous).stroke(p.s2, lineWidth: 1))
                                                .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                                                .contentShape(Rectangle())
                                        }
                                    }
                                    .buttonStyle(.plain)
                                    .accessibilityLabel(ghostAcceptLabel)
                                    .help(ghostAcceptLabel)
                                    .accessibilityIdentifier("chat.composer.ghostAccept")
                                }
                                if let dismiss = onDismissGhostPrediction {
                                    Button {
                                        dismiss()
                                    } label: {
                                        Image(systemName: "xmark")
                                            .font(AppFont.font(.caption, weight: .semibold))
                                            .foregroundStyle(p.mute)
                                            .hubTouchTarget()
                                    }
                                    .buttonStyle(.plain)
                                    .accessibilityLabel(ghostDismissLabel)
                                    .help(ghostDismissLabel)
                                    .accessibilityIdentifier("chat.composer.ghostDismiss")
                                }
                            }
                            .fixedSize()
                            .padding(.top, ghostButtonsTopInset)
                        }
                    }
                    .padding(.leading, HubComposerTextMetrics.textLeadingInset)
                    .padding(.trailing, hasGhostActions ? (platformIsTouch ? HubComposerTextMetrics.ghostTouchTrailingInset : HubComposerTextMetrics.ghostPointerTrailingInset) : HubComposerTextMetrics.textTrailingInset)
                }
                .frame(maxWidth: .infinity, alignment: .topLeading)
                .clipped()
                .accessibilityIdentifier("chat.composer.ghost")
            } else {
                Color.clear
                    .frame(maxWidth: .infinity, minHeight: resolvedTextHeight, maxHeight: resolvedTextHeight)
                    .allowsHitTesting(false)
                    .overlay(alignment: .topLeading) {
                        if text.isEmpty && !hasMarkedText {
                            Text(placeholder)
                                .font(AppFont.font(.body))
                                .foregroundStyle(p.mute)
                                .lineLimit(1)
                                .truncationMode(.tail)
                                .padding(.leading, HubComposerTextMetrics.textLeadingInset)
                                .padding(.trailing, HubComposerTextMetrics.textTrailingInset)
                                .padding(.top, HubComposerTextMetrics.textTopInset)
                                .padding(.bottom, HubComposerTextMetrics.textBottomInset)
                                .allowsHitTesting(false)
                                .accessibilityHidden(true)
                        }
                    }
            }
        }
        .background {
            representable
        }
        .accessibilityIdentifier("chat.composer.input")
    }
    @ViewBuilder private var representable: some View {
        #if canImport(AppKit)
        HubMacComposerText(
            text: $text,
            pendingCursorOffset: $pendingCursorOffset,
            font: AppFont.platformFont(.body),
            color: NSColor(p.text),
            focusTrigger: focusTrigger,
            minHeight: minHeight,
            maxHeight: maxHeight,
            canAcceptTab: { showsGhostPrediction && onAcceptGhostPrediction != nil },
            onAcceptTab: { onAcceptGhostPrediction?() },
            canDismissEscape: { showsGhostPrediction && onDismissGhostPrediction != nil },
            onDismissEscape: { onDismissGhostPrediction?() },
            canSubmit: canSubmit,
            onSubmit: onSubmit,
            onPasteAttachments: onPasteAttachments,
            onPasteText: onPasteText,
            onMarkedTextChange: { marked in
                if hasMarkedText != marked {
                    hasMarkedText = marked
                    onMarkedTextChange?(marked)
                }
            },
            onFocusChange: onFocusChange
        ) { h in
            if textHeight != h { textHeight = h }
        }
        #else
        HubIOSComposerText(
            text: $text,
            pendingCursorOffset: $pendingCursorOffset,
            font: AppFont.platformFont(.body, for: dynamicTypeSize),
            color: UIColor(p.text),
            focusTrigger: focusTrigger,
            minHeight: minHeight,
            maxHeight: maxHeight,
            canAcceptTab: { showsGhostPrediction && onAcceptGhostPrediction != nil },
            onAcceptTab: { onAcceptGhostPrediction?() },
            canDismissEscape: { showsGhostPrediction && onDismissGhostPrediction != nil },
            onDismissEscape: { onDismissGhostPrediction?() },
            canSubmit: canSubmit,
            onSubmit: onSubmit,
            onPasteAttachments: onPasteAttachments,
            onPasteText: onPasteText,
            onMarkedTextChange: { marked in
                if hasMarkedText != marked {
                    hasMarkedText = marked
                    onMarkedTextChange?(marked)
                }
            },
            onFocusChange: onFocusChange,
            isUnfocusedLongPressEnabled: isUnfocusedLongPressEnabled,
            onUnfocusedLongPressStart: onUnfocusedLongPressStart,
            onUnfocusedLongPressDrag: onUnfocusedLongPressDrag,
            onUnfocusedLongPressEnd: onUnfocusedLongPressEnd
        ) { h in
            if textHeight != h { textHeight = h }
        }
        #endif
    }
}
#if canImport(AppKit)
private struct HubMacComposerText: NSViewRepresentable {
    @Binding var text: String
    @Binding var pendingCursorOffset: Int?
    var font: NSFont; var color: NSColor; var focusTrigger: Int; var minHeight: CGFloat; var maxHeight: CGFloat; var canAcceptTab: () -> Bool; var onAcceptTab: () -> Void; var canDismissEscape: () -> Bool; var onDismissEscape: () -> Void; var canSubmit: () -> Bool; var onSubmit: (Bool) -> Void; var onPasteAttachments: (([URL], [HubPasteboardImageInput], Int?) -> Void)?; var onPasteText: ((String) -> Bool)?; var onMarkedTextChange: (Bool) -> Void; var onFocusChange: ((Bool) -> Void)?; var onHeightChange: (CGFloat) -> Void
    final class Coordinator { var lastFocusTrigger: Int = 0; var lastColor: NSColor? = nil; var lastFont: NSFont? = nil; var lastText: String? = nil; var lastMinHeight: CGFloat = -1; var lastMaxHeight: CGFloat = -1 }
    func makeCoordinator() -> Coordinator { Coordinator() }; func makeNSView(context: Context) -> HubComposerTextContainer { HubComposerTextContainer() }
    func updateNSView(_ container: HubComposerTextContainer, context: Context) {
        let boundsChanged = abs(container.minHeight - minHeight) > 0.5 || abs(container.maxHeight - maxHeight) > 0.5
        if boundsChanged {
            container.minHeight = minHeight
            container.maxHeight = maxHeight
            context.coordinator.lastMinHeight = minHeight
            context.coordinator.lastMaxHeight = maxHeight
        }
        container.onHeightChange = onHeightChange; container.onMarkedTextChange = onMarkedTextChange
        container.textView.onFocusChange = onFocusChange
        container.onTextChange = { next in
            if text != next { text = next }
        }
        let tv = container.textView; tv.canAcceptTab = canAcceptTab; tv.onAcceptTab = onAcceptTab; tv.canDismissEscape = canDismissEscape; tv.onDismissEscape = onDismissEscape; tv.canSubmit = canSubmit; tv.onSubmit = onSubmit; tv.onPasteAttachments = onPasteAttachments; tv.onPasteText = onPasteText
        let fastTextUnchanged = context.coordinator.lastText == text && pendingCursorOffset == nil
        let fastFontUnchanged = context.coordinator.lastFont == font
        let fastColorUnchanged = context.coordinator.lastColor == color
        if !boundsChanged && fastTextUnchanged && fastFontUnchanged && fastColorUnchanged && container.hasMeasuredHeight && focusTrigger == context.coordinator.lastFocusTrigger {
            return
        }
        let composing = tv.hasMarkedText()
        var fontChanged = false
        var textChanged = false
        if !composing {
            fontChanged = tv.font != font
            if fontChanged { tv.font = font }
            context.coordinator.lastFont = font
            if context.coordinator.lastColor != color {
                context.coordinator.lastColor = color
                tv.textColor = color
                tv.insertionPointColor = color
            }
            if tv.string != text {
                tv.string = text; textChanged = true; let len = (text as NSString).length; let desired: Int
                if let req = pendingCursorOffset {
                    desired = max(0, min(req, len))
                    DispatchQueue.main.async {
                        if pendingCursorOffset == req { pendingCursorOffset = nil }
                    }
                } else { desired = len }
                tv.setSelectedRange(NSRange(location: desired, length: 0))
                tv.scrollRangeToVisible(NSRange(location: desired, length: 0))
            } else if let req = pendingCursorOffset {
                let len = (tv.string as NSString).length; let clamped = max(0, min(req, len))
                let range = NSRange(location: clamped, length: 0)
                tv.setSelectedRange(range)
                tv.scrollRangeToVisible(range)
                DispatchQueue.main.async {
                    if pendingCursorOffset == req { pendingCursorOffset = nil }
                }
            }
            context.coordinator.lastText = text
        }
        container.syncMarkedTextState(async: true)
        if fontChanged || textChanged || boundsChanged || !container.hasMeasuredHeight {
            SyncPerfSignposts.event(SyncPerfSignposts.composerLayout)
            container.recomputeHeight(async: true)
        }
        if focusTrigger != context.coordinator.lastFocusTrigger {
            context.coordinator.lastFocusTrigger = focusTrigger
            DispatchQueue.main.async {
                if let window = tv.window, window.firstResponder !== tv { window.makeFirstResponder(tv) }
            }
        }
    }
}
final class HubComposerTextContainer: NSView, NSTextViewDelegate {
    let scrollView = NSScrollView(); let textView = HubNSComposerTextView.makeTextKit1()
    var onHeightChange: ((CGFloat) -> Void)?; var onTextChange: ((String) -> Void)?; var onFocusChange: ((Bool) -> Void)?; var onMarkedTextChange: ((Bool) -> Void)?
    var minHeight: CGFloat = composerControlHeight; var maxHeight: CGFloat = hubComposerMaxInputHeight; private var lastHeight: CGFloat = 0; private var lastMeasuredWidth: CGFloat = 0; private var lastMeasuredLen: Int = -1; private var lastMeasuredText: String = ""; private var lastMeasuredFont: NSFont? = nil; private var lastReportedMarkedText: Bool = false
    var hasMeasuredHeight: Bool { lastHeight > 0 }
    init() {
        super.init(frame: .zero)
        scrollView.borderType = .noBorder; scrollView.hasVerticalScroller = false; scrollView.hasHorizontalScroller = false; scrollView.drawsBackground = false; scrollView.translatesAutoresizingMaskIntoConstraints = false
        addSubview(scrollView)
        NSLayoutConstraint.activate([scrollView.leadingAnchor.constraint(equalTo: leadingAnchor), scrollView.trailingAnchor.constraint(equalTo: trailingAnchor), scrollView.topAnchor.constraint(equalTo: topAnchor), scrollView.bottomAnchor.constraint(equalTo: bottomAnchor)])
        textView.delegate = self; textView.onCompositionChange = { [weak self] in self?.handleCompositionChange() }; textView.isRichText = false; textView.allowsUndo = true; textView.isAutomaticQuoteSubstitutionEnabled = false; textView.isAutomaticDashSubstitutionEnabled = false; textView.isAutomaticTextReplacementEnabled = false; textView.drawsBackground = false; textView.isVerticallyResizable = true; textView.isHorizontallyResizable = false
        textView.textContainer?.widthTracksTextView = true
        textView.textContainerInset = NSSize(width: HubComposerTextMetrics.textLeadingInset, height: HubComposerTextMetrics.textTopInset)
        textView.textContainer?.lineFragmentPadding = 0
        textView.autoresizingMask = [.width]
        textView.unregisterDraggedTypes()
        scrollView.unregisterDraggedTypes()
        scrollView.documentView = textView
    }
    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }
    override func layout() {
        super.layout()
        recomputeHeight(async: true)
    }
    func recomputeHeight(async: Bool = false) {
        let strLen = textView.textStorage?.length ?? (textView.string as NSString).length; let curWidth = bounds.width; let curFont = textView.font
        if strLen == 0 {
            lastMeasuredWidth = curWidth; lastMeasuredLen = 0; lastMeasuredText = ""; lastMeasuredFont = curFont; scrollView.hasVerticalScroller = false; let h = minHeight
            if abs(h - lastHeight) > 0.5 {
                lastHeight = h
                if async {
                    DispatchQueue.main.async { [weak self] in self?.onHeightChange?(h) }
                } else { onHeightChange?(h) }
            }
            return
        }
        let sameGeometry = abs(curWidth - lastMeasuredWidth) <= 0.5 && curFont == lastMeasuredFont
        if lastHeight > 0 && sameGeometry {
            if scrollView.hasVerticalScroller && lastHeight >= maxHeight - 0.5 && (strLen >= lastMeasuredLen || strLen > 600) {
                lastMeasuredLen = strLen
                return
            }
            if strLen == lastMeasuredLen && !lastMeasuredText.isEmpty && textView.string == lastMeasuredText { return }
        }
        lastMeasuredWidth = curWidth; lastMeasuredLen = strLen; lastMeasuredFont = curFont; var textHeight: CGFloat = ceil(textView.font?.boundingRectForFont.height ?? 17)
        if let lm = textView.layoutManager, let container = textView.textContainer {
            if curWidth > 0 {
                let targetWidth = max(1, curWidth - textView.textContainerInset.width * 2)
                if abs(container.containerSize.width - targetWidth) > 0.5 { container.containerSize = NSSize(width: targetWidth, height: .greatestFiniteMagnitude) }
            }
            lm.ensureLayout(for: container)
            let used = ceil(lm.usedRect(for: container).height)
            if used > 0 { textHeight = max(textHeight, used) }
        }
        let total = textHeight + textView.textContainerInset.height * 2; let capped = total > maxHeight; let wasCapped = scrollView.hasVerticalScroller; lastMeasuredText = capped ? "" : textView.string; let h = min(max(total, minHeight), maxHeight); scrollView.hasVerticalScroller = capped
        if capped && !wasCapped {
            DispatchQueue.main.async { [weak self] in
                guard let self, self.scrollView.hasVerticalScroller else { return }
                self.textView.scrollRangeToVisible(self.textView.selectedRange())
            }
        }
        if abs(h - lastHeight) > 0.5 {
            lastHeight = h
            if async {
                DispatchQueue.main.async { [weak self] in self?.onHeightChange?(h) }
            } else { onHeightChange?(h) }
        }
    }
    func syncMarkedTextState(async: Bool = false) {
        let hasMarked = textView.hasMarkedText() && textView.markedRange().length > 0; guard hasMarked != lastReportedMarkedText else { return }; lastReportedMarkedText = hasMarked
        if async {
            DispatchQueue.main.async { [weak self] in self?.onMarkedTextChange?(hasMarked) }
        } else { onMarkedTextChange?(hasMarked) }
    }
    func handleCompositionChange() {
        syncMarkedTextState(async: false)
        if !textView.hasMarkedText() {
            onTextChange?(textView.string)
        }
        recomputeHeight(async: false)
    }
    func textDidChange(_ notification: Notification) {
        syncMarkedTextState(async: false)
        onTextChange?(textView.string)
        recomputeHeight(async: false)
    }
}
final class HubNSComposerTextView: NSTextView {
    static func makeTextKit1() -> HubNSComposerTextView {
        // Construct an explicit TextKit 1 stack up front so `recomputeHeight` reading `layoutManager`
        // on the first character typed never triggers AppKit's live TextKit 2 -> TextKit 1 fallback
        // (which drops active IME marked text on the first Pinyin keystroke).
        let storage = NSTextStorage()
        let lm = NSLayoutManager()
        let tc = NSTextContainer(size: NSSize(width: 0, height: CGFloat.greatestFiniteMagnitude))
        tc.lineFragmentPadding = 0
        tc.widthTracksTextView = true
        lm.addTextContainer(tc)
        storage.addLayoutManager(lm)
        return HubNSComposerTextView(frame: .zero, textContainer: tc)
    }
    var canAcceptTab: () -> Bool = { false }; var onAcceptTab: () -> Void = {}
    var canDismissEscape: () -> Bool = { false }; var onDismissEscape: () -> Void = {}
    var canSubmit: () -> Bool = { false }; var onSubmit: (Bool) -> Void = { _ in }
    var onPasteAttachments: (([URL], [HubPasteboardImageInput], Int?) -> Void)?; var onPasteText: ((String) -> Bool)?; var onCompositionChange: (() -> Void)?; var onFocusChange: ((Bool) -> Void)?
    override func becomeFirstResponder() -> Bool {
        let result = super.becomeFirstResponder()
        if result { onFocusChange?(true) }
        return result
    }
    override func setMarkedText(_ string: Any, selectedRange: NSRange, replacementRange: NSRange) {
        super.setMarkedText(string, selectedRange: selectedRange, replacementRange: replacementRange)
        onCompositionChange?()
    }
    override func unmarkText() {
        super.unmarkText()
        onCompositionChange?()
    }
    override func insertText(_ string: Any, replacementRange: NSRange) {
        super.insertText(string, replacementRange: replacementRange)
        onCompositionChange?()
    }
    override func resignFirstResponder() -> Bool {
        let result = super.resignFirstResponder()
        onCompositionChange?()
        onFocusChange?(false)
        return result
    }
    override func keyDown(with event: NSEvent) {
        let modifiers = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
        if event.keyCode == 48, !hasMarkedText(), modifiers.isEmpty, canAcceptTab() {
            onAcceptTab()
            return
        }
        if event.keyCode == 53, !hasMarkedText(), modifiers.isEmpty, canDismissEscape() {
            onDismissEscape()
            return
        }
        let isReturn = event.keyCode == 36 || event.keyCode == 76
        if isReturn, !hasMarkedText(),
           !modifiers.contains(.shift),
           !modifiers.contains(.option),
           !modifiers.contains(.control) {
            if canSubmit() { onSubmit(modifiers.contains(.command)) }
            return
        }
        super.keyDown(with: event)
    }
    override func validateUserInterfaceItem(_ item: NSValidatedUserInterfaceItem) -> Bool {
        if item.action == #selector(NSText.paste(_:)), hubPasteboardHasAttachments() { return true }
        return super.validateUserInterfaceItem(item)
    }
    override func paste(_ sender: Any?) {
        if let onPasteAttachments, let (urls, images) = hubExtractPasteboardAttachments() {
            onPasteAttachments(urls, images, selectedRange().location)
            return
        }
        if let onPasteText,
           let plainText = NSPasteboard.general.string(forType: .string),
           !plainText.isEmpty,
           onPasteText(plainText) {
            return
        }
        super.paste(sender)
    }
}
#else
private struct HubIOSComposerText: UIViewRepresentable {
    @Binding var text: String
    @Binding var pendingCursorOffset: Int?
    var font: UIFont; var color: UIColor; var focusTrigger: Int; var minHeight: CGFloat; var maxHeight: CGFloat; var canAcceptTab: () -> Bool; var onAcceptTab: () -> Void; var canDismissEscape: () -> Bool; var onDismissEscape: () -> Void; var canSubmit: () -> Bool; var onSubmit: (Bool) -> Void; var onPasteAttachments: (([URL], [HubPasteboardImageInput], Int?) -> Void)?; var onPasteText: ((String) -> Bool)?; var onMarkedTextChange: (Bool) -> Void; var onFocusChange: ((Bool) -> Void)?; var isUnfocusedLongPressEnabled: (() -> Bool)?; var onUnfocusedLongPressStart: (() -> Void)?; var onUnfocusedLongPressDrag: ((CGFloat) -> Void)?; var onUnfocusedLongPressEnd: ((CGFloat, Bool) -> Void)?; var onHeightChange: (CGFloat) -> Void
    final class Coordinator { var lastFocusTrigger: Int = 0; var lastColor: UIColor? = nil }
    func makeCoordinator() -> Coordinator { Coordinator() }; func makeUIView(context: Context) -> HubUIComposerContainer { HubUIComposerContainer() }
    func updateUIView(_ container: HubUIComposerContainer, context: Context) {
        let boundsChanged = abs(container.minHeight - minHeight) > 0.5 || abs(container.maxHeight - maxHeight) > 0.5
        container.minHeight = minHeight; container.maxHeight = maxHeight; container.onHeightChange = onHeightChange; container.onMarkedTextChange = onMarkedTextChange
        container.onFocusChange = onFocusChange
        container.isUnfocusedLongPressEnabled = isUnfocusedLongPressEnabled
        container.onUnfocusedLongPressStart = onUnfocusedLongPressStart
        container.onUnfocusedLongPressDrag = onUnfocusedLongPressDrag
        container.onUnfocusedLongPressEnd = onUnfocusedLongPressEnd
        container.onTextChange = { next in
            if text != next { text = next }
        }
        let tv = container.textView; tv.canAcceptTab = canAcceptTab; tv.onAcceptTab = onAcceptTab; tv.canDismissEscape = canDismissEscape; tv.onDismissEscape = onDismissEscape; tv.canSubmit = canSubmit; tv.onSubmit = onSubmit; tv.onPasteAttachments = onPasteAttachments; tv.onPasteText = onPasteText
        let composing = tv.markedTextRange != nil
        var fontChanged = false
        var textChanged = false
        if !composing {
            fontChanged = tv.font != font
            if fontChanged { tv.font = font }
            if context.coordinator.lastColor != color {
                context.coordinator.lastColor = color
                tv.textColor = color
            }
            if tv.text != text {
                tv.text = text; textChanged = true; let len = (text as NSString).length; let desired: Int
                if let req = pendingCursorOffset {
                    desired = max(0, min(req, len))
                    DispatchQueue.main.async {
                        if pendingCursorOffset == req { pendingCursorOffset = nil }
                    }
                } else { desired = len }
                let range = NSRange(location: desired, length: 0)
                tv.selectedRange = range
                tv.scrollRangeToVisible(range)
            } else if let req = pendingCursorOffset {
                let len = (tv.text as NSString).length; let clamped = max(0, min(req, len)); let range = NSRange(location: clamped, length: 0); tv.selectedRange = range; tv.scrollRangeToVisible(range)
                DispatchQueue.main.async {
                    if pendingCursorOffset == req { pendingCursorOffset = nil }
                }
            }
        }
        container.syncMarkedTextState(async: true)
        if fontChanged || textChanged || boundsChanged || !container.hasMeasuredHeight {
            container.recomputeHeight(async: true)
        }
        if focusTrigger != context.coordinator.lastFocusTrigger {
            context.coordinator.lastFocusTrigger = focusTrigger
            DispatchQueue.main.async {
                if !tv.isFirstResponder { _ = tv.becomeFirstResponder() }
            }
        }
    }
}
final class HubUIComposerContainer: UIView, UITextViewDelegate, UIGestureRecognizerDelegate {
    let textView = HubUIComposerTextView(usingTextLayoutManager: false)
    var onHeightChange: ((CGFloat) -> Void)?; var onTextChange: ((String) -> Void)?; var onFocusChange: ((Bool) -> Void)?; var onMarkedTextChange: ((Bool) -> Void)?
    var isUnfocusedLongPressEnabled: (() -> Bool)?; var onUnfocusedLongPressStart: (() -> Void)?; var onUnfocusedLongPressDrag: ((CGFloat) -> Void)?; var onUnfocusedLongPressEnd: ((CGFloat, Bool) -> Void)?
    var minHeight: CGFloat = composerControlHeight; var maxHeight: CGFloat = hubComposerMaxInputHeight; private var lastHeight: CGFloat = 0; private var lastMeasuredWidth: CGFloat = 0; private var lastMeasuredLen: Int = -1; private var lastMeasuredText: String = ""; private var lastMeasuredFont: UIFont? = nil; private var lastReportedMarkedText: Bool = false
    private var unfocusedLongPress: UILongPressGestureRecognizer?
    private var longPressStartY: CGFloat = 0
    var hasMeasuredHeight: Bool { lastHeight > 0 }
    init() {
        super.init(frame: .zero)
        textView.translatesAutoresizingMaskIntoConstraints = false
        addSubview(textView)
        NSLayoutConstraint.activate([textView.leadingAnchor.constraint(equalTo: leadingAnchor), textView.trailingAnchor.constraint(equalTo: trailingAnchor), textView.topAnchor.constraint(equalTo: topAnchor), textView.bottomAnchor.constraint(equalTo: bottomAnchor)])
        textView.delegate = self; textView.onCompositionChange = { [weak self] in self?.handleCompositionChange() }; textView.isScrollEnabled = false; textView.backgroundColor = .clear; textView.textContainer.lineFragmentPadding = 0; textView.textContainerInset = UIEdgeInsets(top: HubComposerTextMetrics.textTopInset, left: HubComposerTextMetrics.textLeadingInset, bottom: HubComposerTextMetrics.textBottomInset, right: HubComposerTextMetrics.textTrailingInset)
        let lp = UILongPressGestureRecognizer(target: self, action: #selector(handleUnfocusedLongPress(_:)))
        lp.minimumPressDuration = 0.16
        lp.allowableMovement = 14
        lp.cancelsTouchesInView = true
        lp.delegate = self
        addGestureRecognizer(lp)
        unfocusedLongPress = lp
    }
    required init?(coder: NSCoder) { fatalError("init(coder:) is not supported") }
    override func gestureRecognizerShouldBegin(_ gestureRecognizer: UIGestureRecognizer) -> Bool {
        if gestureRecognizer === unfocusedLongPress {
            guard !textView.isFirstResponder else { return false }
            return isUnfocusedLongPressEnabled?() == true
        }
        return super.gestureRecognizerShouldBegin(gestureRecognizer)
    }
    func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith otherGestureRecognizer: UIGestureRecognizer) -> Bool {
        if gestureRecognizer === unfocusedLongPress { return false }
        return false
    }
    func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldBeRequiredToFailBy otherGestureRecognizer: UIGestureRecognizer) -> Bool {
        guard gestureRecognizer === unfocusedLongPress,
              !textView.isFirstResponder,
              isUnfocusedLongPressEnabled?() == true else { return false }
        return otherGestureRecognizer.view?.isDescendant(of: textView) == true
    }
    @objc private func handleUnfocusedLongPress(_ gr: UILongPressGestureRecognizer) {
        let loc = gr.location(in: window ?? self)
        switch gr.state {
        case .began:
            longPressStartY = loc.y
            onUnfocusedLongPressStart?()
        case .changed:
            onUnfocusedLongPressDrag?(loc.y - longPressStartY)
        case .ended:
            onUnfocusedLongPressEnd?(loc.y - longPressStartY, false)
        case .cancelled, .failed:
            onUnfocusedLongPressEnd?(loc.y - longPressStartY, true)
        default:
            break
        }
    }
    override func layoutSubviews() {
        super.layoutSubviews()
        recomputeHeight(async: true)
    }
    func recomputeHeight(async: Bool = false) {
        let strLen = textView.textStorage.length; let width = bounds.width > 1 ? bounds.width : (window?.bounds.width ?? UIScreen.main.bounds.width); let curFont = textView.font
        let sameGeometry = abs(width - lastMeasuredWidth) <= 0.5 && curFont == lastMeasuredFont
        if lastHeight > 0 && sameGeometry {
            if textView.isScrollEnabled && lastHeight >= maxHeight - 0.5 && (strLen >= lastMeasuredLen || strLen > 600) {
                lastMeasuredLen = strLen
                return
            }
            if strLen == lastMeasuredLen && !lastMeasuredText.isEmpty && (textView.text ?? "") == lastMeasuredText { return }
        }
        lastMeasuredWidth = width; lastMeasuredLen = strLen; lastMeasuredFont = curFont
        let fit = textView.sizeThatFits(CGSize(width: width, height: .greatestFiniteMagnitude)); let singleLine = ceil((textView.font?.lineHeight ?? 20) + textView.textContainerInset.top + textView.textContainerInset.bottom); let needed = max(fit.height, singleLine); let capped = needed > maxHeight
        lastMeasuredText = capped ? "" : (textView.text ?? "")
        let wasCapped = textView.isScrollEnabled
        if textView.isScrollEnabled != capped { textView.isScrollEnabled = capped }
        if capped && !wasCapped {
            DispatchQueue.main.async { [weak self] in
                guard let self, self.textView.isScrollEnabled else { return }
                self.textView.scrollRangeToVisible(self.textView.selectedRange)
            }
        }
        let h = min(max(needed, minHeight), maxHeight)
        if abs(h - lastHeight) > 0.5 {
            lastHeight = h
            if async {
                DispatchQueue.main.async { [weak self] in self?.onHeightChange?(h) }
            } else { onHeightChange?(h) }
        }
    }
    func syncMarkedTextState(async: Bool = false) {
        let hasMarked = textView.markedTextRange.map { !$0.isEmpty } ?? false
        guard hasMarked != lastReportedMarkedText else { return }
        lastReportedMarkedText = hasMarked
        if async {
            DispatchQueue.main.async { [weak self] in self?.onMarkedTextChange?(hasMarked) }
        } else { onMarkedTextChange?(hasMarked) }
    }
    func handleCompositionChange() {
        syncMarkedTextState(async: false)
        if textView.markedTextRange == nil {
            onTextChange?(textView.text ?? "")
        }
        recomputeHeight(async: false)
    }
    func textViewDidChange(_ textView: UITextView) {
        syncMarkedTextState(async: false)
        onTextChange?(textView.text)
        recomputeHeight(async: false)
    }
    func textViewDidBeginEditing(_ textView: UITextView) {
        onFocusChange?(true)
    }
    func textViewDidEndEditing(_ textView: UITextView) {
        syncMarkedTextState(async: false)
        onFocusChange?(false)
    }
}
final class HubUIComposerTextView: UITextView {
    var canAcceptTab: () -> Bool = { false }; var onAcceptTab: () -> Void = {}
    var canDismissEscape: () -> Bool = { false }; var onDismissEscape: () -> Void = {}
    var canSubmit: () -> Bool = { false }; var onSubmit: (Bool) -> Void = { _ in }
    var onPasteAttachments: (([URL], [HubPasteboardImageInput], Int?) -> Void)?
    var onPasteText: ((String) -> Bool)?
    var onCompositionChange: (() -> Void)?
    override func setMarkedText(_ markedText: String?, selectedRange: NSRange) {
        super.setMarkedText(markedText, selectedRange: selectedRange)
        onCompositionChange?()
    }
    override func unmarkText() {
        super.unmarkText()
        onCompositionChange?()
    }
    override func insertText(_ text: String) {
        super.insertText(text)
        onCompositionChange?()
    }
    override func resignFirstResponder() -> Bool {
        let result = super.resignFirstResponder()
        onCompositionChange?()
        return result
    }
    private static let composerKeyCommands: [UIKeyCommand] = {
        let sendCmd = UIKeyCommand(input: "\r", modifierFlags: .command, action: #selector(handleCmdReturn))
        sendCmd.wantsPriorityOverSystemBehavior = true
        let altSendCmd = UIKeyCommand(input: "\r", modifierFlags: [.command, .alternate], action: #selector(handleAltCmdReturn))
        altSendCmd.wantsPriorityOverSystemBehavior = true
        return [sendCmd, altSendCmd]
    }()
    private static let tabAcceptKeyCommand: UIKeyCommand = {
        let cmd = UIKeyCommand(input: "\t", modifierFlags: [], action: #selector(handleTabAccept))
        cmd.wantsPriorityOverSystemBehavior = true
        return cmd
    }()
    private static let escapeDismissKeyCommand: UIKeyCommand = {
        let cmd = UIKeyCommand(input: UIKeyCommand.inputEscape, modifierFlags: [], action: #selector(handleEscapeDismiss))
        cmd.wantsPriorityOverSystemBehavior = true
        return cmd
    }()
    override var keyCommands: [UIKeyCommand]? {
        var extra = markedTextRange == nil ? Self.composerKeyCommands : []
        if markedTextRange == nil && canAcceptTab() {
            extra.append(Self.tabAcceptKeyCommand)
        }
        if markedTextRange == nil && canDismissEscape() {
            extra.append(Self.escapeDismissKeyCommand)
        }
        if let base = super.keyCommands, !base.isEmpty {
            return base + extra
        }
        return extra
    }
    @objc private func handleTabAccept() {
        guard markedTextRange == nil, canAcceptTab() else { return }
        onAcceptTab()
    }
    @objc private func handleEscapeDismiss() {
        guard markedTextRange == nil, canDismissEscape() else { return }
        onDismissEscape()
    }
    @objc private func handleCmdReturn() {
        guard markedTextRange == nil else { return }
        if canSubmit() { onSubmit(false) }
    }
    @objc private func handleAltCmdReturn() {
        guard markedTextRange == nil else { return }
        if canSubmit() { onSubmit(true) }
    }
    override func canPerformAction(_ action: Selector, withSender sender: Any?) -> Bool {
        if action == #selector(UIResponderStandardEditActions.paste(_:)), isFirstResponder, hubPasteboardHasAttachments() { return true }
        return super.canPerformAction(action, withSender: sender)
    }
    override func paste(_ sender: Any?) {
        if let onPasteAttachments, let (urls, images) = hubExtractPasteboardAttachments() {
            onPasteAttachments(urls, images, selectedRange.location)
            return
        }
        if let onPasteText,
           let plainText = UIPasteboard.general.string,
           !plainText.isEmpty,
           onPasteText(plainText) {
            return
        }
        super.paste(sender)
    }
}
#endif
#if canImport(AppKit)
private struct MacCommandModifierTracker: ViewModifier {
    @Binding var isHeld: Bool; @State private var monitor: Any? = nil
    func body(content: Content) -> some View {
        content
            .onAppear {
                guard monitor == nil else { return }
                monitor = NSEvent.addLocalMonitorForEvents(matching: .flagsChanged) { event in
                    let held = event.modifierFlags.contains(.command)
                    if held != isHeld {
                        Task { @MainActor in
                            isHeld = held
                        }
                    }
                    return event
                }
            }
            .onDisappear {
                if let m = monitor {
                    NSEvent.removeMonitor(m)
                    monitor = nil
                }
                isHeld = false
            }
    }
}
#endif
#if os(iOS)
struct ShareSheet: UIViewControllerRepresentable {
    var items: [Any]
    func makeUIViewController(context: Context) -> UIActivityViewController {
        let vc = UIActivityViewController(activityItems: items, applicationActivities: nil)
        if let pop = vc.popoverPresentationController {
            let scene = UIApplication.shared.connectedScenes
                .compactMap { $0 as? UIWindowScene }
                .first { $0.activationState == .foregroundActive } ?? (UIApplication.shared.connectedScenes.first as? UIWindowScene)
            if let win = scene?.windows.first(where: { $0.isKeyWindow }) ?? scene?.windows.first { pop.sourceView = win; let y = win.safeAreaInsets.top + 88; pop.sourceRect = CGRect(x: max(20, win.bounds.maxX - 88), y: y, width: 1, height: 1); pop.permittedArrowDirections = .any }
        }
        return vc
    }
    func updateUIViewController(_ uiViewController: UIActivityViewController, context: Context) {}
}
#endif
struct HubExportedFileItem: Identifiable {
    let id = UUID()
    let url: URL
}
@MainActor
func hubExportOrPrepareFileShare(data: Data, fileId: String, filename: String) throws -> HubExportedFileItem? {
    let safeId = sanitizeTempFileName(fileId, fallback: UUID().uuidString)
    let fname = sanitizeTempFileName(filename, fallback: safeId)
    #if os(macOS)
    let panel = NSSavePanel()
    panel.nameFieldStringValue = fname
    if panel.runModal() == .OK, let dst = panel.url {
        try data.write(to: dst, options: .atomic)
    }
    return nil
    #else
    let dir = FileManager.default.temporaryDirectory.appendingPathComponent("pebble-files-\(safeId)", isDirectory: true)
    try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
    let dst = dir.appendingPathComponent(fname, isDirectory: false)
    guard dst.standardizedFileURL.path.hasPrefix(dir.standardizedFileURL.path + "/") else {
        throw HubError(message: L.t("downloadFailed"))
    }
    try data.write(to: dst, options: .atomic)
    return HubExportedFileItem(url: dst)
    #endif
}
extension View {
    @ViewBuilder
    func hubFileShareSheet(_ item: Binding<HubExportedFileItem?>) -> some View {
        #if os(iOS)
        self.sheet(item: item) { exported in
            ShareSheet(items: [exported.url])
        }
        #else
        self
        #endif
    }
}
enum DesktopHapticKind {
    case tap
    case rightClick
    case dragStart
    case selection
}
@MainActor func platformTriggerDesktopHaptic(_ kind: DesktopHapticKind) {
    #if os(iOS)
    switch kind {
    case .tap: UIImpactFeedbackGenerator(style: .light).impactOccurred()
    case .rightClick: UIImpactFeedbackGenerator(style: .medium).impactOccurred()
    case .dragStart: UIImpactFeedbackGenerator(style: .rigid).impactOccurred()
    case .selection: UISelectionFeedbackGenerator().selectionChanged()
    }
    #endif
}
@MainActor func pebbleTriggerDesktopHaptic(_ kind: DesktopHapticKind) {
    platformTriggerDesktopHaptic(kind)
}
#if os(iOS)
private final class BackspaceDetectingUITextField: UITextField {
    var onEmptyBackspace: (() -> Void)?
    override func deleteBackward() {
        let isEmpty = (text ?? "").isEmpty && markedTextRange == nil
        super.deleteBackward()
        if isEmpty { onEmptyBackspace?() }
    }
}
struct DesktopBackspaceTextField: UIViewRepresentable {
    let placeholder: String; @Binding var text: String; @Binding var isFocused: Bool; let textColor: Color; let onSubmit: () -> Void; let onEmptyBackspace: () -> Void; func makeCoordinator() -> Coordinator { Coordinator(self) }
    func makeUIView(context: Context) -> UITextField {
        let tf = BackspaceDetectingUITextField(); tf.delegate = context.coordinator; tf.borderStyle = .none; tf.backgroundColor = .clear; tf.font = AppFont.platformFont(.body); tf.adjustsFontForContentSizeCategory = true; tf.textColor = UIColor(textColor); tf.tintColor = UIColor(textColor); tf.returnKeyType = .send; tf.autocorrectionType = .no; tf.autocapitalizationType = .none; tf.spellCheckingType = .no; tf.attributedPlaceholder = NSAttributedString(string: placeholder, attributes: [.foregroundColor: UIColor(textColor).withAlphaComponent(0.55)])
        tf.onEmptyBackspace = { [weak coord = context.coordinator] in
            coord?.parent.onEmptyBackspace()
        }
        tf.addTarget(context.coordinator, action: #selector(Coordinator.textChanged(_:)), for: .editingChanged)
        tf.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        tf.setContentHuggingPriority(.defaultLow, for: .horizontal)
        tf.setContentCompressionResistancePriority(.required, for: .vertical)
        tf.setContentHuggingPriority(.required, for: .vertical)
        return tf
    }
    func sizeThatFits(_ proposal: ProposedViewSize, uiView: UITextField, context: Context) -> CGSize? { let intrinsic = uiView.intrinsicContentSize; let width = proposal.width ?? max(120, intrinsic.width); let height = max(24, ceil(intrinsic.height)); return CGSize(width: width, height: height) }
    func updateUIView(_ uiView: UITextField, context: Context) {
        context.coordinator.parent = self
        if let btf = uiView as? BackspaceDetectingUITextField {
            btf.onEmptyBackspace = { [weak coord = context.coordinator] in
                coord?.parent.onEmptyBackspace()
            }
        }
        if uiView.markedTextRange == nil, (uiView.text ?? "") != text { uiView.text = text }
        uiView.textColor = UIColor(textColor); uiView.tintColor = UIColor(textColor); uiView.attributedPlaceholder = NSAttributedString(string: placeholder, attributes: [.foregroundColor: UIColor(textColor).withAlphaComponent(0.55)])
        if isFocused && !uiView.isFirstResponder {
            DispatchQueue.main.async {
                if self.isFocused && !uiView.isFirstResponder && uiView.window != nil { uiView.becomeFirstResponder() }
            }
        } else if !isFocused && uiView.isFirstResponder {
            DispatchQueue.main.async {
                if !self.isFocused && uiView.isFirstResponder { uiView.resignFirstResponder() }
            }
        }
    }
    final class Coordinator: NSObject, UITextFieldDelegate {
    var parent: DesktopBackspaceTextField
        init(_ parent: DesktopBackspaceTextField) { self.parent = parent }
        @objc func textChanged(_ sender: UITextField) {
            let next = sender.text ?? ""
            if parent.text != next { parent.text = next }
        }
        func textFieldDidBeginEditing(_ textField: UITextField) {
            if !parent.isFocused {
                DispatchQueue.main.async { self.parent.isFocused = true }
            }
        }
        func textFieldDidEndEditing(_ textField: UITextField) {
            if parent.isFocused {
                DispatchQueue.main.async { self.parent.isFocused = false }
            }
        }
        func textFieldShouldReturn(_ textField: UITextField) -> Bool {
            parent.onSubmit()
            return false
        }
    }
}
#else
struct DesktopBackspaceTextField: View {
    let placeholder: String; @Binding var text: String; @Binding var isFocused: Bool; let textColor: Color; let onSubmit: () -> Void; let onEmptyBackspace: () -> Void; @FocusState private var localFocused: Bool
    var body: some View {
        TextField(placeholder, text: $text).textFieldStyle(.plain).font(AppFont.font(.body)).foregroundStyle(textColor).focused($localFocused)
            .onSubmit { onSubmit() }
            .onKeyPress(.delete) {
                guard text.isEmpty else { return .ignored }
                onEmptyBackspace()
                return .handled
            }.onChange(of: isFocused) { _, next in
                if localFocused != next { localFocused = next }
            }.onChange(of: localFocused) { _, next in
                if isFocused != next { isFocused = next }
            }
            .onAppear {
                if isFocused { localFocused = true }
            }
    }
}
#endif

@Observable
final class HubStageSidebarMotionState {
    var velocity: CGFloat = 0
    var isDragging: Bool = false
    let isEnabled: Bool
    init(isEnabled: Bool = false) { self.isEnabled = isEnabled }
    static let idle = HubStageSidebarMotionState(isEnabled: false)
    static func liveForPlatform() -> HubStageSidebarMotionState {
        #if os(macOS)
        return HubStageSidebarMotionState(isEnabled: true)
        #else
        return HubStageSidebarMotionState(isEnabled: false)
        #endif
    }
}

private struct HubStageSidebarMotionStateKey: EnvironmentKey {
    static let defaultValue: HubStageSidebarMotionState = .idle
}

extension EnvironmentValues {
    var hubStageSidebarMotion: HubStageSidebarMotionState {
        get { self[HubStageSidebarMotionStateKey.self] }
        set { self[HubStageSidebarMotionStateKey.self] = newValue }
    }
}

struct HubStageSplitContainer<Sidebar: View, Detail: View>: View {
    @Binding var columnVisibility: NavigationSplitViewVisibility
    var sidebarBackground: Color
    var dividerColor: Color
    var accentColor: Color
    var onSidebarWidthChange: ((CGFloat) -> Void)? = nil
    @ViewBuilder var sidebar: () -> Sidebar
    @ViewBuilder var detail: () -> Detail

    #if os(macOS)
    private let bounds = HubSplitColumnLayout.stageChat
    private var minWidth: CGFloat { bounds.minWidth }
    private var idealWidth: CGFloat { bounds.idealWidth }
    private var maxWidth: CGFloat { bounds.maxWidth }
    private let rubberBandCoefficient: CGFloat = 0.32
    private var collapseThreshold: CGFloat { bounds.collapseThreshold }
    private var springAnimation: Animation { .spring(response: 0.30, dampingFraction: 0.80) }

    @State private var sidebarWidth: CGFloat = HubSplitColumnLayout.stageChat.idealWidth
    @State private var lastOpenWidth: CGFloat = HubSplitColumnLayout.stageChat.idealWidth
    @State private var dragStartWidth: CGFloat? = nil
    @State private var lastDragX: CGFloat = 0
    @State private var lastDragTime: TimeInterval = 0
    @State private var smoothedVelocity: CGFloat = 0
    @State private var isDraggingSplitter = false
    @State private var isHoveringSplitter = false
    @State private var isRubberBanding = false
    @State private var collapseArmed = false
    @State private var motionState = HubStageSidebarMotionState()

    private func rubberBand(_ offset: CGFloat, dimension: CGFloat) -> CGFloat {
        let absOff = abs(offset)
        let res = (absOff * dimension * rubberBandCoefficient) / (dimension + rubberBandCoefficient * absOff)
        return (offset < 0 ? -1 : 1) * res
    }

    private func visualWidth(for rawWidth: CGFloat) -> CGFloat {
        if rawWidth > maxWidth {
            return maxWidth + rubberBand(rawWidth - maxWidth, dimension: 180)
        }
        if rawWidth < minWidth {
            return max(0, minWidth + rubberBand(rawWidth - minWidth, dimension: 220))
        }
        return rawWidth
    }

    private func updateCursor(_ active: Bool) {
        if active {
            NSCursor.resizeLeftRight.push()
        } else {
            NSCursor.pop()
        }
    }

    private func handleDragChanged(_ value: DragGesture.Value, fromCollapsedEdge: Bool) {
        let now = Date.timeIntervalSinceReferenceDate
        if dragStartWidth == nil {
            dragStartWidth = fromCollapsedEdge ? 0 : sidebarWidth
            lastDragX = value.location.x
            lastDragTime = now
            smoothedVelocity = 0
            isDraggingSplitter = true
            motionState.isDragging = true
            if fromCollapsedEdge && columnVisibility == .detailOnly {
                columnVisibility = .all
            }
        } else {
            let dt = max(0.004, now - lastDragTime)
            let instVel = (value.location.x - lastDragX) / CGFloat(dt)
            smoothedVelocity = smoothedVelocity * 0.65 + instVel * 0.35
            lastDragX = value.location.x
            lastDragTime = now
        }

        let startW = dragStartWidth ?? idealWidth
        let rawW = startW + value.translation.width
        let visW = visualWidth(for: rawW)

        sidebarWidth = visW
        isRubberBanding = rawW > maxWidth || rawW < minWidth
        collapseArmed = visW <= collapseThreshold
        motionState.velocity = smoothedVelocity
    }

    private func handleDragEnded() {
        let vel = smoothedVelocity
        dragStartWidth = nil
        isDraggingSplitter = false
        isRubberBanding = false
        collapseArmed = false

        let action = bounds.resolveDragRelease(width: sidebarWidth, velocity: vel)
        withAnimation(springAnimation) {
            switch action {
            case .collapse:
                columnVisibility = .detailOnly
                sidebarWidth = 0
            case .snapToMin(let target):
                columnVisibility = .all
                lastOpenWidth = target
                sidebarWidth = target
                SplitColumnWidthStore.shared.saveWidth(target, for: bounds)
            case .snapToMax(let target):
                columnVisibility = .all
                lastOpenWidth = target
                sidebarWidth = target
                SplitColumnWidthStore.shared.saveWidth(target, for: bounds)
            case .settle(let target):
                columnVisibility = .all
                lastOpenWidth = target
                sidebarWidth = target
                SplitColumnWidthStore.shared.saveWidth(target, for: bounds)
            }
        }

        withAnimation(.spring(response: 0.22, dampingFraction: 0.92)) {
            motionState.velocity = 0
            motionState.isDragging = false
        }
    }
    #endif

    var body: some View {
        #if os(macOS)
        HStack(spacing: 0) {
            if sidebarWidth > 0.5 || columnVisibility != .detailOnly {
                let clampedW = max(0, sidebarWidth)
                let contentW = max(clampedW, minWidth)
                let collapseOpacity: Double = clampedW < 140 ? Double(max(0, clampedW / 140)) : 1
                sidebar()
                    .environment(\.hubStageSidebarMotion, motionState)
                    .frame(width: contentW, alignment: .trailing)
                    .frame(maxHeight: .infinity)
                    .background(sidebarBackground)
                    .frame(width: clampedW, alignment: .trailing)
                    .clipped()
                    .opacity(collapseOpacity)
            }

            detail()
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .overlay(alignment: .leading) {
                    if columnVisibility == .detailOnly && !isDraggingSplitter && sidebarWidth < 2 {
                        Color.clear
                            .frame(width: 8)
                            .contentShape(Rectangle())
                            .onHover { hovering in updateCursor(hovering) }
                            .gesture(
                                DragGesture(minimumDistance: 2, coordinateSpace: .global)
                                    .onChanged { handleDragChanged($0, fromCollapsedEdge: true) }
                                    .onEnded { _ in handleDragEnded() }
                            )
                            .onTapGesture {
                                withAnimation(springAnimation) {
                                    columnVisibility = .all
                                    sidebarWidth = max(minWidth, min(maxWidth, lastOpenWidth))
                                }
                            }
                    } else {
                        ZStack {
                            Rectangle()
                                .fill(isDraggingSplitter ? accentColor.opacity(0.45) : dividerColor)
                                .frame(width: isDraggingSplitter ? 2 : 1)
                            Capsule()
                                .fill(
                                    collapseArmed
                                        ? Color.red.opacity(0.85)
                                        : (isRubberBanding
                                            ? Color.orange.opacity(0.85)
                                            : (isDraggingSplitter || isHoveringSplitter ? accentColor : Color.primary.opacity(0.18)))
                                )
                                .frame(
                                    width: isDraggingSplitter || isHoveringSplitter ? 4 : 3,
                                    height: collapseArmed ? 64 : (isDraggingSplitter || isHoveringSplitter ? 50 : 32)
                                )
                                .opacity(isDraggingSplitter || isHoveringSplitter ? 0.95 : 0.0)
                                .animation(.spring(response: 0.22, dampingFraction: 0.80), value: isHoveringSplitter)
                                .animation(.spring(response: 0.22, dampingFraction: 0.80), value: isDraggingSplitter)
                                .animation(.spring(response: 0.22, dampingFraction: 0.80), value: collapseArmed)
                        }
                        .frame(width: 10)
                        .frame(maxHeight: .infinity)
                        .contentShape(Rectangle())
                        .offset(x: -5)
                        .onHover { hovering in
                            if hovering != isHoveringSplitter {
                                isHoveringSplitter = hovering
                                updateCursor(hovering)
                            }
                        }
                        .gesture(
                            DragGesture(minimumDistance: 1, coordinateSpace: .global)
                                .onChanged { handleDragChanged($0, fromCollapsedEdge: false) }
                                .onEnded { _ in handleDragEnded() }
                        )
                    }
                }
        }
        .onAppear {
            let saved = SplitColumnWidthStore.shared.loadWidth(for: bounds)
            let initial = bounds.resolvedInitialWidth(saved: saved)
            sidebarWidth = columnVisibility == .detailOnly ? 0 : initial
            lastOpenWidth = initial
            onSidebarWidthChange?(sidebarWidth)
        }
        .onChange(of: sidebarWidth) { _, next in
            onSidebarWidthChange?(next)
        }
        .onChange(of: columnVisibility) { _, next in
            guard !isDraggingSplitter else { return }
            withAnimation(springAnimation) {
                if next == .detailOnly {
                    if sidebarWidth >= minWidth { lastOpenWidth = min(maxWidth, sidebarWidth) }
                    sidebarWidth = 0
                } else {
                    sidebarWidth = max(minWidth, min(maxWidth, lastOpenWidth))
                }
            }
        }
        #else
        NavigationSplitView(columnVisibility: $columnVisibility) {
            sidebar()
        } detail: {
            detail()
        }
        .navigationSplitViewStyle(.balanced)
        #endif
    }
}

#if os(macOS)
private final class MacNativeElasticSplitCoordinatorView: NSView {
    var boundsPolicy: SplitColumnBounds = HubSplitColumnLayout.stageChat
    var velocitySign: CGFloat = 1
    var motionState: HubStageSidebarMotionState = .idle
    var onRequestCollapse: (() -> Void)?
    var isCollapsed: Bool = false {
        didSet {
            if oldValue && !isCollapsed {
                DispatchQueue.main.asyncAfter(deadline: .now() + 0.06) { [weak self] in
                    self?.ensureWidthWithinBoundsAfterExpand()
                }
            }
        }
    }

    private weak var splitView: NSSplitView?
    private weak var targetScrollView: NSScrollView?
    private var resizeObserver: NSObjectProtocol?
    private var docFrameObserver: NSObjectProtocol?
    private var liveScrollObserver: NSObjectProtocol?
    private var mouseDownMonitor: Any?
    private var mouseUpMonitor: Any?
    private var isDividerMouseDown = false
    private var isDragging = false
    private var hasAppliedInitialWidth = false
    private var pendingRestEnforcement = false
    private var lastWidth: CGFloat = 0
    private var lastTime: TimeInterval = 0
    private var smoothedVelocity: CGFloat = 0
    private var lastAppliedLagX: CGFloat = 0
    private var lastAppliedStretchX: CGFloat = 0
    private var scrollAnchorActive = false
    private var lastAnchoredDocHeight: CGFloat = 0
    private var scrollAnchorReleaseToken: UInt64 = 0
    private var isRestoringScrollAnchor = false

    private var springDisplayLink: CADisplayLink?
    private var isSpringRunning = false
    private var isApplyingSpring = false
    private var springStartTime: TimeInterval = 0
    private var springTarget: CGFloat = 0
    private var springMinBound: CGFloat = 160
    private var springMaxBound: CGFloat = 524
    private var springA: CGFloat = 0
    private var springB: CGFloat = 0
    private let springResponse: Double = 0.34
    private let springDamping: Double = 0.72

    private var minWidth: CGFloat { boundsPolicy.minWidth }
    private var maxWidth: CGFloat { boundsPolicy.effectiveMaxWidth(containerWidth: splitView?.bounds.width ?? 0) }
    private var hardMinWidth: CGFloat { boundsPolicy.dragHardMinWidth }
    private var hardMaxWidth: CGFloat { boundsPolicy.dragHardMaxWidth }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        if window != nil {
            attachToSplitViewIfNeeded()
        } else {
            detach()
        }
    }

    deinit {
        detach()
    }

    private func detach() {
        cancelSpring(resetMotion: false)
        clearScrollAnchor()
        if let obs = resizeObserver {
            NotificationCenter.default.removeObserver(obs)
            resizeObserver = nil
        }
        if let mon = mouseDownMonitor {
            NSEvent.removeMonitor(mon)
            mouseDownMonitor = nil
        }
        if let mon = mouseUpMonitor {
            NSEvent.removeMonitor(mon)
            mouseUpMonitor = nil
        }
        splitView = nil
        isDividerMouseDown = false
        isDragging = false
        hasAppliedInitialWidth = false
        pendingRestEnforcement = false
    }

    private func attachToSplitViewIfNeeded() {
        var cur: NSView? = superview
        var found: NSSplitView?
        while let v = cur {
            if let sv = v as? NSSplitView, sv.isVertical, sv.arrangedSubviews.count >= 2 {
                found = sv
                break
            }
            cur = v.superview
        }
        guard let sv = found else {
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) { [weak self] in
                guard let self, self.window != nil, self.splitView == nil else { return }
                self.attachToSplitViewIfNeeded()
            }
            return
        }
        guard splitView !== sv else { return }
        detach()
        splitView = sv
        hasAppliedInitialWidth = false
        pendingRestEnforcement = false
        syncSplitItemBounds(allowElasticOverpull: false)
        if let first = sv.arrangedSubviews.first {
            lastWidth = first.frame.width
        }
        resizeObserver = NotificationCenter.default.addObserver(
            forName: NSSplitView.didResizeSubviewsNotification,
            object: sv,
            queue: .main
        ) { [weak self] _ in
            self?.handleSplitDidResize()
        }
        mouseDownMonitor = NSEvent.addLocalMonitorForEvents(matching: [.leftMouseDown]) { [weak self] event in
            self?.handleMouseDown(event)
            return event
        }
        mouseUpMonitor = NSEvent.addLocalMonitorForEvents(matching: [.leftMouseUp]) { [weak self] event in
            self?.handleMouseUp()
            return event
        }
        // Defer setPosition off the current AppKit layout pass to avoid layout recursion,
        // and verify once more after SwiftUI NavigationSplitView toolbar/layout settles.
        scheduleRestingWidthEnforcement()
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.08) { [weak self] in
            self?.scheduleRestingWidthEnforcement()
        }
    }

    private func scheduleRestingWidthEnforcement() {
        guard !pendingRestEnforcement else { return }
        pendingRestEnforcement = true
        DispatchQueue.main.async { [weak self] in
            guard let self else { return }
            self.pendingRestEnforcement = false
            self.applyInitialWidthIfNeeded()
            self.enforceRestingWidthIfNeeded()
        }
    }

    func syncSplitItemBounds(allowElasticOverpull: Bool? = nil) {
        guard let sv = splitView,
              let svc = sv.delegate as? NSSplitViewController,
              let item = svc.splitViewItems.first else { return }
        let elastic = allowElasticOverpull ?? (isDividerMouseDown || isDragging || isSpringRunning)
        let targetMin = elastic ? hardMinWidth : boundsPolicy.minWidth
        let targetMax = elastic ? hardMaxWidth : boundsPolicy.maxWidth
        if abs(item.minimumThickness - targetMin) > 0.5 {
            item.minimumThickness = targetMin
        }
        if abs(item.maximumThickness - targetMax) > 0.5 {
            item.maximumThickness = targetMax
        }
        if boundsPolicy.detailMinWidth > 0, svc.splitViewItems.count >= 2 {
            let detailItem = svc.splitViewItems[1]
            if abs(detailItem.minimumThickness - boundsPolicy.detailMinWidth) > 0.5 {
                detailItem.minimumThickness = boundsPolicy.detailMinWidth
            }
        }
    }

    private func applyInitialWidthIfNeeded() {
        guard !hasAppliedInitialWidth, !isCollapsed, !isDragging, !isDividerMouseDown, !isSpringRunning,
              let sv = splitView else { return }
        let containerW = sv.bounds.width
        guard containerW > 1 else { return }
        syncSplitItemBounds(allowElasticOverpull: false)
        let saved = SplitColumnWidthStore.shared.loadWidth(for: boundsPolicy, containerWidth: containerW)
        let target = boundsPolicy.resolvedInitialWidth(saved: saved, containerWidth: containerW)
        hasAppliedInitialWidth = true
        if let cur = currentSidebarWidth(), abs(cur - target) > 1 {
            snapDivider(to: target)
        } else if let cur = currentSidebarWidth() {
            lastWidth = cur
        }
    }

    private func enforceRestingWidthIfNeeded() {
        guard !isCollapsed, !isDragging, !isDividerMouseDown, !isSpringRunning,
              let sv = splitView, let width = currentSidebarWidth(), width > 1 else { return }
        syncSplitItemBounds(allowElasticOverpull: false)
        if let corrected = boundsPolicy.needsRestCorrection(currentWidth: width, containerWidth: sv.bounds.width) {
            snapDivider(to: corrected)
        }
    }

    private func handleMouseDown(_ event: NSEvent) {
        guard let sv = splitView, let win = sv.window, event.window === win,
              !isCollapsed, let first = sv.arrangedSubviews.first, !sv.isSubviewCollapsed(first) else { return }
        let pt = sv.convert(event.locationInWindow, from: nil)
        guard pt.y >= sv.bounds.minY && pt.y <= sv.bounds.maxY else { return }
        let dividerX = first.frame.maxX
        let slop: CGFloat = 10
        if pt.x >= dividerX - slop && pt.x <= dividerX + max(1, sv.dividerThickness) + slop {
            isDividerMouseDown = true
            syncSplitItemBounds(allowElasticOverpull: true)
        }
    }

    private func currentSidebarWidth() -> CGFloat? {
        guard let sv = splitView, let first = sv.arrangedSubviews.first else { return nil }
        if sv.isSubviewCollapsed(first) { return 0 }
        return first.frame.width
    }

    private func handleSplitDidResize() {
        guard !isApplyingSpring, let sv = splitView, let win = sv.window, !win.inLiveResize else { return }
        guard let width = currentSidebarWidth() else { return }

        let mouseDown = (NSEvent.pressedMouseButtons & 1) != 0
        if !mouseDown {
            if isDragging {
                handleMouseUp()
                return
            }
            if !isCollapsed, !isSpringRunning, width > 1 {
                let containerW = sv.bounds.width
                if (!hasAppliedInitialWidth && containerW > 1) ||
                    boundsPolicy.needsRestCorrection(currentWidth: width, containerWidth: containerW) != nil {
                    scheduleRestingWidthEnforcement()
                }
            }
            lastWidth = width
            return
        }

        let now = CACurrentMediaTime()
        if !isDragging {
            guard abs(width - lastWidth) >= 0.5 else { return }
            cancelSpring(resetMotion: false)
            isDragging = true
            isDividerMouseDown = true
            syncSplitItemBounds(allowElasticOverpull: true)
            smoothedVelocity = 0
            lastAppliedLagX = 0
            lastAppliedStretchX = 0
            lastWidth = width
            lastTime = now
            MacTextKitMeasurer.liveSplitResizeActive = true
            resolveTargetScrollView()
            captureScrollAnchorIfNeeded()
            return
        }

        let dt = max(0.004, now - lastTime)
        let instVel = (width - lastWidth) / CGFloat(dt)
        smoothedVelocity = smoothedVelocity * 0.65 + instVel * 0.35
        lastWidth = width
        lastTime = now
        restoreScrollAnchorIfNeeded()
        if !NSWorkspace.shared.accessibilityDisplayShouldReduceMotion {
            applyGPUThreadInertia(velocity: smoothedVelocity * velocitySign, currentWidth: width)
        }
    }

    private func handleMouseUp() {
        let wasDividerDown = isDividerMouseDown
        isDividerMouseDown = false
        guard isDragging else {
            if wasDividerDown && !isSpringRunning {
                syncSplitItemBounds(allowElasticOverpull: false)
                enforceRestingWidthIfNeeded()
            }
            return
        }
        isDragging = false
        let containerW = splitView?.bounds.width ?? 0
        let width = currentSidebarWidth() ?? lastWidth
        let vel = smoothedVelocity
        let reduceMotion = NSWorkspace.shared.accessibilityDisplayShouldReduceMotion

        switch boundsPolicy.resolveDragRelease(width: width, velocity: vel, containerWidth: containerW) {
        case .collapse:
            syncSplitItemBounds(allowElasticOverpull: false)
            settleMotionState()
            onRequestCollapse?()
        case .snapToMin(let target), .snapToMax(let target):
            SplitColumnWidthStore.shared.saveWidth(target, for: boundsPolicy, containerWidth: containerW)
            if reduceMotion {
                snapDivider(to: target)
                syncSplitItemBounds(allowElasticOverpull: false)
                settleMotionState()
            } else {
                startSpring(from: width, to: target, initialVelocity: vel * 0.35)
            }
        case .settle(let settled):
            syncSplitItemBounds(allowElasticOverpull: false)
            SplitColumnWidthStore.shared.saveWidth(settled, for: boundsPolicy, containerWidth: containerW)
            settleMotionState()
        }
    }

    private func ensureWidthWithinBoundsAfterExpand() {
        guard !isDragging, !isDividerMouseDown, !isSpringRunning,
              let sv = splitView, let width = currentSidebarWidth(), width > 1 else { return }
        syncSplitItemBounds(allowElasticOverpull: false)
        if let corrected = boundsPolicy.needsRestCorrection(currentWidth: width, containerWidth: sv.bounds.width) {
            if NSWorkspace.shared.accessibilityDisplayShouldReduceMotion {
                snapDivider(to: corrected)
            } else {
                syncSplitItemBounds(allowElasticOverpull: true)
                startSpring(from: width, to: corrected, initialVelocity: 0)
            }
        }
    }

    private func snapDivider(to target: CGFloat) {
        guard let sv = splitView else { return }
        isApplyingSpring = true
        sv.setPosition(target, ofDividerAt: 0)
        isApplyingSpring = false
        lastWidth = target
    }

    private func startSpring(from startWidth: CGFloat, to targetWidth: CGFloat, initialVelocity: CGFloat) {
        cancelSpring(resetMotion: false)
        let omega0 = (2.0 * Double.pi) / springResponse
        let zeta = springDamping
        let omegaD = omega0 * sqrt(max(0.0001, 1.0 - zeta * zeta))
        let x0 = Double(startWidth - targetWidth)
        let v0 = max(-600.0, min(600.0, Double(initialVelocity)))

        springStartTime = CACurrentMediaTime()
        springTarget = targetWidth
        springMinBound = min(hardMinWidth, startWidth)
        springMaxBound = max(hardMaxWidth, startWidth)
        springA = CGFloat(x0)
        springB = CGFloat((v0 + zeta * omega0 * x0) / omegaD)
        MacTextKitMeasurer.liveSplitResizeActive = true
        resolveTargetScrollView()
        captureScrollAnchorIfNeeded()
        isSpringRunning = true

        let link = displayLink(target: self, selector: #selector(handleSpringDisplayLink(_:)))
        link.preferredFrameRateRange = CAFrameRateRange(minimum: 60, maximum: 120, preferred: 120)
        link.add(to: .main, forMode: .common)
        springDisplayLink = link
    }

    @objc private func handleSpringDisplayLink(_ sender: CADisplayLink) {
        guard isSpringRunning else {
            sender.invalidate()
            if springDisplayLink === sender { springDisplayLink = nil }
            return
        }
        guard let sv = splitView else {
            cancelSpring(resetMotion: true)
            return
        }
        if (NSEvent.pressedMouseButtons & 1) != 0 {
            cancelSpring(resetMotion: false)
            return
        }

        let t = CACurrentMediaTime() - springStartTime
        let omega0 = (2.0 * Double.pi) / springResponse
        let zeta = springDamping
        let omegaD = omega0 * sqrt(max(0.0001, 1.0 - zeta * zeta))
        let decay = exp(-zeta * omega0 * t)
        let cosT = cos(omegaD * t)
        let sinT = sin(omegaD * t)
        let a = Double(springA)
        let b = Double(springB)

        let disp = decay * (a * cosT + b * sinT)
        let vel = decay * ((omegaD * b - zeta * omega0 * a) * cosT - (omegaD * a + zeta * omega0 * b) * sinT)

        if (abs(disp) < 0.2 && abs(vel) < 1.5) || t > 1.2 {
            snapDivider(to: springTarget)
            cancelSpring(resetMotion: true)
            return
        }

        let nextPos = max(springMinBound, min(springMaxBound, springTarget + CGFloat(disp)))
        if abs(nextPos - lastWidth) >= 0.15 {
            isApplyingSpring = true
            sv.setPosition(nextPos, ofDividerAt: 0)
            isApplyingSpring = false
            lastWidth = nextPos
            restoreScrollAnchorIfNeeded()
        }
        if !NSWorkspace.shared.accessibilityDisplayShouldReduceMotion {
            applyGPUThreadInertia(velocity: CGFloat(vel) * velocitySign, currentWidth: nextPos)
        }
    }

    private func cancelSpring(resetMotion: Bool) {
        springDisplayLink?.invalidate()
        springDisplayLink = nil
        isSpringRunning = false
        if resetMotion {
            syncSplitItemBounds(allowElasticOverpull: false)
            settleMotionState()
        }
    }

    private func resolveTargetScrollView() {
        guard let sv = splitView, sv.arrangedSubviews.count >= 2 else { return }
        let paneIndex = velocitySign >= 0 ? 0 : 1
        let root = sv.arrangedSubviews[paneIndex]
        if let existing = targetScrollView, existing.isDescendant(of: root) { return }
        targetScrollView = findPrimaryScrollView(in: root)
    }

    private func findPrimaryScrollView(in root: NSView) -> NSScrollView? {
        var best: NSScrollView?
        var bestArea: CGFloat = 0
        var stack: [NSView] = [root]
        while let v = stack.popLast() {
            if let sv = v as? NSScrollView, !sv.isHidden, sv.bounds.width > 120, sv.bounds.height > 120 {
                let area = sv.bounds.width * sv.bounds.height
                if area > bestArea {
                    bestArea = area
                    best = sv
                }
            }
            for child in v.subviews { stack.append(child) }
        }
        return best
    }

    private func captureScrollAnchorIfNeeded() {
        guard velocitySign >= 0 else { return }
        scrollAnchorReleaseToken &+= 1
        guard !scrollAnchorActive,
              let scroll = targetScrollView,
              let doc = scroll.documentView else { return }
        let docH = doc.frame.height
        guard docH > 0 else { return }
        scrollAnchorActive = true
        lastAnchoredDocHeight = docH
        doc.postsFrameChangedNotifications = true
        if let obs = docFrameObserver {
            NotificationCenter.default.removeObserver(obs)
        }
        docFrameObserver = NotificationCenter.default.addObserver(
            forName: NSView.frameDidChangeNotification,
            object: doc,
            queue: .main
        ) { [weak self] _ in
            self?.restoreScrollAnchorIfNeeded()
        }
        if let obs = liveScrollObserver {
            NotificationCenter.default.removeObserver(obs)
        }
        liveScrollObserver = NotificationCenter.default.addObserver(
            forName: NSScrollView.willStartLiveScrollNotification,
            object: scroll,
            queue: .main
        ) { [weak self] _ in
            self?.clearScrollAnchor()
        }
    }

    private func restoreScrollAnchorIfNeeded() {
        guard !isRestoringScrollAnchor,
              scrollAnchorActive,
              let scroll = targetScrollView,
              let doc = scroll.documentView else { return }
        let docH = doc.frame.height
        let deltaH = docH - lastAnchoredDocHeight
        guard docH > 0, abs(deltaH) > 0.5 else { return }
        lastAnchoredDocHeight = docH
        guard doc.isFlipped else { return }
        let clipView = scroll.contentView
        var proposed = clipView.bounds
        proposed.origin.y += deltaH
        let constrained = clipView.constrainBoundsRect(proposed)
        guard abs(constrained.origin.y - clipView.bounds.origin.y) > 0.5 else { return }
        isRestoringScrollAnchor = true
        defer { isRestoringScrollAnchor = false }
        clipView.scroll(to: constrained.origin)
        scroll.reflectScrolledClipView(clipView)
    }

    private func clearScrollAnchor() {
        scrollAnchorReleaseToken &+= 1
        if let obs = docFrameObserver {
            NotificationCenter.default.removeObserver(obs)
            docFrameObserver = nil
        }
        if let obs = liveScrollObserver {
            NotificationCenter.default.removeObserver(obs)
            liveScrollObserver = nil
        }
        scrollAnchorActive = false
        lastAnchoredDocHeight = 0
    }

    private func applyGPUThreadInertia(velocity: CGFloat, currentWidth: CGFloat) {
        guard let scroll = targetScrollView, let docView = scroll.documentView else { return }
        docView.wantsLayer = true
        guard let layer = docView.layer else { return }

        let overPull: CGFloat = if currentWidth > maxWidth {
            currentWidth - maxWidth
        } else if currentWidth < minWidth {
            currentWidth - minWidth
        } else {
            0
        }
        let rubberPull: CGFloat = overPull == 0 ? 0 : (overPull > 0 ? 1 : -1) * ((abs(overPull) * 60.0) / (60.0 + abs(overPull)))

        let clampedVel = max(-1400, min(1400, velocity))
        let velLagX = max(-11.0, min(11.0, (clampedVel / 100.0) * 0.78))
        let pullLagX = rubberPull * 0.30 * velocitySign
        let lagX = max(-16.0, min(16.0, velLagX + pullLagX))

        guard abs(lagX - lastAppliedLagX) >= 0.08 else { return }
        lastAppliedLagX = lagX

        let t = CATransform3DMakeTranslation(lagX, 0, 0)
        CATransaction.begin()
        CATransaction.setDisableActions(true)
        layer.removeAnimation(forKey: "pebbleSplitInertiaSettle")
        layer.transform = t
        CATransaction.commit()
    }

    @discardableResult
    private func flushDeferredTextViews(in root: NSView) -> Bool {
        var flushed = false
        var stack: [NSView] = [root]
        while let v = stack.popLast() {
            if let tv = v as? HubSelectableNSTextView {
                if tv.deferredLayoutPending {
                    tv.flushDeferredLayoutIfNeeded()
                    flushed = true
                }
            } else {
                for child in v.subviews { stack.append(child) }
            }
        }
        return flushed
    }

    private func settleMotionState() {
        smoothedVelocity = 0
        lastAppliedLagX = 0
        lastAppliedStretchX = 0
        let wasLive = MacTextKitMeasurer.liveSplitResizeActive
        MacTextKitMeasurer.liveSplitResizeActive = false

        if let scroll = targetScrollView, let layer = scroll.documentView?.layer {
            let current = layer.presentation()?.transform ?? layer.transform
            if !CATransform3DIsIdentity(current) {
                if NSWorkspace.shared.accessibilityDisplayShouldReduceMotion {
                    CATransaction.begin()
                    CATransaction.setDisableActions(true)
                    layer.transform = CATransform3DIdentity
                    CATransaction.commit()
                } else {
                    let anim = CASpringAnimation(keyPath: "transform")
                    anim.fromValue = NSValue(caTransform3D: current)
                    anim.toValue = NSValue(caTransform3D: CATransform3DIdentity)
                    anim.mass = 1.0
                    anim.stiffness = 240.0
                    anim.damping = 17.0
                    anim.duration = anim.settlingDuration
                    layer.transform = CATransform3DIdentity
                    layer.add(anim, forKey: "pebbleSplitInertiaSettle")
                }
            }
        }

        if wasLive, let sv = splitView {
            var anyFlushed = false
            for sub in sv.arrangedSubviews {
                if flushDeferredTextViews(in: sub) {
                    sub.needsLayout = true
                    anyFlushed = true
                }
            }
            if anyFlushed {
                sv.needsLayout = true
            }
            restoreScrollAnchorIfNeeded()
            scrollAnchorReleaseToken &+= 1
            let token = scrollAnchorReleaseToken
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.28) { [weak self] in
                guard let self, self.scrollAnchorReleaseToken == token, !self.isDragging, !self.isSpringRunning else { return }
                self.restoreScrollAnchorIfNeeded()
                self.clearScrollAnchor()
                self.targetScrollView = nil
            }
        } else {
            clearScrollAnchor()
            targetScrollView = nil
        }
    }
}

private struct MacNativeElasticSplitBridge: NSViewRepresentable {
    var boundsPolicy: SplitColumnBounds
    @Binding var columnVisibility: NavigationSplitViewVisibility
    var motionState: HubStageSidebarMotionState
    var velocitySign: CGFloat

    func makeNSView(context: Context) -> MacNativeElasticSplitCoordinatorView {
        let v = MacNativeElasticSplitCoordinatorView()
        configure(v)
        return v
    }

    func updateNSView(_ nsView: MacNativeElasticSplitCoordinatorView, context: Context) {
        configure(nsView)
    }

    private func configure(_ v: MacNativeElasticSplitCoordinatorView) {
        v.boundsPolicy = boundsPolicy
        v.syncSplitItemBounds()
        v.motionState = motionState
        v.velocitySign = velocitySign
        v.isCollapsed = (columnVisibility == .detailOnly)
        v.onRequestCollapse = { [self] in
            withAnimation(.spring(response: 0.30, dampingFraction: 0.80)) {
                columnVisibility = .detailOnly
            }
        }
    }
}
#endif

extension View {
    @ViewBuilder
    func hubSplitThreadMotion() -> some View {
        modifier(HubSplitThreadMotionModifier())
    }

    @ViewBuilder
    func hubNativeElasticSplitColumn(
        _ bounds: SplitColumnBounds,
        columnVisibility: Binding<NavigationSplitViewVisibility>,
        motionState: HubStageSidebarMotionState,
        velocitySign: CGFloat
    ) -> some View {
        #if os(macOS)
        self
            .navigationSplitViewColumnWidth(min: bounds.minWidth, ideal: bounds.idealWidth, max: bounds.maxWidth)
            .background(
                MacNativeElasticSplitBridge(
                    boundsPolicy: bounds,
                    columnVisibility: columnVisibility,
                    motionState: motionState,
                    velocitySign: velocitySign
                )
                .allowsHitTesting(false)
            )
        #else
        self.navigationSplitViewColumnWidth(min: bounds.minWidth, ideal: bounds.idealWidth, max: bounds.maxWidth)
        #endif
    }
}

var platformLiveSplitResizeActive: Bool {
    #if os(macOS)
    return MacTextKitMeasurer.liveSplitResizeActive
    #else
    return false
    #endif
}

private struct HubSplitThreadMotionModifier: ViewModifier {
    @Environment(\.hubStageSidebarMotion) private var sidebarMotion
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func body(content: Content) -> some View {
        if sidebarMotion.isEnabled && !reduceMotion {
            let clampedVel = max(-1400, min(1400, sidebarMotion.velocity))
            let lagX = max(-5.5, min(5.5, (clampedVel / 160) * 0.20))
            let stretch = max(-0.010, min(0.012, (clampedVel / 18000) * 0.14))
            content
                .offset(x: lagX)
                .scaleEffect(x: 1 + stretch, y: 1, anchor: .center)
        } else {
            content
        }
    }
}

// MARK: - Rich File Preview Platform Wrappers

private final class PlatformPreviewWebDelegate: NSObject, WKNavigationDelegate {
    var allowScripts: Bool = false

    func webView(_ webView: WKWebView, decidePolicyFor navigationAction: WKNavigationAction, decisionHandler: @escaping (WKNavigationActionPolicy) -> Void) {
        guard let url = navigationAction.request.url else {
            decisionHandler(.cancel)
            return
        }
        let scheme = url.scheme?.lowercased() ?? ""
        if scheme == "about" && (url.absoluteString == "about:blank" || url.absoluteString.hasPrefix("about:blank#") || url.absoluteString == "about:srcdoc") {
            decisionHandler(.allow)
            return
        }
        if scheme == "data" && navigationAction.navigationType == .other {
            decisionHandler(.allow)
            return
        }
        if navigationAction.navigationType == .linkActivated, (scheme == "http" || scheme == "https") {
            openExternalURL(url)
            decisionHandler(.cancel)
            return
        }
        if scheme == "http" || scheme == "https" {
            // Allow subresource images/styles only if not a top-level external navigation
            if navigationAction.targetFrame?.isMainFrame == true {
                decisionHandler(.cancel)
            } else {
                decisionHandler(.allow)
            }
            return
        }
        decisionHandler(.cancel)
    }
}

private func makePlatformPreviewWebView(coordinator: PlatformPreviewWebDelegate, allowScripts: Bool) -> WKWebView {
    let config = WKWebViewConfiguration()
    let prefs = WKWebpagePreferences()
    prefs.allowsContentJavaScript = allowScripts
    config.defaultWebpagePreferences = prefs
    config.preferences.javaScriptCanOpenWindowsAutomatically = false
    config.websiteDataStore = .nonPersistent()
    let webView = WKWebView(frame: CGRect(x: 0, y: 0, width: 320, height: 240), configuration: config)
    webView.navigationDelegate = coordinator
    #if os(macOS)
    webView.setValue(false, forKey: "drawsBackground")
    #else
    webView.isOpaque = false
    webView.backgroundColor = .clear
    webView.scrollView.backgroundColor = .clear
    #endif
    return webView
}

struct PlatformHTMLPreviewView: View {
    var html: String
    var allowScripts: Bool = false
    var reloadToken: Int = 0

    var body: some View {
        PlatformHTMLPreviewRepresentable(html: html, allowScripts: allowScripts, reloadToken: reloadToken)
    }
}

#if os(macOS)
private struct PlatformHTMLPreviewRepresentable: NSViewRepresentable {
    var html: String
    var allowScripts: Bool
    var reloadToken: Int = 0

    final class Coordinator {
        let delegate = PlatformPreviewWebDelegate()
        var lastHTML: String = ""
        var lastReloadToken: Int = 0
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeNSView(context: Context) -> WKWebView {
        context.coordinator.delegate.allowScripts = allowScripts
        let wv = makePlatformPreviewWebView(coordinator: context.coordinator.delegate, allowScripts: allowScripts)
        context.coordinator.lastHTML = html
        context.coordinator.lastReloadToken = reloadToken
        wv.loadHTMLString(html, baseURL: nil)
        return wv
    }

    func updateNSView(_ nsView: WKWebView, context: Context) {
        let scriptsChanged = context.coordinator.delegate.allowScripts != allowScripts
        if scriptsChanged {
            context.coordinator.delegate.allowScripts = allowScripts
            nsView.configuration.defaultWebpagePreferences.allowsContentJavaScript = allowScripts
        }
        if scriptsChanged || context.coordinator.lastHTML != html || context.coordinator.lastReloadToken != reloadToken {
            context.coordinator.lastHTML = html
            context.coordinator.lastReloadToken = reloadToken
            nsView.loadHTMLString(html, baseURL: nil)
        }
    }
}
#else
private struct PlatformHTMLPreviewRepresentable: UIViewRepresentable {
    var html: String
    var allowScripts: Bool
    var reloadToken: Int = 0

    final class Coordinator {
        let delegate = PlatformPreviewWebDelegate()
        var lastHTML: String = ""
        var lastReloadToken: Int = 0
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeUIView(context: Context) -> WKWebView {
        context.coordinator.delegate.allowScripts = allowScripts
        let wv = makePlatformPreviewWebView(coordinator: context.coordinator.delegate, allowScripts: allowScripts)
        context.coordinator.lastHTML = html
        context.coordinator.lastReloadToken = reloadToken
        wv.loadHTMLString(html, baseURL: nil)
        return wv
    }

    func updateUIView(_ uiView: WKWebView, context: Context) {
        let scriptsChanged = context.coordinator.delegate.allowScripts != allowScripts
        if scriptsChanged {
            context.coordinator.delegate.allowScripts = allowScripts
            uiView.configuration.defaultWebpagePreferences.allowsContentJavaScript = allowScripts
        }
        if scriptsChanged || context.coordinator.lastHTML != html || context.coordinator.lastReloadToken != reloadToken {
            context.coordinator.lastHTML = html
            context.coordinator.lastReloadToken = reloadToken
            uiView.loadHTMLString(html, baseURL: nil)
        }
    }
}
#endif

private struct HtmlPreviewShareItem: Identifiable {
    let id = UUID()
    let url: URL
}

struct HtmlArtifactPreviewOverlay: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var title: String
    var mediaURL: String
    var onClose: () -> Void
    @State private var html = ""
    @State private var loading = false
    @State private var err = ""
    @State private var reloadSeq = 0
    @State private var sharing = false
    @State private var shareItem: HtmlPreviewShareItem?
    @State private var toastMsg = ""
    @State private var seq = 0

    private var cleanURL: String { mediaURL.trimmingCharacters(in: .whitespacesAndNewlines) }
    private var displayTitle: String {
        let trimmed = title.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.isEmpty ? "preview.html" : trimmed
    }

    private struct LoadKey: Equatable {
        let url: String
        let reloadSeq: Int
    }

    var body: some View {
        NavigationStack {
            VStack(spacing: 0) {
                if !toastMsg.isEmpty {
                    StatusText(text: toastMsg, error: false)
                        .padding(.horizontal, 16)
                        .padding(.vertical, 8)
                }
                if loading {
                    Spacer()
                    ProgressView()
                    Spacer()
                } else if !err.isEmpty {
                    HubEmptyState(displayTitle, systemImage: "exclamationmark.triangle", description: err) {
                        Button(hub.t("retry")) {
                            reloadSeq += 1
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(p.accent)
                        .hubProminentForeground()
                        .controlSize(platformControlSize)
                    }
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                } else {
                    PlatformHTMLPreviewView(html: html, allowScripts: true, reloadToken: reloadSeq)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .ignoresSafeArea(edges: .bottom)
                }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(p.page)
            .navigationTitle(displayTitle)
            .inlineNavTitle()
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button {
                        onClose()
                    } label: {
                        Image(systemName: "xmark")
                            .font(AppFont.font(.body, weight: .semibold))
                    }
                    .accessibilityLabel(hub.t("close"))
                    .help(hub.t("close"))
                    .accessibilityIdentifier("htmlPreview.close")
                }
                ToolbarItemGroup(placement: .primaryAction) {
                    Button {
                        reloadSeq += 1
                    } label: {
                        Image(systemName: "arrow.clockwise")
                            .font(AppFont.font(.body, weight: .semibold))
                    }
                    .disabled(loading)
                    .accessibilityLabel(hub.t("refresh"))
                    .help(hub.t("refresh"))
                    .accessibilityIdentifier("htmlPreview.refresh")

                    Button {
                        Task { await shareOrExport() }
                    } label: {
                        HubLoadingLabel(loading: sharing) {
                            Image(systemName: "square.and.arrow.up")
                                .font(AppFont.font(.body, weight: .semibold))
                        }
                    }
                    .disabled(sharing)
                    .accessibilityLabel(hub.t("openQuickLook"))
                    .help(hub.t("openQuickLook"))
                    .accessibilityIdentifier("htmlPreview.share")
                }
            }
        }
        .simultaneousGesture(
            DragGesture(minimumDistance: 24)
                .onEnded { value in
                    if value.startLocation.x < 28 && value.translation.width > 72 && abs(value.translation.width) > abs(value.translation.height) * 1.5 {
                        onClose()
                    }
                }
        )
        .task(id: LoadKey(url: cleanURL, reloadSeq: reloadSeq)) {
            await loadHTML()
        }
        #if os(iOS)
        .sheet(item: $shareItem) { item in
            ShareSheet(items: [item.url])
        }
        #endif
    }

    private func loadHTML() async {
        guard !cleanURL.isEmpty else { return }
        seq += 1
        let cur = seq
        loading = true
        err = ""
        toastMsg = ""
        do {
            let data = try await hub.fetchMediaData(cleanURL)
            guard cur == seq, !Task.isCancelled else { return }
            html = String(data: data, encoding: .utf8) ?? String(decoding: data, as: UTF8.self)
        } catch is CancellationError {
            return
        } catch let urlErr as URLError where urlErr.code == .cancelled {
            return
        } catch {
            guard cur == seq, !Task.isCancelled else { return }
            html = ""
            err = errText(error, hub.t("downloadFailed"))
        }
        if cur == seq, !Task.isCancelled {
            loading = false
        }
    }

    private func shareOrExport() async {
        guard !sharing, !cleanURL.isEmpty else { return }
        sharing = true
        defer { sharing = false }
        toastMsg = ""
        do {
            let data: Data
            if !html.isEmpty, let encoded = html.data(using: .utf8) {
                data = encoded
            } else {
                data = try await hub.fetchMediaData(cleanURL)
            }
            let rawId = cleanURL.split(separator: "?", maxSplits: 1).first.map(String.init) ?? cleanURL
            let safeId = sanitizeTempFileName((rawId as NSString).lastPathComponent, fallback: UUID().uuidString)
            let fname = sanitizeTempFileName(displayTitle, fallback: safeId)
            #if os(macOS)
            let panel = NSSavePanel()
            panel.nameFieldStringValue = fname
            if panel.runModal() == .OK, let dst = panel.url {
                try data.write(to: dst, options: .atomic)
            }
            #else
            let dir = FileManager.default.temporaryDirectory.appendingPathComponent("pebble-files-\(safeId)", isDirectory: true)
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            let dst = dir.appendingPathComponent(fname, isDirectory: false)
            guard dst.standardizedFileURL.path.hasPrefix(dir.standardizedFileURL.path + "/") else {
                throw HubError(message: hub.t("downloadFailed"))
            }
            try data.write(to: dst, options: .atomic)
            shareItem = HtmlPreviewShareItem(url: dst)
            #endif
        } catch {
            toastMsg = errText(error, hub.t("downloadFailed"))
        }
    }
}

struct PlatformPDFPreviewView: View {
    var url: URL

    var body: some View {
        PlatformPDFPreviewRepresentable(url: url)
    }
}

#if os(macOS)
private struct PlatformPDFPreviewRepresentable: NSViewRepresentable {
    var url: URL

    final class Coordinator {
        var lastURL: URL?
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeNSView(context: Context) -> PDFView {
        let view = PDFView()
        view.autoScales = true
        view.displayMode = .singlePageContinuous
        view.displayDirection = .vertical
        view.document = PDFDocument(url: url)
        context.coordinator.lastURL = url
        return view
    }

    func updateNSView(_ nsView: PDFView, context: Context) {
        if context.coordinator.lastURL != url {
            context.coordinator.lastURL = url
            nsView.document = PDFDocument(url: url)
        }
    }
}
#else
private struct PlatformPDFPreviewRepresentable: UIViewRepresentable {
    var url: URL

    final class Coordinator {
        var lastURL: URL?
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeUIView(context: Context) -> PDFView {
        let view = PDFView()
        view.autoScales = true
        view.displayMode = .singlePageContinuous
        view.displayDirection = .vertical
        view.document = PDFDocument(url: url)
        context.coordinator.lastURL = url
        return view
    }

    func updateUIView(_ uiView: PDFView, context: Context) {
        if context.coordinator.lastURL != url {
            context.coordinator.lastURL = url
            uiView.document = PDFDocument(url: url)
        }
    }
}
#endif

struct PlatformMediaPreviewView: View {
    var url: URL
    var isAudio: Bool = false
    @State private var player: AVPlayer?

    var body: some View {
        Group {
            if let player {
                VideoPlayer(player: player)
                    .frame(minHeight: isAudio ? 140 : 240, maxHeight: isAudio ? 220 : 520)
                    .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
            } else {
                ProgressView()
                    .frame(maxWidth: .infinity, minHeight: 160)
            }
        }
        .onAppear {
            if player == nil {
                player = AVPlayer(url: url)
            }
        }
        .onChange(of: url) { _, next in
            player?.pause()
            player = AVPlayer(url: next)
        }
        .onDisappear {
            player?.pause()
            player = nil
        }
    }
}

var platformIsMacOS: Bool {
    #if os(macOS)
    return true
    #else
    return false
    #endif
}

func platformIsModernAppleChip(physicalMemoryGB: Double) -> Bool {
    #if os(macOS)
    #if arch(arm64)
    return true
    #else
    return false
    #endif
    #else
    // A17 Pro+ and M-series iPads generally expose >= 7.2 GB usable RAM.
    return physicalMemoryGB >= 7.2
    #endif
}

func platformPrewarmVoiceAudioSession() {
    #if os(iOS)
    let session = AVAudioSession.sharedInstance()
    if session.category != .record || session.mode != .measurement {
        try? session.setCategory(.record, mode: .measurement, options: [.duckOthers])
    }
    #endif
}

func platformActivateVoiceAudioSession() throws {
    #if os(iOS)
    let session = AVAudioSession.sharedInstance()
    if session.category != .record || session.mode != .measurement {
        try session.setCategory(.record, mode: .measurement, options: [.duckOthers])
    }
    try session.setActive(true, options: .notifyOthersOnDeactivation)
    #endif
}

func platformDeactivateVoiceAudioSession() {
    #if os(iOS)
    try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
    #endif
}

func platformOpenVoicePrivacySettings() {
    #if os(macOS)
    if let url = URL(string: "x-apple.systempreferences:com.apple.preference.security?Privacy_Microphone") {
        openSystemSettingsURL(url)
    }
    #else
    if let url = URL(string: UIApplication.openSettingsURLString) {
        openSystemSettingsURL(url)
    }
    #endif
}

// MARK: - Full-Resolution Image Gallery Platform Bridges

enum FullResMediaImageCache {
    private static let cache: NSCache<NSString, PlatformImage> = {
        let c = NSCache<NSString, PlatformImage>()
        c.countLimit = 4
        c.totalCostLimit = 64 * 1024 * 1024
        return c
    }()
    static func image(forKey key: String) -> PlatformImage? { cache.object(forKey: key as NSString) }
    static func removeAll() { cache.removeAllObjects() }
    static func insert(_ image: PlatformImage, forKey key: String) {
        cache.setObject(image, forKey: key as NSString, cost: platformImageByteCost(image))
    }
}

func decodeFullResolutionImageSync(from data: Data, maxPixelArea: Int = 50_000_000) -> PlatformImage? {
    guard !data.isEmpty else { return nil }
    guard let src = CGImageSourceCreateWithData(data as CFData, nil) else { return nil }
    var targetMaxSide: Int? = nil
    var knownMaxSide: Int? = nil
    if let props = CGImageSourceCopyPropertiesAtIndex(src, 0, nil) as? [CFString: Any],
       let w = props[kCGImagePropertyPixelWidth] as? Int,
       let h = props[kCGImagePropertyPixelHeight] as? Int,
       w > 0, h > 0 {
        let maxSide = max(w, h)
        knownMaxSide = maxSide
        let area = Double(w) * Double(h)
        if area > Double(maxPixelArea) {
            let ratio = sqrt(Double(maxPixelArea) / area)
            targetMaxSide = max(1024, Int(Double(maxSide) * ratio))
        }
    }
    return decodePlatformImageSync(from: src, maxPixelSize: targetMaxSide, knownMaxSide: knownMaxSide)
}

func decodeFullResolutionImage(from data: Data) async -> PlatformImage? {
    guard !data.isEmpty else { return nil }
    return await Task.detached(priority: .userInitiated) {
        decodeFullResolutionImageSync(from: data)
    }.value
}

enum PlatformImageSaveOutcome: Equatable, Sendable {
    case savedPhotos
    case savedDisk
    case cancelled
    case photoPermissionDenied
    case failed
}

@MainActor
func platformSaveImageToPhotosOrDisk(data: Data, filename: String, mimeType: String?) async -> PlatformImageSaveOutcome {
    guard !data.isEmpty else { return .failed }
    let safeName = sanitizeTempFileName(filename, fallback: "image.png")
    #if os(iOS)
    let status = await PHPhotoLibrary.requestAuthorization(for: .addOnly)
    guard status == .authorized || status == .limited else {
        return .photoPermissionDenied
    }
    do {
        try await PHPhotoLibrary.shared().performChanges {
            let request = PHAssetCreationRequest.forAsset()
            let opts = PHAssetResourceCreationOptions()
            opts.originalFilename = safeName
            if let mimeType, let ut = UTType(mimeType: mimeType) {
                opts.uniformTypeIdentifier = ut.identifier
            }
            request.addResource(with: .photo, data: data, options: opts)
        }
        return .savedPhotos
    } catch {
        ClientDiagnosticsLogger.shared.log("error", category: "media", "photo library save failed", fields: ["error": error.localizedDescription])
        return .failed
    }
    #elseif os(macOS)
    let panel = NSSavePanel()
    panel.nameFieldStringValue = safeName
    panel.canCreateDirectories = true
    let response = await panel.begin()
    guard response == .OK, let dst = panel.url else { return .cancelled }
    do {
        try await Task.detached(priority: .userInitiated) {
            try data.write(to: dst, options: .atomic)
        }.value
        return .savedDisk
    } catch {
        ClientDiagnosticsLogger.shared.log("error", category: "media", "mac image save failed", fields: ["error": error.localizedDescription])
        return .failed
    }
    #endif
}

@MainActor
func platformCopyImageToClipboard(image: PlatformImage?, data: Data?, mimeType: String?, filename: String? = nil) -> Bool {
    #if os(iOS)
    if let payload = HubImageClipboardPayload.build(data: data, mimeType: mimeType, filename: filename) {
        UIPasteboard.general.setItems([[payload.utTypeIdentifier: payload.data]], options: [:])
        return true
    }
    if let image {
        UIPasteboard.general.image = image
        return true
    }
    return false
    #elseif os(macOS)
    let pb = NSPasteboard.general
    if let payload = HubImageClipboardPayload.build(data: data, mimeType: mimeType, filename: filename) {
        let item = NSPasteboardItem()
        let primaryType = NSPasteboard.PasteboardType(payload.utTypeIdentifier)
        item.setData(payload.data, forType: primaryType)
        if payload.needsTiffFallbackOnMac,
           let fullImage = NSImage(data: payload.data) ?? image,
           let tiff = fullImage.tiffRepresentation,
           !tiff.isEmpty {
            item.setData(tiff, forType: .tiff)
        }
        pb.clearContents()
        return pb.writeObjects([item])
    }
    if let image {
        pb.clearContents()
        return pb.writeObjects([image])
    }
    return false
    #endif
}

func platformWriteTempImageFile(data: Data, fileId: String, filename: String) async throws -> HubExportedFileItem {
    let safeId = sanitizeTempFileName(fileId, fallback: UUID().uuidString)
    let fname = sanitizeTempFileName(filename, fallback: "image.png")
    let dir = FileManager.default.temporaryDirectory.appendingPathComponent("pebble-img-\(safeId)", isDirectory: true)
    let dst = dir.appendingPathComponent(fname, isDirectory: false)
    guard dst.standardizedFileURL.path.hasPrefix(dir.standardizedFileURL.path + "/") else {
        throw HubError(message: L.t("imgPreviewShareFailed"))
    }
    try await Task.detached(priority: .userInitiated) {
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        try data.write(to: dst, options: .atomic)
    }.value
    return HubExportedFileItem(url: dst)
}

#if os(macOS)
private struct MacSharingServiceBridge: NSViewRepresentable {
    @Binding var item: HubExportedFileItem?
    func makeNSView(context: Context) -> NSView {
        let v = NSView(frame: .zero)
        v.isHidden = true
        return v
    }
    func updateNSView(_ nsView: NSView, context: Context) {
        guard let exported = item, context.coordinator.lastPresentedId != exported.id else { return }
        context.coordinator.lastPresentedId = exported.id
        DispatchQueue.main.async {
            guard let anchor = nsView.window?.contentView ?? nsView.superview else {
                item = nil
                return
            }
            let picker = NSSharingServicePicker(items: [exported.url])
            let rect = NSRect(x: anchor.bounds.midX, y: 64, width: 1, height: 1)
            picker.show(relativeTo: rect, of: anchor, preferredEdge: .minY)
            item = nil
        }
    }
    func makeCoordinator() -> Coordinator { Coordinator() }
    final class Coordinator {
        var lastPresentedId: UUID?
    }
}
#endif

extension View {
    @ViewBuilder
    func hubImageSharePresenter(_ item: Binding<HubExportedFileItem?>) -> some View {
        #if os(iOS)
        self.sheet(item: item) { exported in
            ShareSheet(items: [exported.url])
        }
        #elseif os(macOS)
        self.background(MacSharingServiceBridge(item: item).allowsHitTesting(false))
        #endif
    }
}

struct PlatformGalleryPager<PageContent: View>: View {
    var count: Int
    @Binding var currentIndex: Int
    @ViewBuilder var page: (Int) -> PageContent
    var body: some View {
        #if os(iOS)
        TabView(selection: $currentIndex) {
            ForEach(0..<count, id: \.self) { idx in
                page(idx)
                    .tag(idx)
            }
        }
        .tabViewStyle(.page(indexDisplayMode: .never))
        #else
        if count > 0 {
            let safeIdx = min(max(0, currentIndex), count - 1)
            page(safeIdx)
                .id(safeIdx)
        }
        #endif
    }
}

#if os(iOS)
struct PlatformZoomableImageCanvas: UIViewRepresentable {
    var image: PlatformImage
    var accessibilityLabel: String
    @Binding var zoomScale: CGFloat
    var onSingleTap: () -> Void
    var onDismissDrag: (CGFloat) -> Void
    var onDismissCommit: () -> Void

    func makeCoordinator() -> Coordinator {
        Coordinator(parent: self)
    }

    func makeUIView(context: Context) -> UIScrollView {
        let sv = UIScrollView()
        sv.delegate = context.coordinator
        sv.minimumZoomScale = CGFloat(ImageGalleryBuilder.minZoomScale)
        sv.maximumZoomScale = CGFloat(ImageGalleryBuilder.maxZoomScale)
        sv.bouncesZoom = true
        sv.showsHorizontalScrollIndicator = false
        sv.showsVerticalScrollIndicator = false
        sv.backgroundColor = .clear
        sv.contentInsetAdjustmentBehavior = .never

        let iv = UIImageView(image: image)
        iv.contentMode = .scaleAspectFit
        iv.isUserInteractionEnabled = true
        iv.isAccessibilityElement = true
        iv.accessibilityLabel = accessibilityLabel
        iv.translatesAutoresizingMaskIntoConstraints = false
        sv.addSubview(iv)
        NSLayoutConstraint.activate([
            iv.leadingAnchor.constraint(equalTo: sv.contentLayoutGuide.leadingAnchor),
            iv.trailingAnchor.constraint(equalTo: sv.contentLayoutGuide.trailingAnchor),
            iv.topAnchor.constraint(equalTo: sv.contentLayoutGuide.topAnchor),
            iv.bottomAnchor.constraint(equalTo: sv.contentLayoutGuide.bottomAnchor),
            iv.widthAnchor.constraint(equalTo: sv.frameLayoutGuide.widthAnchor),
            iv.heightAnchor.constraint(equalTo: sv.frameLayoutGuide.heightAnchor)
        ])
        context.coordinator.imageView = iv
        context.coordinator.scrollView = sv

        let doubleTap = UITapGestureRecognizer(target: context.coordinator, action: #selector(Coordinator.handleDoubleTap(_:)))
        doubleTap.numberOfTapsRequired = 2
        sv.addGestureRecognizer(doubleTap)

        let singleTap = UITapGestureRecognizer(target: context.coordinator, action: #selector(Coordinator.handleSingleTap))
        singleTap.numberOfTapsRequired = 1
        singleTap.require(toFail: doubleTap)
        sv.addGestureRecognizer(singleTap)

        let dismissPan = UIPanGestureRecognizer(target: context.coordinator, action: #selector(Coordinator.handleDismissPan(_:)))
        dismissPan.delegate = context.coordinator
        sv.addGestureRecognizer(dismissPan)
        return sv
    }

    func updateUIView(_ uiView: UIScrollView, context: Context) {
        context.coordinator.parent = self
        if context.coordinator.imageView?.image !== image {
            context.coordinator.imageView?.image = image
            if uiView.zoomScale != 1.0 {
                uiView.setZoomScale(1.0, animated: false)
            }
        }
        context.coordinator.imageView?.accessibilityLabel = accessibilityLabel
        if abs(uiView.zoomScale - zoomScale) > 0.05 && !uiView.isZooming {
            uiView.setZoomScale(CGFloat(ImageGalleryBuilder.clampZoomScale(Double(zoomScale))), animated: true)
        }
    }

    final class Coordinator: NSObject, UIScrollViewDelegate, UIGestureRecognizerDelegate {
        var parent: PlatformZoomableImageCanvas
        weak var scrollView: UIScrollView?
        weak var imageView: UIImageView?
        init(parent: PlatformZoomableImageCanvas) { self.parent = parent }

        func viewForZooming(in scrollView: UIScrollView) -> UIView? { imageView }

        func scrollViewDidZoom(_ scrollView: UIScrollView) {
            let s = scrollView.zoomScale
            Task { @MainActor [weak self] in
                guard let self else { return }
                if abs(self.parent.zoomScale - s) > 0.01 {
                    self.parent.zoomScale = s
                }
            }
        }

        @objc func handleSingleTap() {
            parent.onSingleTap()
        }

        @objc func handleDoubleTap(_ gr: UITapGestureRecognizer) {
            guard let sv = scrollView, let iv = imageView else { return }
            if sv.zoomScale > 1.05 {
                sv.setZoomScale(1.0, animated: true)
            } else {
                let targetScale: CGFloat = 2.5
                let pt = gr.location(in: iv)
                let w = sv.bounds.width / targetScale
                let h = sv.bounds.height / targetScale
                let rect = CGRect(x: pt.x - w / 2, y: pt.y - h / 2, width: w, height: h)
                sv.zoom(to: rect, animated: true)
            }
        }

        func gestureRecognizerShouldBegin(_ gestureRecognizer: UIGestureRecognizer) -> Bool {
            guard let pan = gestureRecognizer as? UIPanGestureRecognizer,
                  let sv = scrollView,
                  sv.zoomScale <= 1.02 else { return false }
            let v = pan.velocity(in: sv)
            return v.y > 0 && abs(v.y) > abs(v.x) * 1.25
        }

        @objc func handleDismissPan(_ pan: UIPanGestureRecognizer) {
            guard let sv = scrollView else { return }
            let ty = max(0, pan.translation(in: sv).y)
            let vy = pan.velocity(in: sv).y
            switch pan.state {
            case .changed:
                parent.onDismissDrag(ty)
            case .ended, .cancelled:
                if ty > 120 || (ty > 48 && vy > 600) {
                    parent.onDismissCommit()
                } else {
                    parent.onDismissDrag(0)
                }
            default:
                break
            }
        }
    }
}
#else
struct PlatformZoomableImageCanvas: View {
    var image: PlatformImage
    var accessibilityLabel: String
    @Binding var zoomScale: CGFloat
    var onSingleTap: () -> Void
    var onDismissDrag: (CGFloat) -> Void
    var onDismissCommit: () -> Void

    @State private var offset: CGSize = .zero
    @State private var dragStartOffset: CGSize? = nil
    @State private var pinchStartScale: CGFloat? = nil

    var body: some View {
        GeometryReader { geo in
            let viewW = max(1, geo.size.width)
            let viewH = max(1, geo.size.height)
            let imgSize = image.size
            let fitScale = min(viewW / max(1, imgSize.width), viewH / max(1, imgSize.height))
            let fittedW = min(viewW, imgSize.width * fitScale)
            let fittedH = min(viewH, imgSize.height * fitScale)

            ZStack {
                Color.clear
                    .contentShape(Rectangle())
                    .onTapGesture {
                        if zoomScale <= 1.01 {
                            onDismissCommit()
                        } else {
                            onSingleTap()
                        }
                    }

                Image(platform: image)
                    .resizable()
                    .scaledToFit()
                    .accessibilityLabel(accessibilityLabel)
                    .scaleEffect(zoomScale)
                    .offset(offset)
                    .onTapGesture(count: 2) {
                        withAnimation(PebbleMotion.view) {
                            if zoomScale > 1.05 {
                                zoomScale = 1.0
                                offset = .zero
                            } else {
                                zoomScale = 2.5
                            }
                        }
                    }
                    .onTapGesture(count: 1) {
                        onSingleTap()
                    }
                    .gesture(
                        MagnifyGesture()
                            .onChanged { val in
                                let base = pinchStartScale ?? zoomScale
                                if pinchStartScale == nil { pinchStartScale = base }
                                let next = CGFloat(ImageGalleryBuilder.clampZoomScale(Double(base * val.magnification)))
                                zoomScale = next
                                offset = clampedOffset(offset, scale: next, viewW: viewW, viewH: viewH, contentW: fittedW, contentH: fittedH)
                            }
                            .onEnded { _ in
                                pinchStartScale = nil
                                if zoomScale <= 1.01 {
                                    zoomScale = 1.0
                                    offset = .zero
                                }
                            }
                    )
                    .simultaneousGesture(
                        DragGesture(minimumDistance: 4)
                            .onChanged { val in
                                guard zoomScale > 1.01 else { return }
                                let base = dragStartOffset ?? offset
                                if dragStartOffset == nil { dragStartOffset = base }
                                let candidate = CGSize(width: base.width + val.translation.width, height: base.height + val.translation.height)
                                offset = clampedOffset(candidate, scale: zoomScale, viewW: viewW, viewH: viewH, contentW: fittedW, contentH: fittedH)
                            }
                            .onEnded { _ in
                                dragStartOffset = nil
                            }
                    )
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(
                MacGalleryScrollWheelBridge { deltaY in
                    let step: CGFloat = deltaY > 0 ? 0.18 : -0.18
                    let next = CGFloat(ImageGalleryBuilder.clampZoomScale(Double(zoomScale + step)))
                    zoomScale = next
                    offset = clampedOffset(offset, scale: next, viewW: viewW, viewH: viewH, contentW: fittedW, contentH: fittedH)
                }
            )
            .onChange(of: zoomScale) { _, next in
                if next <= 1.01 {
                    offset = .zero
                } else {
                    offset = clampedOffset(offset, scale: next, viewW: viewW, viewH: viewH, contentW: fittedW, contentH: fittedH)
                }
            }
        }
    }

    private func clampedOffset(_ raw: CGSize, scale: CGFloat, viewW: CGFloat, viewH: CGFloat, contentW: CGFloat, contentH: CGFloat) -> CGSize {
        let clamped = ImageGalleryBuilder.clampPanOffset(
            dx: Double(raw.width),
            dy: Double(raw.height),
            scale: Double(scale),
            viewportWidth: Double(viewW),
            viewportHeight: Double(viewH),
            contentWidth: Double(contentW),
            contentHeight: Double(contentH)
        )
        return CGSize(width: clamped.dx, height: clamped.dy)
    }
}

private final class MacGalleryScrollWheelView: NSView {
    var onScrollDelta: ((CGFloat) -> Void)?
    private var monitor: Any?
    deinit { removeMonitor() }
    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        if window != nil { installMonitor() } else { removeMonitor() }
    }
    private func removeMonitor() {
        if let monitor { NSEvent.removeMonitor(monitor); self.monitor = nil }
    }
    private func installMonitor() {
        guard monitor == nil else { return }
        monitor = NSEvent.addLocalMonitorForEvents(matching: .scrollWheel) { [weak self] event in
            MainActor.assumeIsolated {
                guard let self, let win = self.window, win.isKeyWindow else { return event }
                let dy = event.scrollingDeltaY
                guard abs(dy) > 0.5 else { return event }
                self.onScrollDelta?(dy)
                return nil
            }
        }
    }
}

private struct MacGalleryScrollWheelBridge: NSViewRepresentable {
    var onScrollDelta: (CGFloat) -> Void
    func makeNSView(context: Context) -> MacGalleryScrollWheelView {
        let v = MacGalleryScrollWheelView()
        v.onScrollDelta = onScrollDelta
        return v
    }
    func updateNSView(_ nsView: MacGalleryScrollWheelView, context: Context) {
        nsView.onScrollDelta = onScrollDelta
    }
}
#endif

#if os(macOS)
private final class MacGalleryKeyMonitorView: NSView {
    var onClose: (() -> Void)?
    var onPrev: (() -> Void)?
    var onNext: (() -> Void)?
    var onZoomIn: (() -> Void)?
    var onZoomOut: (() -> Void)?
    var onZoomReset: (() -> Void)?
    var onCopy: (() -> Void)?
    var onSave: (() -> Void)?
    private var monitor: Any?
    deinit { removeMonitor() }
    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        if window != nil { installMonitor() } else { removeMonitor() }
    }
    private func removeMonitor() {
        if let monitor { NSEvent.removeMonitor(monitor); self.monitor = nil }
    }
    private func installMonitor() {
        guard monitor == nil else { return }
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
            MainActor.assumeIsolated {
                guard let self, let win = self.window, win.isKeyWindow else { return event }
                let mods = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
                if event.keyCode == 53 && mods.isEmpty {
                    DispatchQueue.main.async { [weak self] in self?.onClose?() }
                    return nil
                }
                if event.keyCode == 123 && mods.isEmpty {
                    DispatchQueue.main.async { [weak self] in self?.onPrev?() }
                    return nil
                }
                if event.keyCode == 124 && mods.isEmpty {
                    DispatchQueue.main.async { [weak self] in self?.onNext?() }
                    return nil
                }
                let chars = event.charactersIgnoringModifiers ?? ""
                if mods == .command {
                    if chars.lowercased() == "c" { DispatchQueue.main.async { [weak self] in self?.onCopy?() }; return nil }
                    if chars.lowercased() == "s" { DispatchQueue.main.async { [weak self] in self?.onSave?() }; return nil }
                }
                if mods.isEmpty || mods == .shift {
                    if chars == "+" || chars == "=" { DispatchQueue.main.async { [weak self] in self?.onZoomIn?() }; return nil }
                    if chars == "-" { DispatchQueue.main.async { [weak self] in self?.onZoomOut?() }; return nil }
                    if chars == "0" { DispatchQueue.main.async { [weak self] in self?.onZoomReset?() }; return nil }
                }
                return event
            }
        }
    }
}

private struct MacGalleryKeyMonitorBridge: NSViewRepresentable {
    var onClose: () -> Void
    var onPrev: () -> Void
    var onNext: () -> Void
    var onZoomIn: () -> Void
    var onZoomOut: () -> Void
    var onZoomReset: () -> Void
    var onCopy: () -> Void
    var onSave: () -> Void
    func makeNSView(context: Context) -> MacGalleryKeyMonitorView {
        let v = MacGalleryKeyMonitorView()
        updateNSView(v, context: context)
        return v
    }
    func updateNSView(_ nsView: MacGalleryKeyMonitorView, context: Context) {
        nsView.onClose = onClose
        nsView.onPrev = onPrev
        nsView.onNext = onNext
        nsView.onZoomIn = onZoomIn
        nsView.onZoomOut = onZoomOut
        nsView.onZoomReset = onZoomReset
        nsView.onCopy = onCopy
        nsView.onSave = onSave
    }
}
#endif

extension View {
    @ViewBuilder
    func hubGalleryKeyboardShortcuts(
        onClose: @escaping () -> Void,
        onPrev: @escaping () -> Void,
        onNext: @escaping () -> Void,
        onZoomIn: @escaping () -> Void,
        onZoomOut: @escaping () -> Void,
        onZoomReset: @escaping () -> Void,
        onCopy: @escaping () -> Void,
        onSave: @escaping () -> Void
    ) -> some View {
        #if os(macOS)
        self.background(
            MacGalleryKeyMonitorBridge(
                onClose: onClose,
                onPrev: onPrev,
                onNext: onNext,
                onZoomIn: onZoomIn,
                onZoomOut: onZoomOut,
                onZoomReset: onZoomReset,
                onCopy: onCopy,
                onSave: onSave
            ).allowsHitTesting(false)
        )
        #else
        self
            .onKeyPress(.escape) { onClose(); return .handled }
            .onKeyPress(.leftArrow) { onPrev(); return .handled }
            .onKeyPress(.rightArrow) { onNext(); return .handled }
        #endif
    }

    @ViewBuilder
    func hubImageGalleryHost(
        presentation: Binding<ImageGalleryPresentation?>,
        palette: Palette,
        compact: Bool,
        verticalCompact: Bool,
        hub: HubStore
    ) -> some View {
        #if os(iOS)
        self.fullScreenCover(item: presentation) { pres in
            ImageGalleryViewer(presentation: pres, onClose: { presentation.wrappedValue = nil })
                .environment(\.palette, Palette.dark)
                .environment(\.hubCompact, compact)
                .environment(\.hubVerticalCompact, verticalCompact)
                .environment(hub)
                .tint(Color.white)
                .buttonBorderShape(.capsule)
                .font(AppFont.font(.body))
                .dynamicTypeSize(...DynamicTypeSize.accessibility3)
                .preferredColorScheme(.dark)
        }
        #else
        self.overlay {
            if let pres = presentation.wrappedValue {
                ImageGalleryViewer(presentation: pres, onClose: { presentation.wrappedValue = nil })
                    .environment(\.palette, Palette.dark)
                    .environment(\.hubCompact, compact)
                    .environment(\.hubVerticalCompact, verticalCompact)
                    .environment(hub)
                    .tint(Color.white)
                    .buttonBorderShape(.capsule)
                    .font(AppFont.font(.body))
                    .preferredColorScheme(.dark)
                    .transition(.opacity)
                    .zIndex(999)
            }
        }
        #endif
    }
}

@MainActor
func platformIsShiftModifierPressed() -> Bool {
    #if os(macOS)
    return NSEvent.modifierFlags.contains(.shift)
    #else
    return false
    #endif
}

private struct HubExternalAttachmentDropDelegate: DropDelegate {
    var isTargeted: Binding<Bool>?
    var onDrop: ([URL]) -> Void

    private static let acceptedTypes: [UTType] = [.fileURL, .image, .item]

    private func isInternalComposerImageDrag(_ info: DropInfo) -> Bool {
        info.hasItemsConforming(to: [HubComposerImageDragPayload.utType])
    }

    func validateDrop(info: DropInfo) -> Bool {
        guard !isInternalComposerImageDrag(info) else { return false }
        return info.hasItemsConforming(to: Self.acceptedTypes)
    }

    func dropEntered(info: DropInfo) {
        guard !isInternalComposerImageDrag(info) else {
            isTargeted?.wrappedValue = false
            return
        }
        isTargeted?.wrappedValue = true
    }

    func dropUpdated(info: DropInfo) -> DropProposal? {
        guard !isInternalComposerImageDrag(info) else {
            isTargeted?.wrappedValue = false
            return DropProposal(operation: .forbidden)
        }
        return DropProposal(operation: .copy)
    }

    func dropExited(info: DropInfo) {
        isTargeted?.wrappedValue = false
    }

    func performDrop(info: DropInfo) -> Bool {
        isTargeted?.wrappedValue = false
        guard !isInternalComposerImageDrag(info) else { return false }
        let providers = info.itemProviders(for: Self.acceptedTypes)
        guard !providers.isEmpty else { return false }
        hubResolveDropProviders(providers, completion: onDrop)
        return true
    }
}

#if os(macOS)
private final class MacComposerImageShortcutMonitorView: NSView {
    var selectedAttachmentId: String? { didSet { updateMonitor() } }
    var validImageAttachmentIds: [String] = []
    var hasModalOverlay: (() -> Bool)?
    var onCopy: ((String) -> Void)?
    var onCut: ((String) -> Void)?
    var onClearSelection: (() -> Void)?
    private var monitor: Any?

    deinit { removeMonitor() }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        updateMonitor()
    }

    private func removeMonitor() {
        if let monitor {
            NSEvent.removeMonitor(monitor)
            self.monitor = nil
        }
    }

    private func updateMonitor() {
        let shouldInstall = (selectedAttachmentId != nil) && (window != nil)
        guard shouldInstall else {
            removeMonitor()
            return
        }
        guard monitor == nil else { return }
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
            MainActor.assumeIsolated {
                guard let self,
                      let win = self.window,
                      win.isKeyWindow,
                      NSApp.modalWindow == nil,
                      win.attachedSheet == nil,
                      !win.isSheet,
                      !(win is NSPanel) else { return event }
                if let children = win.childWindows, children.contains(where: { $0.isVisible }) {
                    return event
                }
                let mods = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
                let hasCommand = mods.contains(.command)
                let hasOtherModifiers = !mods.subtracting([.command]).isEmpty
                let key = event.keyCode == 53 ? "escape" : (event.charactersIgnoringModifiers ?? "")
                let fr = win.firstResponder
                let textView = fr as? NSTextView
                if textView?.hasMarkedText() == true { return event }
                let textEditor = fr as? NSText
                let textInputFocused = (textView != nil) || (textEditor != nil)
                let hasTextSelection = (textView?.selectedRange().length ?? textEditor?.selectedRange.length ?? 0) > 0
                let modalOpen = self.hasModalOverlay?() ?? false
                guard let action = HubComposerAttachmentShortcutPolicy.resolveImageShortcut(
                    key: key,
                    hasCommand: hasCommand,
                    hasOtherModifiers: hasOtherModifiers,
                    selectedAttachmentId: self.selectedAttachmentId,
                    validImageAttachmentIds: self.validImageAttachmentIds,
                    textInputFocused: textInputFocused,
                    hasTextSelection: hasTextSelection,
                    hasModalOverlay: modalOpen
                ) else {
                    return event
                }
                switch action {
                case let .copy(id):
                    DispatchQueue.main.async { [weak self] in self?.onCopy?(id) }
                case let .cut(id):
                    DispatchQueue.main.async { [weak self] in self?.onCut?(id) }
                case .clearSelection:
                    DispatchQueue.main.async { [weak self] in self?.onClearSelection?() }
                }
                return nil
            }
        }
    }
}

private struct MacComposerImageShortcutBridge: NSViewRepresentable {
    var selectedAttachmentId: String?
    var validImageAttachmentIds: [String]
    var hasModalOverlay: () -> Bool
    var onCopy: (String) -> Void
    var onCut: (String) -> Void
    var onClearSelection: () -> Void

    func makeNSView(context: Context) -> MacComposerImageShortcutMonitorView {
        let v = MacComposerImageShortcutMonitorView()
        updateNSView(v, context: context)
        return v
    }

    func updateNSView(_ nsView: MacComposerImageShortcutMonitorView, context: Context) {
        nsView.validImageAttachmentIds = validImageAttachmentIds
        nsView.hasModalOverlay = hasModalOverlay
        nsView.onCopy = onCopy
        nsView.onCut = onCut
        nsView.onClearSelection = onClearSelection
        nsView.selectedAttachmentId = selectedAttachmentId
    }
}
#endif

// MARK: - Power Source Bridge

func platformIsOnBattery() -> Bool {
    #if os(macOS)
    guard let blob = IOPSCopyPowerSourcesInfo()?.takeRetainedValue(),
          let type = IOPSGetProvidingPowerSourceType(blob)?.takeRetainedValue() as String?
    else {
        return false
    }
    return type == kIOPSBatteryPowerValue
    #else
    return false
    #endif
}

final class PlatformPowerSourceObserver {
    #if os(macOS)
    private var runLoopSource: CFRunLoopSource?
    #endif
    private var onChange: (() -> Void)?

    func start(onChange: @escaping () -> Void) {
        stop()
        self.onChange = onChange
        #if os(macOS)
        let context = Unmanaged.passUnretained(self).toOpaque()
        if let source = IOPSNotificationCreateRunLoopSource({ ctx in
            guard let ctx else { return }
            let observer = Unmanaged<PlatformPowerSourceObserver>.fromOpaque(ctx).takeUnretainedValue()
            let callback = observer.onChange
            Task { @MainActor in
                callback?()
            }
        }, context)?.takeRetainedValue() {
            CFRunLoopAddSource(CFRunLoopGetMain(), source, .commonModes)
            runLoopSource = source
        }
        #endif
    }

    func stop() {
        #if os(macOS)
        if let source = runLoopSource {
            CFRunLoopRemoveSource(CFRunLoopGetMain(), source, .commonModes)
            runLoopSource = nil
        }
        #endif
        onChange = nil
    }

    deinit {
        #if os(macOS)
        if let source = runLoopSource {
            CFRunLoopRemoveSource(CFRunLoopGetMain(), source, .commonModes)
        }
        #endif
    }
}

