import ImageIO
import LocalAuthentication
import Observation
import SwiftUI
import UniformTypeIdentifiers
import VideoToolbox
#if canImport(UIKit)
import PhotosUI
import UIKit
typealias PlatformImage = UIImage
typealias PlatformColor = UIColor
#elseif canImport(AppKit)
import AppKit
typealias PlatformImage = NSImage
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

@MainActor
func platformRenderAvatarMenuImage<V: View>(size: CGFloat, @ViewBuilder content: () -> V) -> PlatformImage? {
    let renderer = ImageRenderer(
        content: content()
            .frame(width: size, height: size)
    )
    #if canImport(UIKit)
    renderer.scale = 3.0
    return renderer.uiImage?.withRenderingMode(.alwaysOriginal)
    #elseif canImport(AppKit)
    renderer.scale = 2.0
    guard let img = renderer.nsImage else { return nil }
    img.size = NSSize(width: size, height: size)
    img.isTemplate = false
    return img
    #endif
}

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
    static let caption: CGFloat = 11
    static let secondary: CGFloat = 12
    static let body: CGFloat = 13
    static let cardTitle: CGFloat = 13
    static let title: CGFloat = 15
    static let hero: CGFloat = 17
    #else
    static let caption: CGFloat = 12
    static let secondary: CGFloat = 15
    static let body: CGFloat = 17
    static let cardTitle: CGFloat = 17
    static let title: CGFloat = 20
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
        let base = UIFont.systemFont(ofSize: pointSize(for: role), weight: weight)
        let metrics = UIFontMetrics(forTextStyle: uiTextStyle(for: role))
        if let dynamicTypeSize {
            let traits = UITraitCollection(preferredContentSizeCategory: UIContentSizeCategory(dynamicTypeSize))
            return metrics.scaledFont(for: base, compatibleWith: traits)
        }
        return metrics.scaledFont(for: base)
    }

    static func scaledPointSize(_ role: Role, for dynamicTypeSize: DynamicTypeSize) -> CGFloat {
        let traits = UITraitCollection(preferredContentSizeCategory: UIContentSizeCategory(dynamicTypeSize))
        return UIFontMetrics(forTextStyle: uiTextStyle(for: role)).scaledValue(for: pointSize(for: role), compatibleWith: traits)
    }
    #elseif canImport(AppKit)
    static func platformFont(_ role: Role, weight: NSFont.Weight = .regular, for _: DynamicTypeSize? = nil) -> NSFont {
        NSFont.systemFont(ofSize: pointSize(for: role), weight: weight)
    }

    static func scaledPointSize(_ role: Role, for _: DynamicTypeSize) -> CGFloat {
        pointSize(for: role)
    }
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
    let ri = max(0, min(255, Int((r * 255).rounded())))
    let gi = max(0, min(255, Int((g * 255).rounded())))
    let bi = max(0, min(255, Int((b * 255).rounded())))
    return String(format: "#%02x%02x%02x", ri, gi, bi)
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

func openExternalURL(_ url: URL) {
    guard isAllowedExternalWebURL(url) else { return }
    #if canImport(UIKit)
    UIApplication.shared.open(url)
    #elseif canImport(AppKit)
    NSWorkspace.shared.open(url)
    #endif
}

extension View {
    @ViewBuilder
    func hubSecretInputSemantics(kind: String?, allowAutofill: Bool) -> some View {
        let normalized = (kind ?? "").lowercased()
        if allowAutofill {
            #if canImport(UIKit)
            switch normalized {
            case "username":
                self
                    .textContentType(.username)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled(true)
            case "email":
                self
                    .textContentType(.emailAddress)
                    .keyboardType(.emailAddress)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled(true)
            case "password":
                self
                    .textContentType(.password)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled(true)
            case "otp":
                self
                    .textContentType(.oneTimeCode)
                    .keyboardType(.numberPad)
                    .autocorrectionDisabled(true)
            default:
                self
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled(true)
            }
            #else
            switch normalized {
            case "username":
                self.textContentType(.username).autocorrectionDisabled(true)
            case "email":
                self.textContentType(.emailAddress).autocorrectionDisabled(true)
            case "password":
                self.textContentType(.password).autocorrectionDisabled(true)
            case "otp":
                self.textContentType(.oneTimeCode).autocorrectionDisabled(true)
            default:
                self.autocorrectionDisabled(true)
            }
            #endif
        } else {
            #if canImport(UIKit)
            self
                .textInputAutocapitalization(.never)
                .autocorrectionDisabled(true)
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

func decodePlatformImage(from data: Data, maxPixelSize: Int? = nil) async -> PlatformImage? {
    guard !data.isEmpty else { return nil }
    let cgImage: CGImage? = await Task.detached(priority: .userInitiated) {
        guard let src = CGImageSourceCreateWithData(data as CFData, nil) else { return nil }
        var opts: [CFString: Any] = [
            kCGImageSourceCreateThumbnailFromImageAlways: true,
            kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceShouldCacheImmediately: true,
        ]
        if let maxPixelSize, maxPixelSize > 0 {
            opts[kCGImageSourceThumbnailMaxPixelSize] = maxPixelSize
        } else if let props = CGImageSourceCopyPropertiesAtIndex(src, 0, nil) as? [CFString: Any],
                  let w = props[kCGImagePropertyPixelWidth] as? Int,
                  let h = props[kCGImagePropertyPixelHeight] as? Int,
                  max(w, h) > 0 {
            opts[kCGImageSourceThumbnailMaxPixelSize] = max(w, h)
        }
        if let thumb = CGImageSourceCreateThumbnailAtIndex(src, 0, opts as CFDictionary) {
            return thumb
        }
        return CGImageSourceCreateImageAtIndex(src, 0, [kCGImageSourceShouldCacheImmediately: true] as CFDictionary)
    }.value
    guard let cgImage else { return nil }
    #if canImport(UIKit)
    return UIImage(cgImage: cgImage)
    #elseif canImport(AppKit)
    return NSImage(cgImage: cgImage, size: NSSize(width: cgImage.width, height: cgImage.height))
    #endif
}

private struct HubCompactKey: EnvironmentKey {
    static let defaultValue = false
}

private struct HubWindowVisibleKey: EnvironmentKey {
    static let defaultValue = true
}

extension EnvironmentValues {
    var hubCompact: Bool {
        get { self[HubCompactKey.self] }
        set { self[HubCompactKey.self] = newValue }
    }

    var hubWindowVisible: Bool {
        get { self[HubWindowVisibleKey.self] }
        set { self[HubWindowVisibleKey.self] = newValue }
    }
}

func hubIsCompactSizeClass(horizontalIsCompact: Bool, verticalIsCompact: Bool) -> Bool {
    horizontalIsCompact || verticalIsCompact
}

func hubIsCompactLandscape(compact: Bool, size: CGSize) -> Bool {
    platformIsTouch && compact && size.width > size.height && size.height > 0
}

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

var platformControlSize: ControlSize {
    #if os(macOS)
    return .small
    #else
    return .regular
    #endif
}

var platformMinHitTarget: CGFloat {
    #if os(macOS)
    return 28
    #else
    return 44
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
    let ver = (version ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    guard !ver.isEmpty else { return "—" }
    let sha = normalizeShortGitCommit(commit)
    return sha.isEmpty ? ver : "\(ver) (\(sha))"
}

var platformAppVersionString: String {
    let info = Bundle.main.infoDictionary
    let ver = (info?["CFBundleShortVersionString"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    let build = (info?["CFBundleVersion"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    let sha = normalizeShortGitCommit(info?["PebbleGitCommit"] as? String)
    if ver.isEmpty { return "1.0.0" }
    var meta: [String] = []
    if !build.isEmpty && build != ver { meta.append(build) }
    if !sha.isEmpty { meta.append(sha) }
    if !meta.isEmpty { return "\(ver) (\(meta.joined(separator: " · ")))" }
    return ver
}

var platformCurrentShortVersion: String {
    let info = Bundle.main.infoDictionary
    let ver = (info?["CFBundleShortVersionString"] as? String)?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    return ver.isEmpty ? "0.1.0" : ver
}

func isSemVerNewer(_ candidate: String, than current: String) -> Bool {
    func parse(_ raw: String) -> (Int, Int, Int, [String])? {
        var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if s.hasPrefix("v") || s.hasPrefix("V") { s.removeFirst() }
        if s.isEmpty { return nil }
        if let plus = s.firstIndex(of: "+") { s = String(s[..<plus]) }
        let core: String
        let pre: [String]
        if let dash = s.firstIndex(of: "-") {
            core = String(s[..<dash])
            let p = String(s[s.index(after: dash)...])
            if p.isEmpty { return nil }
            pre = p.split(separator: ".", omittingEmptySubsequences: false).map(String.init)
            if pre.contains(where: { $0.isEmpty }) { return nil }
        } else {
            core = s
            pre = []
        }
        let nums = core.split(separator: ".", omittingEmptySubsequences: false)
        guard nums.count == 3,
              let maj = Int(nums[0]), let min = Int(nums[1]), let pat = Int(nums[2]),
              maj >= 0, min >= 0, pat >= 0 else { return nil }
        return (maj, min, pat, pre)
    }
    guard let a = parse(candidate), let b = parse(current) else { return false }
    if a.0 != b.0 { return a.0 > b.0 }
    if a.1 != b.1 { return a.1 > b.1 }
    if a.2 != b.2 { return a.2 > b.2 }
    if a.3.isEmpty && b.3.isEmpty { return false }
    if a.3.isEmpty != b.3.isEmpty { return a.3.isEmpty }
    let limit = min(a.3.count, b.3.count)
    for i in 0..<limit {
        let ai = a.3[i], bi = b.3[i]
        if ai == bi { continue }
        let an = Int(ai), bn = Int(bi)
        switch (an, bn) {
        case let (x?, y?): return x > y
        case (_?, nil): return false
        case (nil, _?): return true
        default: return ai > bi
        }
    }
    return a.3.count > b.3.count
}

@MainActor
func platformManagedHostLabel(hub: HubStore) -> String? {
    #if os(macOS)
    guard hub.managedMode else { return nil }
    let label = DesktopHostManager.shared.snapshot.mode == "remote"
        ? hub.t("macModeRemoteTag")
        : hub.t("macModeLocalTag")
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
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var body: some View {
        #if os(iOS)
        let la = LiveActivityManager.shared
        let pm = PushManager.shared
        LabeledContent(hub.t("pushLiveActivity")) {
            Text(la.activitiesEnabled ? hub.t("pushEnabled") : hub.t("pushDisabled"))
                .foregroundStyle(la.activitiesEnabled ? p.sageInk : p.mute)
        }
        LabeledContent(hub.t("pushServerChannel")) {
            Text(pushModeLabel(pm.serverStatus.mode))
                .foregroundStyle(pm.serverStatus.configured ? p.sageInk : p.mute)
        }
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

struct PlatformDesktopHostModeSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var body: some View {
        #if os(macOS)
        let host = DesktopHostManager.shared
        let snap = host.snapshot
        Section(hub.t("macHostSection")) {
            LabeledContent(hub.t("macCurrentMode")) {
                HStack(spacing: 6) {
                    if host.daemonOutdated {
                        Tag(text: hub.t("nodeOutdatedTag"), bg: p.pink, fg: p.pinkInk)
                    }
                    Text(snap.mode == "remote" ? hub.t("macModeRemoteTag") : hub.t("macModeLocalTag"))
                        .foregroundStyle(.secondary)
                }
            }
            if !snap.dataDir.isEmpty {
                LabeledContent(hub.t("macDataDir")) {
                    Text(snap.dataDir)
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
            }
            if snap.mode == "remote" {
                Toggle(hub.t("macAllowNode"), isOn: Binding(
                    get: { snap.allowNode },
                    set: { next in Task { await host.setLocalNode(enabled: next) } }
                ))
                .tint(p.sageInk)
                if snap.allowNode {
                    LabeledContent(hub.t("macNodeStatus")) {
                        let statusText = snap.nodeConnected ? hub.t("macNodeConnected")
                            : snap.nodeStatus == "waiting_auth" ? hub.t("macNodeWaiting")
                            : hub.t("macNodeDisconnected")
                        Text(statusText)
                            .foregroundStyle(snap.nodeConnected ? p.sageInk : .secondary)
                    }
                }
                if snap.canFailover {
                    Button(hub.t("macFailover")) {
                        Task { await host.failoverToLocal() }
                    }
                }
            } else if snap.canFailback {
                Button(hub.t("macFailback")) {
                    Task { await host.failbackToRemote() }
                }
            }
            Button(hub.t("macOpenDataDir")) {
                host.openDataDir()
            }
            Button(hub.t("ubPermReopenBtn")) {
                NotificationCenter.default.post(name: .hubOpenUnboxPermissions, object: nil)
            }
            Button(hub.t("macSwitchMode")) {
                Task { await host.resetMode() }
            }
        }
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
        guard let window, appliedWindow !== window else { return }
        appliedWindow = window
        DispatchQueue.main.async { [weak window] in
            guard let window else { return }
            if #unavailable(macOS 26.0) {
                if !window.titlebarAppearsTransparent {
                    window.titlebarAppearsTransparent = true
                }
            }
            if window.titlebarSeparatorStyle != .none {
                window.titlebarSeparatorStyle = .none
            }
        }
    }
}

private struct MacSeamlessTitlebarBridge: NSViewRepresentable {
    func makeNSView(context: Context) -> MacSeamlessTitlebarView {
        MacSeamlessTitlebarView()
    }

    func updateNSView(_ nsView: MacSeamlessTitlebarView, context: Context) {
        nsView.applyIfNeeded()
    }
}

private struct MacSeamlessWindowToolbarModifier: ViewModifier {
    func body(content: Content) -> some View {
        if #available(macOS 26.0, *) {
            content
                .background(MacSeamlessTitlebarBridge())
        } else if #available(macOS 15.0, *) {
            content
                .toolbarBackgroundVisibility(.hidden, for: .windowToolbar)
                .background(MacSeamlessTitlebarBridge())
        } else {
            content
                .background(MacSeamlessTitlebarBridge())
        }
    }
}

private struct MacTopScrollFadeModifier: ViewModifier {
    var fadeColor: Color
    @State private var topInset: CGFloat = 0

    func body(content: Content) -> some View {
        content
            .background {
                GeometryReader { geo in
                    Color.clear
                        .onAppear { topInset = geo.safeAreaInsets.top }
                        .onChange(of: geo.safeAreaInsets.top) { _, next in
                            if abs(next - topInset) > 0.5 { topInset = next }
                        }
                }
            }
            .overlay(alignment: .top) {
                if topInset > 1 {
                    LinearGradient(
                        stops: [
                            .init(color: fadeColor.opacity(0.88), location: 0),
                            .init(color: fadeColor.opacity(0.68), location: 0.28),
                            .init(color: fadeColor.opacity(0.40), location: 0.56),
                            .init(color: fadeColor.opacity(0.16), location: 0.80),
                            .init(color: fadeColor.opacity(0), location: 1),
                        ],
                        startPoint: .top,
                        endPoint: .bottom
                    )
                    .frame(height: topInset + 8)
                    .ignoresSafeArea(edges: .top)
                    .allowsHitTesting(false)
                }
            }
    }
}

private struct MacClearInitialFocusBridge: NSViewRepresentable {
    final class Coordinator {
        var didClear = false
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeNSView(context: Context) -> NSView {
        let view = NSView()
        scheduleClear(for: view, coordinator: context.coordinator)
        return view
    }

    func updateNSView(_ nsView: NSView, context: Context) {
        scheduleClear(for: nsView, coordinator: context.coordinator)
    }

    private func scheduleClear(for view: NSView, coordinator: Coordinator) {
        guard !coordinator.didClear else { return }
        DispatchQueue.main.async { [weak view] in
            guard let window = view?.window, !coordinator.didClear else { return }
            coordinator.didClear = true
            window.makeFirstResponder(nil)
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) { [weak window] in
                window?.makeFirstResponder(nil)
            }
        }
    }
}

private final class MacWindowObserverView: NSView {
    var onVisibilityChange: ((Bool) -> Void)?
    private weak var observedWindow: NSWindow?
    private var tokens: [NSObjectProtocol] = []

    deinit {
        removeObservers()
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        bindWindow(window)
        DispatchQueue.main.async { [weak self] in
            self?.evaluateVisibility()
        }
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
        observedWindow = win
        let nc = NotificationCenter.default
        tokens.append(nc.addObserver(forName: NSApplication.didHideNotification, object: NSApp, queue: .main) { [weak self] _ in
            self?.evaluateVisibility()
        })
        tokens.append(nc.addObserver(forName: NSApplication.didUnhideNotification, object: NSApp, queue: .main) { [weak self] _ in
            self?.evaluateVisibility()
        })
        guard let win else { return }
        let names: [Notification.Name] = [
            NSWindow.didChangeOcclusionStateNotification,
            NSWindow.didMiniaturizeNotification,
            NSWindow.didDeminiaturizeNotification,
        ]
        for name in names {
            tokens.append(nc.addObserver(forName: name, object: win, queue: .main) { [weak self] _ in
                self?.evaluateVisibility()
            })
        }
        tokens.append(nc.addObserver(forName: NSWindow.willCloseNotification, object: win, queue: .main) { [weak self] _ in
            self?.onVisibilityChange?(false)
        })
    }

    func evaluateVisibility() {
        guard let win = window else { return }
        let isVisible = !(NSApp?.isHidden ?? false)
            && win.isVisible
            && !win.isMiniaturized
            && win.occlusionState.contains(.visible)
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

    func body(content: Content) -> some View {
        content
            .environment(\.hubWindowVisible, visible)
            .background(MacWindowVisibilityBridge(visible: $visible))
    }
}
#else
private struct IOSWindowVisibilityModifier: ViewModifier {
    @Environment(\.scenePhase) private var scenePhase

    func body(content: Content) -> some View {
        content.environment(\.hubWindowVisible, scenePhase == .active)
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
        if #available(iOS 26.0, *) {
            ToolbarSpacer(.fixed, placement: .topBarLeading)
        }
        #elseif os(macOS)
        if #available(macOS 26.0, *) {
            ToolbarSpacer(.fixed, placement: .navigation)
        }
        #endif
    }
}

struct HubSplitLeadingToolbar<First: View, Second: View, Third: View>: ToolbarContent {
    @ViewBuilder var first: () -> First
    @ViewBuilder var second: () -> Second
    @ViewBuilder var third: () -> Third

    init(
        @ViewBuilder first: @escaping () -> First,
        @ViewBuilder second: @escaping () -> Second,
        @ViewBuilder third: @escaping () -> Third
    ) {
        self.first = first
        self.second = second
        self.third = third
    }

    init(
        @ViewBuilder first: @escaping () -> First,
        @ViewBuilder second: @escaping () -> Second
    ) where Third == EmptyView {
        self.first = first
        self.second = second
        self.third = { EmptyView() }
    }

    var body: some ToolbarContent {
        #if os(iOS)
        ToolbarItem(placement: .topBarLeading) {
            first()
        }
        if #available(iOS 26.0, *) {
            ToolbarSpacer(.fixed, placement: .topBarLeading)
        }
        ToolbarItem(placement: .topBarLeading) {
            second()
        }
        if Third.self != EmptyView.self {
            if #available(iOS 26.0, *) {
                ToolbarSpacer(.fixed, placement: .topBarLeading)
            }
            ToolbarItem(placement: .topBarLeading) {
                third()
            }
        }
        #elseif os(macOS)
        ToolbarItem(placement: .navigation) {
            first()
        }
        if #available(macOS 26.0, *) {
            ToolbarSpacer(.fixed, placement: .navigation)
        }
        ToolbarItem(placement: .navigation) {
            second()
        }
        if Third.self != EmptyView.self {
            if #available(macOS 26.0, *) {
                ToolbarSpacer(.fixed, placement: .navigation)
            }
            ToolbarItem(placement: .navigation) {
                third()
            }
        }
        #endif
    }
}

extension ToolbarContent {
    @ToolbarContentBuilder
    func hubSharedBackgroundHidden() -> some ToolbarContent {
        #if os(iOS)
        if #available(iOS 26.0, *) {
            self.sharedBackgroundVisibility(.hidden)
        } else {
            self
        }
        #elseif os(macOS)
        if #available(macOS 26.0, *) {
            self.sharedBackgroundVisibility(.hidden)
        } else {
            self
        }
        #else
        self
        #endif
    }
}

struct HubToolbarImageMenu<MenuContent: View>: View {
    let title: String
    let image: PlatformImage?
    let fallbackSystemImage: String
    let helpText: String
    @ViewBuilder var content: () -> MenuContent

    var body: some View {
        #if os(macOS)
        Menu {
            content()
        } label: {
            Label {
                Text(title)
                    .lineLimit(1)
                    .truncationMode(.tail)
            } icon: {
                if let image {
                    Image(platform: image)
                        .renderingMode(.original)
                } else {
                    Image(systemName: fallbackSystemImage)
                }
            }
            .labelStyle(.titleAndIcon)
            .frame(maxWidth: 128)
        }
        .menuIndicator(.visible)
        .help(helpText)
        .accessibilityLabel(helpText)
        .accessibilityValue(title)
        #else
        Menu {
            content()
        } label: {
            HStack(spacing: 5) {
                if let image {
                    Image(platform: image)
                        .renderingMode(.original)
                } else {
                    Image(systemName: fallbackSystemImage)
                }
                Text(title)
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .dynamicTypeSize(...DynamicTypeSize.large)
                    .lineLimit(1)
                    .truncationMode(.tail)
                Image(systemName: "chevron.down")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .dynamicTypeSize(...DynamicTypeSize.large)
                    .foregroundStyle(.secondary)
            }
            .padding(.horizontal, 4)
            .frame(minHeight: 44)
            .contentShape(Rectangle())
        }
        .accessibilityLabel(helpText)
        .accessibilityValue(title)
        #endif
    }
}

extension View {
    @ViewBuilder
    func inlineNavTitle() -> some View {
        #if os(iOS)
        self.navigationBarTitleDisplayMode(.inline)
        #else
        self
        #endif
    }

    @ViewBuilder
    func hubHiddenNavBar(_ hidden: Bool) -> some View {
        #if os(iOS)
        self.toolbar(hidden ? .hidden : .automatic, for: .navigationBar)
        #else
        self
        #endif
    }

    @ViewBuilder
    func hubChatTopScrollEdge(fadeColor: Color? = nil) -> some View {
        #if os(iOS) || os(macOS)
        if #available(iOS 26.0, macOS 26.0, *) {
            self.scrollEdgeEffectStyle(.soft, for: .top)
        } else {
            #if os(macOS)
            if let fadeColor {
                self.modifier(MacTopScrollFadeModifier(fadeColor: fadeColor))
            } else {
                self
            }
            #else
            self
            #endif
        }
        #else
        self
        #endif
    }

    @ViewBuilder
    func hubNavPrincipalPill(interactive: Bool = true) -> some View {
        #if os(iOS)
        if #available(iOS 26.0, *) {
            if interactive {
                self
                    .padding(.horizontal, 12)
                    .padding(.vertical, 8)
                    .frame(minHeight: 44)
                    .glassEffect(.regular.interactive(), in: Capsule())
            } else {
                self
                    .padding(.horizontal, 12)
                    .padding(.vertical, 8)
                    .frame(minHeight: 44)
                    .glassEffect(.regular, in: Capsule())
            }
        } else {
            self
                .padding(.horizontal, 6)
                .frame(minHeight: 44)
        }
        #else
        self
            .padding(.horizontal, 6)
            .fixedSize(horizontal: true, vertical: false)
        #endif
    }

    @ViewBuilder
    func noAutocap() -> some View {
        #if os(iOS)
        self.textInputAutocapitalization(.never)
        #else
        self
        #endif
    }

    @ViewBuilder
    func numberPadKeyboard() -> some View {
        #if os(iOS)
        self.keyboardType(.numberPad)
        #else
        self
        #endif
    }

    @ViewBuilder
    func urlKeyboard() -> some View {
        #if os(iOS)
        self.keyboardType(.URL).textContentType(.URL)
        #else
        self
        #endif
    }

    func hubTouchTarget(minWidth: CGFloat? = nil, minHeight: CGFloat? = nil) -> some View {
        self
            .frame(minWidth: minWidth ?? platformMinHitTarget, minHeight: minHeight ?? platformMinHitTarget)
            .contentShape(Rectangle())
    }

    func hubCompactPillHitTarget() -> some View {
        self
            .frame(minHeight: platformMinHitTarget)
            .contentShape(Rectangle())
    }

    @ViewBuilder
    func hubKeyboardDoneToolbar() -> some View {
        #if os(iOS)
        self.toolbar {
            ToolbarItemGroup(placement: .keyboard) {
                Spacer()
                Button(L.t("done")) {
                    hubDismissKeyboard()
                }
            }
        }
        #else
        self
        #endif
    }

    @ViewBuilder
    func hubCompactMediumDetents(_ compact: Bool) -> some View {
        if compact {
            self.presentationDetents([.medium, .large])
        } else {
            self
        }
    }

    @ViewBuilder
    func hubListSectionSpacing(_ spacing: CGFloat) -> some View {
        #if os(iOS)
        self.listSectionSpacing(spacing)
        #else
        self
        #endif
    }

    @ViewBuilder
    func glassRowContainer(spacing: CGFloat = 10) -> some View {
        #if os(iOS)
        if #available(iOS 26.0, *) {
            GlassEffectContainer(spacing: spacing) {
                self
            }
        } else {
            self
        }
        #else
        self
        #endif
    }

    @ViewBuilder
    func hubStageFloatingBarBackground(fallbackFill: Color) -> some View {
        #if os(iOS)
        if #available(iOS 26.0, *) {
            self.glassEffect(.regular.interactive(), in: Capsule())
        } else {
            self.background(fallbackFill, in: Capsule())
        }
        #else
        self.background(fallbackFill, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
        #endif
    }

    @ViewBuilder
    func macSeamlessWindowToolbar() -> some View {
        #if os(macOS)
        modifier(MacSeamlessWindowToolbarModifier())
        #else
        self
        #endif
    }

    @ViewBuilder
    func hubBorderlessMenu() -> some View {
        #if os(macOS)
        self.menuStyle(.borderlessButton)
        #else
        self
        #endif
    }

    @ViewBuilder
    func hubSheetFrame(width: CGFloat, height: CGFloat) -> some View {
        #if os(macOS)
        self.frame(
            minWidth: min(width, 360),
            idealWidth: width,
            maxWidth: width,
            minHeight: min(height, 360),
            idealHeight: height,
            maxHeight: height
        )
        #else
        self
        #endif
    }

    @ViewBuilder
    func hubHoverEffect() -> some View {
        #if os(iOS)
        self.hoverEffect(.highlight)
        #else
        self
        #endif
    }

    @ViewBuilder
    func hubDropAttachments(isTargeted: Binding<Bool>? = nil, onDrop: @escaping ([URL]) -> Void) -> some View {
        self.onDrop(of: [.fileURL, .image, .item], isTargeted: isTargeted) { providers in
            hubResolveDropProviders(providers, completion: onDrop)
            return !providers.isEmpty
        }
    }

    func hubTrackPasteboardAttachments(_ hasAttachments: Binding<Bool>) -> some View {
        #if canImport(AppKit)
        self.modifier(MacPasteboardTracker(has: hasAttachments))
        #else
        self.modifier(IOSPasteboardTracker(has: hasAttachments))
        #endif
    }

    @ViewBuilder
    func hubTrackCommandModifier(_ isHeld: Binding<Bool>) -> some View {
        #if os(macOS)
        self.modifier(MacCommandModifierTracker(isHeld: isHeld))
        #else
        self
        #endif
    }

    @ViewBuilder
    func hubClearInitialFocus() -> some View {
        #if os(macOS)
        self.background(MacClearInitialFocusBridge())
        #else
        self
        #endif
    }

    @ViewBuilder
    func hubTrackWindowVisibility() -> some View {
        #if os(macOS)
        modifier(MacWindowVisibilityModifier())
        #else
        modifier(IOSWindowVisibilityModifier())
        #endif
    }

    @ViewBuilder
    func hubCompactHorizontalSizeClassOverride(_ compact: Bool, fallback: UserInterfaceSizeClass?) -> some View {
        #if os(iOS)
        self.environment(\.horizontalSizeClass, compact ? .compact : fallback)
        #else
        self
        #endif
    }

    @ViewBuilder
    func hubDesktopChromeHidden(_ hidden: Bool) -> some View {
        #if os(macOS)
        self.toolbar(hidden ? .hidden : .visible, for: .windowToolbar)
        #elseif os(iOS)
        self
            .toolbar(hidden ? .hidden : .visible, for: .navigationBar)
            .statusBarHidden(hidden)
            .persistentSystemOverlays(hidden ? .hidden : .automatic)
        #else
        self
        #endif
    }

    @ViewBuilder
    func hubStageFullscreenEdges(_ fullscreen: Bool) -> some View {
        if fullscreen {
            self.ignoresSafeArea(.container, edges: .all)
        } else {
            self
        }
    }

    @ViewBuilder
    func hubRemoveSidebarToggle() -> some View {
        #if os(iOS) || os(macOS)
        self.toolbar(removing: .sidebarToggle)
        #else
        self
        #endif
    }

    @ViewBuilder
    func hubStageNavigationBarBackground(_ color: Color, visible: Bool) -> some View {
        #if os(iOS)
        self
            .toolbarBackground(color, for: .navigationBar)
            .toolbarBackground(visible ? .visible : .hidden, for: .navigationBar)
        #else
        self
        #endif
    }

    @ViewBuilder
    func hubStageToolbarTabFrame(tabCount: Int, maxWidth: CGFloat? = nil, contentWidth: CGFloat = 0) -> some View {
        let cap = max(140, maxWidth ?? 560)
        let fallback = min(cap, CGFloat(max(tabCount, 1)) * 136 + 52)
        let resolved = contentWidth > 1 ? min(cap, max(contentWidth, 88)) : fallback
        #if os(iOS)
        self.frame(width: resolved, alignment: .leading)
        #else
        self.frame(minWidth: min(88, cap), idealWidth: resolved, maxWidth: cap, alignment: .leading)
        #endif
    }

    @ViewBuilder
    func hubBindWindowFullscreen(
        controller: PlatformWindowFullscreenController,
        onSystemChange: @escaping (Bool) -> Void
    ) -> some View {
        #if os(macOS)
        self.background(
            MacWindowFullscreenBridge(
                controller: controller,
                onSystemChange: onSystemChange
            )
        )
        #else
        self
        #endif
    }
}

var platformSupportsDisplayFullscreen: Bool {
    #if os(macOS)
    return true
    #else
    return false
    #endif
}

@MainActor
@Observable
final class PlatformWindowFullscreenController {
    private(set) var isSystemFullscreen: Bool = false
    fileprivate var onApply: ((Bool) -> Void)?
    fileprivate var readWindowFullscreen: (() -> Bool)?

    var currentWindowFullscreen: Bool {
        readWindowFullscreen?() ?? isSystemFullscreen
    }

    func setSystemFullscreen(_ active: Bool) {
        onApply?(active)
    }

    fileprivate func syncFromWindow(_ active: Bool) {
        if isSystemFullscreen != active {
            isSystemFullscreen = active
        }
    }
}

#if os(macOS)
private final class MacWindowFullscreenObserverView: NSView {
    weak var controller: PlatformWindowFullscreenController? {
        didSet { bindController() }
    }
    var onSystemChange: ((Bool) -> Void)?

    private weak var observedWindow: NSWindow?
    private var tokens: [NSObjectProtocol] = []
    private var isTransitioning = false
    private var isEnteringFullScreen = false
    private var desiredFullScreen: Bool?
    private var transitionFallbackWork: DispatchWorkItem?

    deinit {
        transitionFallbackWork?.cancel()
        removeObservers()
    }

    override func viewDidMoveToWindow() {
        super.viewDidMoveToWindow()
        bindWindow(window)
        bindController()
        let current = isWindowFullScreen
        DispatchQueue.main.async { [weak self] in
            MainActor.assumeIsolated {
                self?.controller?.syncFromWindow(current)
                self?.reconcileDesiredIfNeeded()
            }
        }
    }

    private var isWindowFullScreen: Bool {
        guard let win = window else { return false }
        return win.styleMask.contains(.fullScreen)
    }

    private var effectiveWindowFullScreen: Bool {
        if isTransitioning {
            return isEnteringFullScreen
        }
        return isWindowFullScreen
    }

    private func bindController() {
        guard let controller else { return }
        controller.onApply = { [weak self] want in
            self?.applyDesiredFullScreen(want)
        }
        controller.readWindowFullscreen = { [weak self] in
            self?.effectiveWindowFullScreen ?? false
        }
        controller.syncFromWindow(isWindowFullScreen)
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
                guard let self, self.isTransitioning else { return }
                self.isTransitioning = false
                self.isEnteringFullScreen = false
                self.desiredFullScreen = nil
                let active = self.isWindowFullScreen
                self.controller?.syncFromWindow(active)
                self.onSystemChange?(active)
            }
        }
        transitionFallbackWork = item
        DispatchQueue.main.asyncAfter(deadline: .now() + 1.5, execute: item)
    }

    private func bindWindow(_ win: NSWindow?) {
        guard win !== observedWindow || tokens.isEmpty else { return }
        removeObservers()
        observedWindow = win
        guard let win else { return }
        let nc = NotificationCenter.default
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
        desiredFullScreen = nil
        isTransitioning = true
        isEnteringFullScreen = want
        scheduleTransitionFallback()
        if want && !win.collectionBehavior.contains(.fullScreenPrimary) && !win.collectionBehavior.contains(.fullScreenAuxiliary) {
            win.collectionBehavior.insert(.fullScreenPrimary)
        }
        win.toggleFullScreen(nil)
    }
}

private struct MacWindowFullscreenBridge: NSViewRepresentable {
    var controller: PlatformWindowFullscreenController
    var onSystemChange: (Bool) -> Void

    func makeNSView(context: Context) -> MacWindowFullscreenObserverView {
        let view = MacWindowFullscreenObserverView()
        view.controller = controller
        view.onSystemChange = onSystemChange
        return view
    }

    func updateNSView(_ nsView: MacWindowFullscreenObserverView, context: Context) {
        nsView.controller = controller
        nsView.onSystemChange = onSystemChange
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
    @ViewBuilder
    func hubInspectorToolbarTitle(_ title: String?) -> some View {
        #if os(macOS)
        self.toolbar {
            if let title, !title.isEmpty {
                if #available(macOS 26.0, *) {
                    ToolbarItem(placement: .principal) {
                        Text(title)
                            .font(AppFont.font(.cardTitle, weight: .semibold))
                            .foregroundStyle(.primary)
                            .lineLimit(1)
                            .padding(.horizontal, 10)
                            .fixedSize(horizontal: true, vertical: false)
                    }
                    .sharedBackgroundVisibility(.hidden)
                } else {
                    ToolbarItem(placement: .principal) {
                        Text(title)
                            .font(AppFont.font(.cardTitle, weight: .semibold))
                            .foregroundStyle(.primary)
                            .lineLimit(1)
                            .padding(.horizontal, 10)
                            .fixedSize(horizontal: true, vertical: false)
                    }
                }
            }
        }
        #else
        self
        #endif
    }

    @ViewBuilder
    func hubSplitInspector<Panel: View>(
        isPresented: Binding<Bool>,
        @ViewBuilder panel: @escaping () -> Panel
    ) -> some View {
        self.inspector(isPresented: isPresented, content: panel)
    }
}

func normalizeThemePref(_ raw: String?) -> String {
    switch raw {
    case "light", "dark": return raw!
    default: return "system"
    }
}

@MainActor
@Observable
final class PlatformAppearance {
    static let shared = PlatformAppearance()

    private(set) var systemDark: Bool

    #if os(macOS)
    @ObservationIgnored private var appearanceObservation: NSKeyValueObservation?
    @ObservationIgnored private var themeNotificationToken: NSObjectProtocol?

    private init() {
        systemDark = Self.readSystemDark()
        themeNotificationToken = DistributedNotificationCenter.default().addObserver(
            forName: Notification.Name("AppleInterfaceThemeChangedNotification"),
            object: nil,
            queue: .main
        ) { [weak self] _ in
            Task { @MainActor [weak self] in
                guard let self else { return }
                let dark = Self.readSystemDark()
                if self.systemDark != dark {
                    self.systemDark = dark
                }
            }
        }
        installAppObserverIfNeeded()
    }

    func installAppObserverIfNeeded() {
        guard appearanceObservation == nil, let app = NSApp else { return }
        appearanceObservation = app.observe(\.effectiveAppearance, options: [.new]) { [weak self] app, _ in
            Task { @MainActor [weak self] in
                guard let self, app.appearance == nil else { return }
                let dark = app.effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
                if self.systemDark != dark {
                    self.systemDark = dark
                }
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
        if app.appearance?.name != desired?.name {
            app.appearance = desired
        }
    }

    func apply(themePref: String) {
        applyNativeAppearance(themePref: themePref)
        if normalizeThemePref(themePref) == "system" {
            let dark = Self.readSystemDark()
            if systemDark != dark {
                systemDark = dark
            }
        }
    }

    func updateSystemDark(_ dark: Bool) {
        if systemDark != dark {
            systemDark = dark
        }
    }

    private static func readSystemDark() -> Bool {
        if let app = NSApp, app.appearance == nil {
            return app.effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
        }
        return UserDefaults.standard.string(forKey: "AppleInterfaceStyle") == "Dark"
    }
    #elseif os(iOS)
    private init() {
        systemDark = Self.readSystemDark()
    }

    func applyNativeAppearance(themePref: String, window: UIWindow? = nil) {
        let style: UIUserInterfaceStyle
        switch normalizeThemePref(themePref) {
        case "light": style = .light
        case "dark": style = .dark
        default: style = .unspecified
        }
        if let window, window.overrideUserInterfaceStyle != style {
            window.overrideUserInterfaceStyle = style
        }
        for scene in UIApplication.shared.connectedScenes {
            guard let windowScene = scene as? UIWindowScene else { continue }
            for win in windowScene.windows where win.overrideUserInterfaceStyle != style {
                win.overrideUserInterfaceStyle = style
            }
        }
    }

    func apply(themePref: String) {
        applyNativeAppearance(themePref: themePref)
        if normalizeThemePref(themePref) == "system" {
            let dark = Self.readSystemDark()
            if systemDark != dark {
                systemDark = dark
            }
        }
    }

    func syncSystemDark(from window: UIWindow? = nil) {
        let dark = Self.readSystemDark(preferredWindow: window)
        if systemDark != dark {
            systemDark = dark
        }
    }

    private static func readSystemDark(preferredWindow: UIWindow? = nil) -> Bool {
        if let style = preferredWindow?.windowScene?.traitCollection.userInterfaceStyle, style != .unspecified {
            return style == .dark
        }
        for scene in UIApplication.shared.connectedScenes {
            guard let windowScene = scene as? UIWindowScene else { continue }
            let style = windowScene.traitCollection.userInterfaceStyle
            if style != .unspecified {
                return style == .dark
            }
        }
        return UITraitCollection.current.userInterfaceStyle == .dark
    }
    #else
    private init() {
        systemDark = false
    }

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
    var themePref: String = "system"
    var forceDark: Bool = false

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
        self.themePref = themePref
        self.forceDark = forceDark
        PlatformAppearance.shared.applyNativeAppearance(themePref: themePref)
        if let win = window {
            let desired: NSAppearance? = forceDark ? NSAppearance(named: .darkAqua) : nil
            if win.appearance?.name != desired?.name {
                win.appearance = desired
            }
        }
        syncSystemDarkIfFollowing()
    }

    private func syncSystemDarkIfFollowing() {
        guard !forceDark,
              normalizeThemePref(themePref) == "system",
              NSApp?.appearance == nil,
              window?.appearance == nil else { return }
        let dark = effectiveAppearance.bestMatch(from: [.darkAqua, .aqua]) == .darkAqua
        DispatchQueue.main.async {
            PlatformAppearance.shared.updateSystemDark(dark)
        }
    }
}

private struct MacThemeObserverBridge: NSViewRepresentable {
    var themePref: String
    var forceDark: Bool

    func makeNSView(context: Context) -> MacThemeObserverView {
        let view = MacThemeObserverView()
        view.apply(themePref: themePref, forceDark: forceDark)
        return view
    }

    func updateNSView(_ nsView: MacThemeObserverView, context: Context) {
        nsView.apply(themePref: themePref, forceDark: forceDark)
    }
}
#elseif os(iOS)
private final class IOSThemeObserverView: UIView {
    var themePref: String = "system"
    private var traitRegistration: (any UITraitChangeRegistration)?

    override init(frame: CGRect) {
        super.init(frame: frame)
        isHidden = true
        isUserInteractionEnabled = false
        traitRegistration = registerForTraitChanges([UITraitUserInterfaceStyle.self]) { (view: IOSThemeObserverView, _) in
            DispatchQueue.main.async { [weak view] in
                PlatformAppearance.shared.syncSystemDark(from: view?.window)
            }
        }
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) has not been implemented")
    }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        PlatformAppearance.shared.applyNativeAppearance(themePref: themePref, window: window)
        DispatchQueue.main.async { [weak self] in
            PlatformAppearance.shared.syncSystemDark(from: self?.window)
        }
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

    func updateUIView(_ uiView: IOSThemeObserverView, context: Context) {
        uiView.apply(themePref: themePref)
    }
}
#endif

extension View {
    @ViewBuilder
    func hubApplyTheme(_ themePref: String, forceDark: Bool = false) -> some View {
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
    /// 对话滚动锚点：仅在首次加载与内容不足一屏时锚定底部，不在 `body` 中动态切换 `.sizeChanges`，
    /// 避免与 `LazyVStack` 估算行高和 `onScrollGeometryChange` 形成布局循环。
    @ViewBuilder
    func hubChatScrollAnchor() -> some View {
        if #available(iOS 18.0, macOS 15.0, *) {
            self.defaultScrollAnchor(.bottom, for: .initialOffset)
        } else {
            self.defaultScrollAnchor(.bottom)
        }
    }
}

/// 收起软键盘但保留当前搜索状态（macOS 无软键盘，不改变焦点）。
@MainActor
func hubDismissKeyboard() {
    #if os(iOS)
    UIApplication.shared.sendAction(#selector(UIResponder.resignFirstResponder), to: nil, from: nil, for: nil)
    #endif
}

extension Notification.Name {
    static let hubFocusSearch = Notification.Name("pebble.focusSearch")
    static let hubFocusChatSearch = Notification.Name("pebble.focusChatSearch")
    static let hubOpenSettings = Notification.Name("pebble.openSettings")
    static let hubNewBot = Notification.Name("pebble.newBot")
    static let hubOpenDesktop = Notification.Name("pebble.openDesktop")
    static let hubOpenUnboxPermissions = Notification.Name("pebble.openUnboxPermissions")
}

@MainActor
func platformAuthenticateLocal(reason: String) async -> Bool {
    let ctx = LAContext()
    var err: NSError?
    guard ctx.canEvaluatePolicy(.deviceOwnerAuthentication, error: &err) else {
        return true
    }
    return await withCheckedContinuation { cont in
        ctx.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason) { ok, _ in
            cont.resume(returning: ok)
        }
    }
}

var platformSupportsHardwareHEVC: Bool {
    VTIsHardwareDecodeSupported(kCMVideoCodecType_HEVC)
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

var platformDesktopClientName: String {
    #if os(macOS)
    return "macos"
    #else
    return "ios"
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
    static let shared = PlatformDesktopIdentityStore()
    private let lock = NSLock()
    private var _hostId = ""
    private var _nodeId = ""

    func update(hostId: String, nodeId: String) {
        lock.lock()
        _hostId = hostId.trimmingCharacters(in: .whitespacesAndNewlines)
        _nodeId = nodeId.trimmingCharacters(in: .whitespacesAndNewlines)
        lock.unlock()
    }

    func snapshot() -> (hostId: String, nodeId: String) {
        lock.lock()
        let pair = (_hostId, _nodeId)
        lock.unlock()
        return pair
    }
}

@MainActor
func platformOpenDesktopPrivacySettings(permission: String, hub: HubStore, target: String) {
    Task {
        _ = try? await hub.requestDesktopPermission(target: target, permission: permission, openSettings: true)
    }
    #if os(macOS)
    let isThisMac = hub.isLocalDesktopTarget(target)
        && (hub.effectiveClientSameHost
            ?? (hub.managedMode ? !hub.managedIsRemote : DesktopTargetResolver.isLoopbackURL(hub.baseURL)))
    if isThisMac {
        let pane: String
        switch permission {
        case "accessibility":
            pane = "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"
        default:
            pane = "x-apple.systempreferences:com.apple.preference.security?Privacy_ScreenCapture"
        }
        if let url = URL(string: pane) {
            openSystemSettingsURL(url)
        }
    }
    #endif
}

@MainActor
func platformRelaunchPebbleApp() {
    #if os(macOS)
    let bundlePath = Bundle.main.bundleURL.path
    DesktopHostManager.shared.shutdown()
    let proc = Process()
    proc.executableURL = URL(fileURLWithPath: "/bin/sh")
    proc.arguments = ["-c", "sleep 0.4; /usr/bin/open -n \"$1\"", "_", bundlePath]
    try? proc.run()
    NSApp.terminate(nil)
    #endif
}

let hubComposerMaxInputHeight: CGFloat = {
    #if canImport(AppKit)
    return 132
    #else
    return 156
    #endif
}()

struct HubComposerTextView: View {
    @Binding var text: String
    var placeholder: String
    var focusTrigger: Int = 0
    @Binding var pendingCursorOffset: Int?
    var minHeight: CGFloat = composerControlHeight
    var maxHeight: CGFloat = hubComposerMaxInputHeight
    var canSubmit: () -> Bool = { false }
    var onSubmit: (Bool) -> Void = { _ in }
    var onPasteAttachments: (([URL], [Data], Int?) -> Void)? = nil

    @Environment(\.palette) private var p
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @State private var textHeight: CGFloat?
    @State private var hasMarkedText = false

    private var resolvedMinHeight: CGFloat {
        max(minHeight, ceil(AppFont.scaledPointSize(.body, for: dynamicTypeSize) + 20))
    }

    var body: some View {
        representable
            .frame(height: min(max(textHeight ?? resolvedMinHeight, resolvedMinHeight), maxHeight))
            .overlay(alignment: .topLeading) {
                if text.isEmpty && !hasMarkedText {
                    Text(placeholder)
                        .font(AppFont.font(.body))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .padding(.leading, 16)
                        .padding(.top, 12)
                        .allowsHitTesting(false)
                }
            }
            .accessibilityIdentifier("chat.composer.input")
    }

    @ViewBuilder
    private var representable: some View {
        #if canImport(AppKit)
        HubMacComposerText(
            text: $text,
            pendingCursorOffset: $pendingCursorOffset,
            font: AppFont.platformFont(.body),
            color: NSColor(p.text),
            focusTrigger: focusTrigger,
            minHeight: minHeight,
            maxHeight: maxHeight,
            canSubmit: canSubmit,
            onSubmit: onSubmit,
            onPasteAttachments: onPasteAttachments,
            onMarkedTextChange: { marked in
                if hasMarkedText != marked {
                    hasMarkedText = marked
                }
            }
        ) { h in
            if textHeight != h {
                textHeight = h
            }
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
            canSubmit: canSubmit,
            onSubmit: onSubmit,
            onPasteAttachments: onPasteAttachments
        ) { h in
            if textHeight != h {
                textHeight = h
            }
        }
        #endif
    }
}

#if canImport(AppKit)

private struct HubMacComposerText: NSViewRepresentable {
    @Binding var text: String
    @Binding var pendingCursorOffset: Int?
    var font: NSFont
    var color: NSColor
    var focusTrigger: Int
    var minHeight: CGFloat
    var maxHeight: CGFloat
    var canSubmit: () -> Bool
    var onSubmit: (Bool) -> Void
    var onPasteAttachments: (([URL], [Data], Int?) -> Void)?
    var onMarkedTextChange: (Bool) -> Void
    var onHeightChange: (CGFloat) -> Void

    final class Coordinator {
        var lastFocusTrigger: Int = 0
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeNSView(context: Context) -> HubComposerTextContainer {
        HubComposerTextContainer()
    }

    func updateNSView(_ container: HubComposerTextContainer, context: Context) {
        container.minHeight = minHeight
        container.maxHeight = maxHeight
        container.onHeightChange = onHeightChange
        container.onMarkedTextChange = onMarkedTextChange
        container.onTextChange = { next in
            if text != next {
                text = next
            }
        }
        let tv = container.textView
        tv.canSubmit = canSubmit
        tv.onSubmit = onSubmit
        tv.onPasteAttachments = onPasteAttachments
        if tv.font != font { tv.font = font }
        tv.textColor = color
        tv.insertionPointColor = color
        if !tv.hasMarkedText(), tv.string != text {
            tv.string = text
            let len = (text as NSString).length
            let desired: Int
            if let req = pendingCursorOffset {
                desired = max(0, min(req, len))
                DispatchQueue.main.async {
                    if pendingCursorOffset == req {
                        pendingCursorOffset = nil
                    }
                }
            } else {
                desired = len
            }
            tv.setSelectedRange(NSRange(location: desired, length: 0))
            tv.scrollRangeToVisible(NSRange(location: desired, length: 0))
        } else if let req = pendingCursorOffset, !tv.hasMarkedText() {
            let len = (tv.string as NSString).length
            let clamped = max(0, min(req, len))
            tv.setSelectedRange(NSRange(location: clamped, length: 0))
            DispatchQueue.main.async {
                if pendingCursorOffset == req {
                    pendingCursorOffset = nil
                }
            }
        }
        container.syncMarkedTextState(async: true)
        container.recomputeHeight(async: true)
        if focusTrigger != context.coordinator.lastFocusTrigger {
            context.coordinator.lastFocusTrigger = focusTrigger
            DispatchQueue.main.async {
                if let window = tv.window, window.firstResponder !== tv {
                    window.makeFirstResponder(tv)
                }
            }
        }
    }
}

final class HubComposerTextContainer: NSView, NSTextViewDelegate {
    let scrollView = NSScrollView()
    let textView = HubNSComposerTextView(frame: .zero)
    var onHeightChange: ((CGFloat) -> Void)?
    var onTextChange: ((String) -> Void)?
    var onMarkedTextChange: ((Bool) -> Void)?
    var minHeight: CGFloat = composerControlHeight
    var maxHeight: CGFloat = hubComposerMaxInputHeight
    private var lastHeight: CGFloat = 0
    private var lastMeasuredWidth: CGFloat = 0
    private var lastMeasuredLen: Int = -1
    private var lastReportedMarkedText: Bool = false

    init() {
        super.init(frame: .zero)
        scrollView.borderType = .noBorder
        scrollView.hasVerticalScroller = false
        scrollView.hasHorizontalScroller = false
        scrollView.drawsBackground = false
        scrollView.translatesAutoresizingMaskIntoConstraints = false
        addSubview(scrollView)
        NSLayoutConstraint.activate([
            scrollView.leadingAnchor.constraint(equalTo: leadingAnchor),
            scrollView.trailingAnchor.constraint(equalTo: trailingAnchor),
            scrollView.topAnchor.constraint(equalTo: topAnchor),
            scrollView.bottomAnchor.constraint(equalTo: bottomAnchor),
        ])
        textView.delegate = self
        textView.onCompositionChange = { [weak self] in
            self?.handleCompositionChange()
        }
        textView.isRichText = false
        textView.allowsUndo = true
        textView.isAutomaticQuoteSubstitutionEnabled = false
        textView.isAutomaticDashSubstitutionEnabled = false
        textView.isAutomaticTextReplacementEnabled = false
        textView.drawsBackground = false
        textView.isVerticallyResizable = true
        textView.isHorizontallyResizable = false
        textView.textContainer?.widthTracksTextView = true
        textView.textContainerInset = NSSize(width: 16, height: 12)
        textView.textContainer?.lineFragmentPadding = 0
        textView.autoresizingMask = [.width]
        textView.unregisterDraggedTypes()
        scrollView.unregisterDraggedTypes()
        scrollView.documentView = textView
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) is not supported")
    }

    override func layout() {
        super.layout()
        recomputeHeight(async: true)
    }

    func recomputeHeight(async: Bool = false) {
        let strLen = (textView.string as NSString).length
        let curWidth = bounds.width
        if strLen == 0 {
            lastMeasuredWidth = curWidth
            lastMeasuredLen = 0
            scrollView.hasVerticalScroller = false
            let h = minHeight
            if abs(h - lastHeight) > 0.5 {
                lastHeight = h
                if async {
                    DispatchQueue.main.async { [weak self] in
                        self?.onHeightChange?(h)
                    }
                } else {
                    onHeightChange?(h)
                }
            }
            return
        }
        if strLen == lastMeasuredLen && abs(curWidth - lastMeasuredWidth) <= 0.5 && lastHeight > 0 {
            return
        }
        lastMeasuredWidth = curWidth
        lastMeasuredLen = strLen
        var textHeight: CGFloat = ceil(textView.font?.boundingRectForFont.height ?? 17)
        if let lm = textView.layoutManager, let container = textView.textContainer {
            if curWidth > 0 {
                let targetWidth = max(1, curWidth - textView.textContainerInset.width * 2)
                if abs(container.containerSize.width - targetWidth) > 0.5 {
                    container.containerSize = NSSize(width: targetWidth, height: .greatestFiniteMagnitude)
                }
            }
            lm.ensureLayout(for: container)
            let used = ceil(lm.usedRect(for: container).height)
            if used > 0 {
                textHeight = max(textHeight, used)
            }
        }
        let total = textHeight + textView.textContainerInset.height * 2
        let h = min(max(total, minHeight), maxHeight)
        scrollView.hasVerticalScroller = total > maxHeight + 1
        if abs(h - lastHeight) > 0.5 {
            lastHeight = h
            if async {
                DispatchQueue.main.async { [weak self] in
                    self?.onHeightChange?(h)
                }
            } else {
                onHeightChange?(h)
            }
        }
    }

    func syncMarkedTextState(async: Bool = false) {
        let hasMarked = textView.hasMarkedText() && !textView.string.isEmpty
        guard hasMarked != lastReportedMarkedText else { return }
        lastReportedMarkedText = hasMarked
        if async {
            DispatchQueue.main.async { [weak self] in
                self?.onMarkedTextChange?(hasMarked)
            }
        } else {
            onMarkedTextChange?(hasMarked)
        }
    }

    func handleCompositionChange() {
        syncMarkedTextState(async: false)
        recomputeHeight(async: false)
    }

    func textDidChange(_ notification: Notification) {
        onTextChange?(textView.string)
        syncMarkedTextState(async: false)
        recomputeHeight(async: false)
    }
}

final class HubNSComposerTextView: NSTextView {
    var canSubmit: () -> Bool = { false }
    var onSubmit: (Bool) -> Void = { _ in }
    var onPasteAttachments: (([URL], [Data], Int?) -> Void)?
    var onCompositionChange: (() -> Void)?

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
        return result
    }

    override func keyDown(with event: NSEvent) {
        let modifiers = event.modifierFlags.intersection(.deviceIndependentFlagsMask)
        let isReturn = event.keyCode == 36 || event.keyCode == 76
        if isReturn, !hasMarkedText(),
           !modifiers.contains(.shift),
           !modifiers.contains(.option),
           !modifiers.contains(.control) {
            if canSubmit() {
                onSubmit(modifiers.contains(.command))
            }
            return
        }
        super.keyDown(with: event)
    }

    override func validateUserInterfaceItem(_ item: NSValidatedUserInterfaceItem) -> Bool {
        if item.action == #selector(NSText.paste(_:)), hubPasteboardHasAttachments() {
            return true
        }
        return super.validateUserInterfaceItem(item)
    }

    override func paste(_ sender: Any?) {
        if let onPasteAttachments, let (urls, images) = hubExtractPasteboardAttachments() {
            onPasteAttachments(urls, images, selectedRange().location)
            return
        }
        super.paste(sender)
    }
}

#else

private struct HubIOSComposerText: UIViewRepresentable {
    @Binding var text: String
    @Binding var pendingCursorOffset: Int?
    var font: UIFont
    var color: UIColor
    var focusTrigger: Int
    var minHeight: CGFloat
    var maxHeight: CGFloat
    var canSubmit: () -> Bool
    var onSubmit: (Bool) -> Void
    var onPasteAttachments: (([URL], [Data], Int?) -> Void)?
    var onHeightChange: (CGFloat) -> Void

    final class Coordinator {
        var lastFocusTrigger: Int = 0
    }

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeUIView(context: Context) -> HubUIComposerContainer {
        HubUIComposerContainer()
    }

    func updateUIView(_ container: HubUIComposerContainer, context: Context) {
        container.minHeight = minHeight
        container.maxHeight = maxHeight
        container.onHeightChange = onHeightChange
        container.onTextChange = { next in
            if text != next {
                text = next
            }
        }
        let tv = container.textView
        tv.canSubmit = canSubmit
        tv.onSubmit = onSubmit
        tv.onPasteAttachments = onPasteAttachments
        if tv.font != font { tv.font = font }
        tv.textColor = color
        if tv.markedTextRange == nil, tv.text != text {
            tv.text = text
            let len = (text as NSString).length
            let desired: Int
            if let req = pendingCursorOffset {
                desired = max(0, min(req, len))
                DispatchQueue.main.async {
                    if pendingCursorOffset == req {
                        pendingCursorOffset = nil
                    }
                }
            } else {
                desired = len
            }
            tv.selectedRange = NSRange(location: desired, length: 0)
        } else if let req = pendingCursorOffset, tv.markedTextRange == nil {
            let len = (tv.text as NSString).length
            let clamped = max(0, min(req, len))
            tv.selectedRange = NSRange(location: clamped, length: 0)
            DispatchQueue.main.async {
                if pendingCursorOffset == req {
                    pendingCursorOffset = nil
                }
            }
        }
        container.recomputeHeight(async: true)
        if focusTrigger != context.coordinator.lastFocusTrigger {
            context.coordinator.lastFocusTrigger = focusTrigger
            DispatchQueue.main.async {
                if !tv.isFirstResponder {
                    _ = tv.becomeFirstResponder()
                }
            }
        }
    }
}

final class HubUIComposerContainer: UIView, UITextViewDelegate {
    let textView = HubUIComposerTextView(frame: .zero)
    var onHeightChange: ((CGFloat) -> Void)?
    var onTextChange: ((String) -> Void)?
    var minHeight: CGFloat = composerControlHeight
    var maxHeight: CGFloat = hubComposerMaxInputHeight
    private var lastHeight: CGFloat = 0
    private var lastMeasuredWidth: CGFloat = 0
    private var lastMeasuredLen: Int = -1

    init() {
        super.init(frame: .zero)
        textView.translatesAutoresizingMaskIntoConstraints = false
        addSubview(textView)
        NSLayoutConstraint.activate([
            textView.leadingAnchor.constraint(equalTo: leadingAnchor),
            textView.trailingAnchor.constraint(equalTo: trailingAnchor),
            textView.topAnchor.constraint(equalTo: topAnchor),
            textView.bottomAnchor.constraint(equalTo: bottomAnchor),
        ])
        textView.delegate = self
        textView.isScrollEnabled = false
        textView.backgroundColor = .clear
        textView.textContainer.lineFragmentPadding = 0
        textView.textContainerInset = UIEdgeInsets(top: 12, left: 16, bottom: 8, right: 16)
    }

    required init?(coder: NSCoder) {
        fatalError("init(coder:) is not supported")
    }

    override func layoutSubviews() {
        super.layoutSubviews()
        recomputeHeight(async: true)
    }

    func recomputeHeight(async: Bool = false) {
        let width = bounds.width > 1 ? bounds.width : UIScreen.main.bounds.width
        let fit = textView.sizeThatFits(CGSize(width: width, height: .greatestFiniteMagnitude))
        let singleLine = ceil((textView.font?.lineHeight ?? 20) + textView.textContainerInset.top + textView.textContainerInset.bottom)
        let needed = max(fit.height, singleLine)
        let capped = needed > maxHeight + 1
        if textView.isScrollEnabled != capped {
            textView.isScrollEnabled = capped
        }
        let h = min(max(needed, minHeight), maxHeight)
        if abs(h - lastHeight) > 0.5 {
            lastHeight = h
            if async {
                DispatchQueue.main.async { [weak self] in
                    self?.onHeightChange?(h)
                }
            } else {
                onHeightChange?(h)
            }
        }
    }

    func textViewDidChange(_ textView: UITextView) {
        onTextChange?(textView.text)
        recomputeHeight(async: false)
    }
}

final class HubUIComposerTextView: UITextView {
    var canSubmit: () -> Bool = { false }
    var onSubmit: (Bool) -> Void = { _ in }
    var onPasteAttachments: (([URL], [Data], Int?) -> Void)?

    override var keyCommands: [UIKeyCommand]? {
        var cmds = super.keyCommands ?? []
        let sendCmd = UIKeyCommand(input: "\r", modifierFlags: .command, action: #selector(handleCmdReturn))
        sendCmd.wantsPriorityOverSystemBehavior = true
        cmds.append(sendCmd)
        let altSendCmd = UIKeyCommand(input: "\r", modifierFlags: [.command, .alternate], action: #selector(handleAltCmdReturn))
        altSendCmd.wantsPriorityOverSystemBehavior = true
        cmds.append(altSendCmd)
        return cmds
    }

    @objc private func handleCmdReturn() {
        if canSubmit() {
            onSubmit(false)
        }
    }

    @objc private func handleAltCmdReturn() {
        if canSubmit() {
            onSubmit(true)
        }
    }

    override func canPerformAction(_ action: Selector, withSender sender: Any?) -> Bool {
        if action == #selector(UIResponderStandardEditActions.paste(_:)), hubPasteboardHasAttachments() {
            return true
        }
        return super.canPerformAction(action, withSender: sender)
    }

    override func paste(_ sender: Any?) {
        if let onPasteAttachments, let (urls, images) = hubExtractPasteboardAttachments() {
            onPasteAttachments(urls, images, selectedRange.location)
            return
        }
        super.paste(sender)
    }
}

#endif

#if canImport(AppKit)
private struct MacCommandModifierTracker: ViewModifier {
    @Binding var isHeld: Bool
    @State private var monitor: Any? = nil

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

private struct MacPasteboardTracker: ViewModifier {
    @Environment(\.hubWindowVisible) private var windowVisible
    @Binding var has: Bool
    @State private var changeCount = -1

    private func refreshIfChanged() {
        let count = NSPasteboard.general.changeCount
        if count != changeCount {
            changeCount = count
            has = hubPasteboardHasAttachments()
        }
    }

    func body(content: Content) -> some View {
        content
            .onAppear { refreshIfChanged() }
            .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
                refreshIfChanged()
            }
            .task(id: windowVisible) {
                guard windowVisible else { return }
                refreshIfChanged()
                while !Task.isCancelled {
                    try? await Task.sleep(for: .seconds(2))
                    if Task.isCancelled { break }
                    refreshIfChanged()
                }
            }
    }
}
#else
private struct IOSPasteboardTracker: ViewModifier {
    @Binding var has: Bool

    func body(content: Content) -> some View {
        content
            .onAppear { has = hubPasteboardHasAttachments() }
            .onReceive(NotificationCenter.default.publisher(for: UIApplication.didBecomeActiveNotification)) { _ in
                has = hubPasteboardHasAttachments()
            }
            .onReceive(NotificationCenter.default.publisher(for: UIPasteboard.changedNotification)) { _ in
                has = hubPasteboardHasAttachments()
            }
    }
}
#endif

private let hubWebNativeImageMIMEs: Set<String> = [
    "image/png",
    "image/jpeg",
    "image/gif",
    "image/webp",
]

private func hubSniffWebImageFormat(_ data: Data) -> (mime: String, ext: String)? {
    let bytes = [UInt8](data.prefix(12))
    if bytes.count >= 8,
       bytes[0] == 0x89, bytes[1] == 0x50, bytes[2] == 0x4E, bytes[3] == 0x47,
       bytes[4] == 0x0D, bytes[5] == 0x0A, bytes[6] == 0x1A, bytes[7] == 0x0A {
        return ("image/png", "png")
    }
    if bytes.count >= 3, bytes[0] == 0xFF, bytes[1] == 0xD8, bytes[2] == 0xFF {
        return ("image/jpeg", "jpg")
    }
    if bytes.count >= 6,
       bytes[0] == 0x47, bytes[1] == 0x49, bytes[2] == 0x46, bytes[3] == 0x38,
       (bytes[4] == 0x37 || bytes[4] == 0x39), bytes[5] == 0x61 {
        return ("image/gif", "gif")
    }
    if bytes.count >= 12,
       bytes[0] == 0x52, bytes[1] == 0x49, bytes[2] == 0x46, bytes[3] == 0x46,
       bytes[8] == 0x57, bytes[9] == 0x45, bytes[10] == 0x42, bytes[11] == 0x50 {
        return ("image/webp", "webp")
    }
    return nil
}

private func hubImageHasAlpha(_ cg: CGImage) -> Bool {
    switch cg.alphaInfo {
    case .first, .last, .premultipliedFirst, .premultipliedLast, .alphaOnly:
        return true
    default:
        return false
    }
}

private func hubJPEGData(from cg: CGImage, quality: CGFloat = 0.88) -> Data? {
    let out = NSMutableData()
    guard let dest = CGImageDestinationCreateWithData(out, UTType.jpeg.identifier as CFString, 1, nil) else {
        return nil
    }
    let opts: [CFString: Any] = [kCGImageDestinationLossyCompressionQuality: quality]
    CGImageDestinationAddImage(dest, cg, opts as CFDictionary)
    guard CGImageDestinationFinalize(dest) else { return nil }
    return out as Data
}

private func hubReplaceFilenameExtension(_ filename: String, newExt: String) -> String {
    let clean = filename.trimmingCharacters(in: .whitespacesAndNewlines)
    let stem = (clean as NSString).deletingPathExtension
    return (stem.isEmpty ? "image" : stem) + "." + newExt
}

func hubNormalizeWebImageData(_ data: Data, filename: String, mimeType: String) -> (data: Data, filename: String, mimeType: String) {
    if let sniffed = hubSniffWebImageFormat(data) {
        let curExt = (filename as NSString).pathExtension.lowercased()
        let keepExt = (sniffed.ext == "jpg" && (curExt == "jpg" || curExt == "jpeg")) || curExt == sniffed.ext
        let nextName = keepExt ? filename : hubReplaceFilenameExtension(filename, newExt: sniffed.ext)
        return (data, nextName, sniffed.mime)
    }
    if let src = CGImageSourceCreateWithData(data as CFData, nil),
       let cg = CGImageSourceCreateImageAtIndex(src, 0, [kCGImageSourceShouldCache: false] as CFDictionary) {
        if !hubImageHasAlpha(cg), let jpg = hubJPEGData(from: cg, quality: 0.88) {
            return (jpg, hubReplaceFilenameExtension(filename, newExt: "jpg"), "image/jpeg")
        }
    }
    if let png = hubPNGData(fromImageData: data) {
        return (png, hubReplaceFilenameExtension(filename, newExt: "png"), "image/png")
    }
    return (data, filename, mimeType)
}

struct HubPickedPhoto: Sendable {
    let data: Data
    let filename: String
    let mimeType: String
}

#if canImport(UIKit)
@MainActor
private func hubTopMostViewController() -> UIViewController? {
    let scenes = UIApplication.shared.connectedScenes
        .compactMap { $0 as? UIWindowScene }
    let activeScenes = scenes.filter { $0.activationState == .foregroundActive }
    let orderedScenes = activeScenes.isEmpty ? scenes : activeScenes
    let window = orderedScenes
        .flatMap(\.windows)
        .first(where: \.isKeyWindow)
        ?? orderedScenes.flatMap(\.windows).first(where: { !$0.isHidden && $0.rootViewController != nil })
    guard var top = window?.rootViewController else { return nil }
    while let presented = top.presentedViewController, !presented.isBeingDismissed {
        top = presented
    }
    return top
}

@MainActor
private final class HubPhotoPickerCoordinator: NSObject, PHPickerViewControllerDelegate, UIAdaptivePresentationControllerDelegate {
    static var active: HubPhotoPickerCoordinator?
    private let onPicked: ([HubPickedPhoto]) -> Void
    private let onError: (String) -> Void
    private var completed = false

    init(onPicked: @escaping ([HubPickedPhoto]) -> Void, onError: @escaping (String) -> Void) {
        self.onPicked = onPicked
        self.onError = onError
    }

    func presentationControllerDidDismiss(_ presentationController: UIPresentationController) {
        finishCleanup()
    }

    func picker(_ picker: PHPickerViewController, didFinishPicking results: [PHPickerResult]) {
        picker.dismiss(animated: true)
        guard !completed else { return }
        completed = true
        let onPicked = self.onPicked
        let onError = self.onError
        Self.active = nil
        guard !results.isEmpty else { return }

        let ts = Int(Date().timeIntervalSince1970)
        Task.detached(priority: .userInitiated) {
            var loaded: [HubPickedPhoto] = []
            var hadFailure = false
            for (idx, res) in results.enumerated() {
                if let item = await Self.loadPickedPhoto(from: res.itemProvider, ts: ts, idx: idx) {
                    loaded.append(item)
                } else {
                    hadFailure = true
                }
            }
            let finalLoaded = loaded
            let finalHadFailure = hadFailure
            await MainActor.run {
                if !finalLoaded.isEmpty {
                    onPicked(finalLoaded)
                }
                if finalHadFailure && finalLoaded.isEmpty {
                    onError(L.t("uploadFailed"))
                }
            }
        }
    }

    private func finishCleanup() {
        completed = true
        Self.active = nil
    }

    private static func loadPickedPhoto(from provider: NSItemProvider, ts: Int, idx: Int) async -> HubPickedPhoto? {
        let suggested = (provider.suggestedName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let preferredTypes = [UTType.jpeg.identifier, UTType.png.identifier, UTType.image.identifier]
        for typeId in preferredTypes where provider.hasItemConformingToTypeIdentifier(typeId) {
            if let fileData = await loadFileData(from: provider, typeIdentifier: typeId) {
                let rawName = fileData.filename.isEmpty
                    ? (suggested.isEmpty ? "photo_\(ts)_\(idx).jpg" : suggested)
                    : fileData.filename
                let ext = (rawName as NSString).pathExtension
                let mime = UTType(filenameExtension: ext)?.preferredMIMEType
                    ?? UTType(typeId)?.preferredMIMEType
                    ?? "image/jpeg"
                let norm = hubNormalizeWebImageData(fileData.data, filename: rawName, mimeType: mime)
                return HubPickedPhoto(data: norm.data, filename: norm.filename, mimeType: norm.mimeType)
            }
        }
        if provider.canLoadObject(ofClass: UIImage.self),
           let image = await loadUIImage(from: provider) {
            let base = suggested.isEmpty ? "photo_\(ts)_\(idx)" : suggested
            if let jpg = image.jpegData(compressionQuality: 0.88) {
                return HubPickedPhoto(data: jpg, filename: hubReplaceFilenameExtension(base, newExt: "jpg"), mimeType: "image/jpeg")
            }
            if let png = image.pngData() {
                return HubPickedPhoto(data: png, filename: hubReplaceFilenameExtension(base, newExt: "png"), mimeType: "image/png")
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
    static var active: HubDocumentPickerCoordinator?
    private let onPicked: ([URL]) -> Void

    init(onPicked: @escaping ([URL]) -> Void) {
        self.onPicked = onPicked
    }

    func documentPicker(_ controller: UIDocumentPickerViewController, didPickDocumentsAt urls: [URL]) {
        let onPicked = self.onPicked
        Self.active = nil
        if !urls.isEmpty {
            onPicked(urls)
        }
    }

    func documentPickerWasCancelled(_ controller: UIDocumentPickerViewController) {
        Self.active = nil
    }

    func presentationControllerDidDismiss(_ presentationController: UIPresentationController) {
        Self.active = nil
    }
}
#endif

@MainActor
func hubPresentPhotoPicker(
    maxSelectionCount: Int = 5,
    onPicked: @escaping @MainActor ([HubPickedPhoto]) -> Void,
    onError: @escaping @MainActor (String) -> Void
) {
    #if canImport(UIKit)
    hubDismissKeyboard()
    guard let presenter = hubTopMostViewController() else {
        onError(L.t("uploadFailed"))
        return
    }
    var config = PHPickerConfiguration()
    config.filter = .images
    config.selectionLimit = maxSelectionCount
    config.preferredAssetRepresentationMode = .compatible
    let picker = PHPickerViewController(configuration: config)
    let coord = HubPhotoPickerCoordinator(onPicked: onPicked, onError: onError)
    HubPhotoPickerCoordinator.active = coord
    picker.delegate = coord
    picker.presentationController?.delegate = coord
    presenter.present(picker, animated: true)
    #endif
}

@MainActor
func hubPresentFilePicker(
    allowsMultipleSelection: Bool = true,
    onPicked: @escaping @MainActor ([URL]) -> Void,
    onError: @escaping @MainActor (String) -> Void
) {
    #if canImport(UIKit)
    hubDismissKeyboard()
    guard let presenter = hubTopMostViewController() else {
        onError(L.t("uploadFailed"))
        return
    }
    let picker = UIDocumentPickerViewController(forOpeningContentTypes: [.item], asCopy: true)
    picker.allowsMultipleSelection = allowsMultipleSelection
    let coord = HubDocumentPickerCoordinator(onPicked: onPicked)
    HubDocumentPickerCoordinator.active = coord
    picker.delegate = coord
    picker.presentationController?.delegate = coord
    presenter.present(picker, animated: true)
    #elseif canImport(AppKit)
    let panel = NSOpenPanel()
    panel.allowsMultipleSelection = allowsMultipleSelection
    panel.canChooseFiles = true
    panel.canChooseDirectories = false
    panel.allowedContentTypes = [.item]
    let finish: (NSApplication.ModalResponse) -> Void = { resp in
        if resp == .OK, !panel.urls.isEmpty {
            onPicked(panel.urls)
        }
    }
    if let window = NSApp.keyWindow ?? NSApp.mainWindow {
        panel.beginSheetModal(for: window, completionHandler: finish)
    } else {
        panel.begin(completionHandler: finish)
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
            if let tempURL, let data = try? Data(contentsOf: tempURL), let pngURL = hubDroppedItemToPNGURL(data) {
                DispatchQueue.main.async { completion(pngURL) }
                return
            }
            provider.loadItem(forTypeIdentifier: UTType.image.identifier, options: nil) { item, _ in
                let pngURL = hubDroppedItemToPNGURL(item)
                DispatchQueue.main.async { completion(pngURL) }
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

private func hubDroppedItemToPNGURL(_ item: Any?) -> URL? {
    let png: Data?
    switch item {
    case let image as PlatformImage:
        png = hubPNGData(from: image)
    case let data as Data:
        png = hubPNGData(fromImageData: data)
    case let url as URL:
        if let data = try? Data(contentsOf: url) {
            png = hubPNGData(fromImageData: data)
        } else {
            png = nil
        }
    default:
        png = nil
    }
    guard let png else { return nil }
    let dir = FileManager.default.temporaryDirectory
        .appendingPathComponent("hub-drop-\(UUID().uuidString)", isDirectory: true)
    do {
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let url = dir.appendingPathComponent("dropped-image.png", isDirectory: false)
        try png.write(to: url)
        return url
    } catch {
        return nil
    }
}

private func hubPNGData(fromImageData data: Data) -> Data? {
    if let src = CGImageSourceCreateWithData(data as CFData, nil) {
        let uti = CGImageSourceGetType(src) as String? ?? UTType.png.identifier
        if uti == UTType.png.identifier { return data }
        if let cg = CGImageSourceCreateImageAtIndex(src, 0, [kCGImageSourceShouldCache: false] as CFDictionary) {
            let out = NSMutableData()
            if let dest = CGImageDestinationCreateWithData(out, UTType.png.identifier as CFString, 1, nil) {
                CGImageDestinationAddImage(dest, cg, nil)
                if CGImageDestinationFinalize(dest) {
                    return out as Data
                }
            }
        }
    }
    if let image = PlatformImage(data: data) {
        return hubPNGData(from: image)
    }
    return nil
}

func hubPNGData(from image: PlatformImage) -> Data? {
    #if canImport(AppKit)
    if let cg = image.cgImage(forProposedRect: nil, context: nil, hints: nil) {
        let out = NSMutableData()
        if let dest = CGImageDestinationCreateWithData(out, UTType.png.identifier as CFString, 1, nil) {
            CGImageDestinationAddImage(dest, cg, nil)
            if CGImageDestinationFinalize(dest) {
                return out as Data
            }
        }
    }
    return nil
    #else
    return image.pngData()
    #endif
}

#if canImport(AppKit)

private func hubPasteboardTypeIsImage(_ type: NSPasteboard.PasteboardType) -> Bool {
    guard let uti = UTType(type.rawValue) else { return false }
    return uti.conforms(to: .image)
}

@MainActor
func hubPasteboardHasAttachments() -> Bool {
    let pb = NSPasteboard.general
    guard let types = pb.types else { return false }
    if types.contains(.fileURL) { return true }
    let plainText = pb.string(forType: .string)?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    guard plainText.isEmpty else { return false }
    return types.contains { hubPasteboardTypeIsImage($0) }
}

@MainActor
func hubExtractPasteboardAttachments() -> ([URL], [Data])? {
    let pb = NSPasteboard.general
    if let read = pb.readObjects(forClasses: [NSURL.self], options: [.urlReadingFileURLsOnly: true]) as? [URL],
       !read.isEmpty {
        return (read, [])
    }
    let plainText = pb.string(forType: .string)?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    guard plainText.isEmpty else { return nil }
    var images: [Data] = []
    if let types = pb.types, types.contains(where: hubPasteboardTypeIsImage) {
        let preferredTypes: [NSPasteboard.PasteboardType] = [
            .png,
            NSPasteboard.PasteboardType(UTType.jpeg.identifier),
            NSPasteboard.PasteboardType(UTType.gif.identifier),
            NSPasteboard.PasteboardType(UTType.webP.identifier),
            NSPasteboard.PasteboardType(UTType.heic.identifier),
            .tiff,
        ]
        for ptype in preferredTypes {
            if let raw = pb.data(forType: ptype), let png = hubPNGData(fromImageData: raw) {
                images = [png]
                break
            }
        }
        if images.isEmpty, let nsImg = NSImage(pasteboard: pb), let png = hubPNGData(from: nsImg) {
            images = [png]
        }
    }
    guard !images.isEmpty else { return nil }
    return ([], images)
}

#else

@MainActor
func hubPasteboardHasAttachments() -> Bool {
    UIPasteboard.general.hasImages
}

@MainActor
func hubExtractPasteboardAttachments() -> ([URL], [Data])? {
    let pb = UIPasteboard.general
    var images: [Data] = []
    if pb.hasImages {
        if let imgs = pb.images, !imgs.isEmpty {
            images = imgs.compactMap { hubPNGData(from: $0) }
        } else if let img = pb.image, let png = hubPNGData(from: img) {
            images = [png]
        } else {
            let candidates = [
                UTType.png.identifier,
                UTType.jpeg.identifier,
                UTType.gif.identifier,
                UTType.webP.identifier,
                UTType.heic.identifier,
            ]
            for tid in candidates {
                if let raw = pb.data(forPasteboardType: tid), let png = hubPNGData(fromImageData: raw) {
                    images = [png]
                    break
                }
            }
        }
    }
    guard !images.isEmpty else { return nil }
    return ([], images)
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
                .first { $0.activationState == .foregroundActive }
                ?? (UIApplication.shared.connectedScenes.first as? UIWindowScene)
            if let win = scene?.windows.first(where: { $0.isKeyWindow }) ?? scene?.windows.first {
                pop.sourceView = win
                let y = win.safeAreaInsets.top + 88
                pop.sourceRect = CGRect(x: max(20, win.bounds.maxX - 88), y: y, width: 1, height: 1)
                pop.permittedArrowDirections = .any
            }
        }
        return vc
    }

    func updateUIViewController(_ uiViewController: UIActivityViewController, context: Context) {}
}
#endif

enum DesktopHapticKind {
    case tap
    case rightClick
    case dragStart
    case selection
}

@MainActor
func platformTriggerDesktopHaptic(_ kind: DesktopHapticKind) {
    #if os(iOS)
    switch kind {
    case .tap:
        UIImpactFeedbackGenerator(style: .light).impactOccurred()
    case .rightClick:
        UIImpactFeedbackGenerator(style: .medium).impactOccurred()
    case .dragStart:
        UIImpactFeedbackGenerator(style: .rigid).impactOccurred()
    case .selection:
        UISelectionFeedbackGenerator().selectionChanged()
    }
    #endif
}

#if os(iOS)
private final class BackspaceDetectingUITextField: UITextField {
    var onEmptyBackspace: (() -> Void)?

    override func deleteBackward() {
        let isEmpty = (text ?? "").isEmpty && markedTextRange == nil
        super.deleteBackward()
        if isEmpty {
            onEmptyBackspace?()
        }
    }
}

struct DesktopBackspaceTextField: UIViewRepresentable {
    let placeholder: String
    @Binding var text: String
    @Binding var isFocused: Bool
    let textColor: Color
    let onSubmit: () -> Void
    let onEmptyBackspace: () -> Void

    func makeCoordinator() -> Coordinator {
        Coordinator(self)
    }

    func makeUIView(context: Context) -> UITextField {
        let tf = BackspaceDetectingUITextField()
        tf.delegate = context.coordinator
        tf.borderStyle = .none
        tf.backgroundColor = .clear
        tf.font = AppFont.platformFont(.body)
        tf.adjustsFontForContentSizeCategory = true
        tf.textColor = UIColor(textColor)
        tf.tintColor = UIColor(textColor)
        tf.returnKeyType = .send
        tf.autocorrectionType = .no
        tf.autocapitalizationType = .none
        tf.spellCheckingType = .no
        tf.attributedPlaceholder = NSAttributedString(
            string: placeholder,
            attributes: [.foregroundColor: UIColor(textColor).withAlphaComponent(0.55)]
        )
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

    func sizeThatFits(_ proposal: ProposedViewSize, uiView: UITextField, context: Context) -> CGSize? {
        let intrinsic = uiView.intrinsicContentSize
        let width = proposal.width ?? max(120, intrinsic.width)
        let height = max(24, ceil(intrinsic.height))
        return CGSize(width: width, height: height)
    }

    func updateUIView(_ uiView: UITextField, context: Context) {
        context.coordinator.parent = self
        if let btf = uiView as? BackspaceDetectingUITextField {
            btf.onEmptyBackspace = { [weak coord = context.coordinator] in
                coord?.parent.onEmptyBackspace()
            }
        }
        if uiView.markedTextRange == nil, (uiView.text ?? "") != text {
            uiView.text = text
        }
        uiView.textColor = UIColor(textColor)
        uiView.tintColor = UIColor(textColor)
        uiView.attributedPlaceholder = NSAttributedString(
            string: placeholder,
            attributes: [.foregroundColor: UIColor(textColor).withAlphaComponent(0.55)]
        )
        if isFocused && !uiView.isFirstResponder {
            DispatchQueue.main.async {
                if self.isFocused && !uiView.isFirstResponder && uiView.window != nil {
                    uiView.becomeFirstResponder()
                }
            }
        } else if !isFocused && uiView.isFirstResponder {
            DispatchQueue.main.async {
                if !self.isFocused && uiView.isFirstResponder {
                    uiView.resignFirstResponder()
                }
            }
        }
    }

    final class Coordinator: NSObject, UITextFieldDelegate {
        var parent: DesktopBackspaceTextField

        init(_ parent: DesktopBackspaceTextField) {
            self.parent = parent
        }

        @objc func textChanged(_ sender: UITextField) {
            let next = sender.text ?? ""
            if parent.text != next {
                parent.text = next
            }
        }

        func textFieldDidBeginEditing(_ textField: UITextField) {
            if !parent.isFocused {
                DispatchQueue.main.async {
                    self.parent.isFocused = true
                }
            }
        }

        func textFieldDidEndEditing(_ textField: UITextField) {
            if parent.isFocused {
                DispatchQueue.main.async {
                    self.parent.isFocused = false
                }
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
    let placeholder: String
    @Binding var text: String
    @Binding var isFocused: Bool
    let textColor: Color
    let onSubmit: () -> Void
    let onEmptyBackspace: () -> Void

    @FocusState private var localFocused: Bool

    var body: some View {
        TextField(placeholder, text: $text)
            .textFieldStyle(.plain)
            .font(AppFont.font(.body))
            .foregroundStyle(textColor)
            .focused($localFocused)
            .onSubmit { onSubmit() }
            .onKeyPress(.delete) {
                guard text.isEmpty else { return .ignored }
                onEmptyBackspace()
                return .handled
            }
            .onChange(of: isFocused) { _, next in
                if localFocused != next {
                    localFocused = next
                }
            }
            .onChange(of: localFocused) { _, next in
                if isFocused != next {
                    isFocused = next
                }
            }
            .onAppear {
                if isFocused {
                    localFocused = true
                }
            }
    }
}
#endif
