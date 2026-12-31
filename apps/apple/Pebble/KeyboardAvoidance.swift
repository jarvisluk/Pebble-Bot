import CoreGraphics; import Observation; import SwiftUI
#if canImport(UIKit)
import UIKit
#endif
enum KeyboardDockGeometry {
    static func overlapRect(keyboardFrameInWindow: CGRect, windowBounds: CGRect) -> CGRect {
        guard windowBounds.width > 0, windowBounds.height > 0 else { return .null }
        guard keyboardFrameInWindow.width > 0, keyboardFrameInWindow.height > 0 else { return .null }
        let intersection = keyboardFrameInWindow.intersection(windowBounds)
        guard !intersection.isNull, intersection.height >= 1, intersection.width >= 1 else { return .null }
        return intersection
    }

    static func isDockedFullWidth(keyboardFrameInWindow: CGRect, windowBounds: CGRect, bottomDockTolerance: CGFloat = 6, fullWidthTolerance: CGFloat = 16) -> Bool {
        let intersection = overlapRect(keyboardFrameInWindow: keyboardFrameInWindow, windowBounds: windowBounds)
        guard !intersection.isNull else { return false }
        guard keyboardFrameInWindow.minY < windowBounds.maxY - 1 else { return false }
        let isDockedToBottom = keyboardFrameInWindow.maxY >= windowBounds.maxY - bottomDockTolerance
        let spansWindowWidth = intersection.width >= windowBounds.width - fullWidthTolerance
        return isDockedToBottom && spansWindowWidth
    }

    static func dockedOverlapHeight(keyboardFrameInWindow: CGRect, windowBounds: CGRect, bottomDockTolerance: CGFloat = 6, fullWidthTolerance: CGFloat = 16) -> CGFloat {
        guard isDockedFullWidth(
            keyboardFrameInWindow: keyboardFrameInWindow,
            windowBounds: windowBounds,
            bottomDockTolerance: bottomDockTolerance,
            fullWidthTolerance: fullWidthTolerance
        ) else { return 0 }
        return overlapRect(keyboardFrameInWindow: keyboardFrameInWindow, windowBounds: windowBounds).height
    }

    /// Resolves whether SwiftUI keyboard safe-area avoidance should remain active (`true`)
    /// or be suppressed (`false`, e.g. for floating/split/undocked keyboards on iPad or iPhone Duo).
    static func shouldAvoidKeyboard(
        keyboardFrameInWindow: CGRect,
        windowBounds: CGRect,
        isKeyboardHidden: Bool = false,
        bottomDockTolerance: CGFloat = 6,
        fullWidthTolerance: CGFloat = 16
    ) -> Bool {
        if isKeyboardHidden { return true }
        guard windowBounds.width > 0, windowBounds.height > 0 else { return true }
        // Floating/split keyboards can emit zero-height or empty frames while active; suppress avoidance.
        guard keyboardFrameInWindow.width > 0, keyboardFrameInWindow.height > 0 else { return false }
        // Keyboard sliding completely below the window bottom edge is dismissed/hiding; restore normal safe area.
        if keyboardFrameInWindow.minY >= windowBounds.maxY - 1 { return true }
        return isDockedFullWidth(
            keyboardFrameInWindow: keyboardFrameInWindow,
            windowBounds: windowBounds,
            bottomDockTolerance: bottomDockTolerance,
            fullWidthTolerance: fullWidthTolerance
        )
    }

    /// Bottom inset reserved for the remote desktop canvas when the soft keyboard accessory bar is active.
    /// Floating/split keyboards only reserve the accessory bar height instead of adding a phantom full-height gap.
    static func effectiveDesktopKeyboardBottomInset(
        showAccessoryBar: Bool,
        isDockedFullWidth: Bool,
        softKeyboardVisibleHeight: CGFloat,
        accessoryBarHeight: CGFloat = 56
    ) -> CGFloat {
        guard showAccessoryBar else { return 0 }
        return (isDockedFullWidth ? max(0, softKeyboardVisibleHeight) : 0) + accessoryBarHeight
    }

    @MainActor
    static var currentIsDockedFullWidth: Bool {
        #if canImport(UIKit)
        return KeyboardAvoidanceMonitor.shared.isDockedFullWidth
        #else
        return true
        #endif
    }
}
#if canImport(UIKit)
@MainActor @Observable
final class KeyboardAvoidanceMonitor {
    static let shared = KeyboardAvoidanceMonitor(); private(set) var isDockedFullWidth = true
    @ObservationIgnored
    private var tokens: [NSObjectProtocol] = []
    private init() {
        let nc = NotificationCenter.default
        tokens.append(nc.addObserver(forName: UIResponder.keyboardWillShowNotification, object: nil, queue: .main) { [weak self] note in
            let userInfo = note.userInfo
            MainActor.assumeIsolated { self?.handleFrameChange(userInfo: userInfo, isDidChange: false) }
        })
        tokens.append(nc.addObserver(forName: UIResponder.keyboardWillChangeFrameNotification, object: nil, queue: .main) { [weak self] note in
            let userInfo = note.userInfo
            MainActor.assumeIsolated { self?.handleFrameChange(userInfo: userInfo, isDidChange: false) }
        })
        tokens.append(nc.addObserver(forName: UIResponder.keyboardDidChangeFrameNotification, object: nil, queue: .main) { [weak self] note in
            let userInfo = note.userInfo
            MainActor.assumeIsolated { self?.handleFrameChange(userInfo: userInfo, isDidChange: true) }
        })
        tokens.append(nc.addObserver(forName: UIResponder.keyboardWillHideNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.setDocked(true) }
        })
        tokens.append(nc.addObserver(forName: UIResponder.keyboardDidHideNotification, object: nil, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.setDocked(true) }
        })
    }
    private func handleFrameChange(userInfo: [AnyHashable: Any]?, isDidChange: Bool) {
        guard let endFrame = userInfo?[UIResponder.keyboardFrameEndUserInfoKey] as? CGRect,
              let window = activeWindow() else {
            if isDidChange { setDocked(true) }
            return
        }
        let localEnd = window.convert(endFrame, from: window.screen.coordinateSpace)
        let docked = KeyboardDockGeometry.shouldAvoidKeyboard(
            keyboardFrameInWindow: localEnd,
            windowBounds: window.bounds,
            isKeyboardHidden: false
        )
        setDocked(docked)
    }
    private func setDocked(_ next: Bool) { guard isDockedFullWidth != next else { return }; isDockedFullWidth = next }
    func activeWindow() -> UIWindow? { let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }; if let active = scenes.first(where: { $0.activationState == .foregroundActive }) { if let key = active.windows.first(where: \.isKeyWindow) { return key }; if let visible = active.windows.first(where: { !$0.isHidden }) { return visible } }; for scene in scenes { if let key = scene.windows.first(where: \.isKeyWindow) { return key } }; return scenes.first?.windows.first }
}
private struct UndockedKeyboardIgnoreModifier: ViewModifier {
    private let monitor = KeyboardAvoidanceMonitor.shared; func body(content: Content) -> some View { content.ignoresSafeArea(monitor.isDockedFullWidth ? [] : .keyboard, edges: .bottom) }
}
private final class HubIOSKeyboardDismissTapView: UIView, UIGestureRecognizerDelegate {
    private weak var attachedHostView: UIView?
    private lazy var tapRecognizer: UITapGestureRecognizer = {
        let tap = UITapGestureRecognizer(target: self, action: #selector(handleTap))
        tap.cancelsTouchesInView = false
        tap.delaysTouchesBegan = false
        tap.delaysTouchesEnded = false
        tap.delegate = self
        return tap
    }()

    private func syncHostAttachment() {
        let target: UIView? = (window != nil) ? (superview?.superview ?? superview) : nil
        if attachedHostView !== target {
            attachedHostView?.removeGestureRecognizer(tapRecognizer)
            attachedHostView = target
            target?.addGestureRecognizer(tapRecognizer)
        }
    }

    override func didMoveToSuperview() {
        super.didMoveToSuperview()
        syncHostAttachment()
    }

    override func didMoveToWindow() {
        super.didMoveToWindow()
        syncHostAttachment()
    }

    override func willMove(toWindow newWindow: UIWindow?) {
        super.willMove(toWindow: newWindow)
        if newWindow == nil {
            attachedHostView?.removeGestureRecognizer(tapRecognizer)
            attachedHostView = nil
        }
    }

    @objc private func handleTap() {
        hubDismissKeyboard()
    }

    func gestureRecognizer(_ gestureRecognizer: UIGestureRecognizer, shouldReceive touch: UITouch) -> Bool {
        guard !bounds.isEmpty, bounds.contains(touch.location(in: self)) else { return false }
        var cur: UIView? = touch.view
        while let v = cur, v !== attachedHostView {
            if v is UIControl || v is UITextField || v is UITextView {
                return false
            }
            cur = v.superview
        }
        return true
    }

    func gestureRecognizer(
        _ gestureRecognizer: UIGestureRecognizer,
        shouldRecognizeSimultaneouslyWith otherGestureRecognizer: UIGestureRecognizer
    ) -> Bool {
        true
    }
}
private struct HubIOSKeyboardDismissBridge: UIViewRepresentable {
    func makeUIView(context: Context) -> HubIOSKeyboardDismissTapView {
        let v = HubIOSKeyboardDismissTapView()
        v.isUserInteractionEnabled = false
        v.backgroundColor = .clear
        return v
    }
    func updateUIView(_ uiView: HubIOSKeyboardDismissTapView, context: Context) {}
}
#endif
extension View {
    @ViewBuilder func hubIgnoreUndockedKeyboard() -> some View {
        #if os(iOS)
        self.modifier(UndockedKeyboardIgnoreModifier())
        #else
        self
        #endif
    }
    @ViewBuilder func hubDismissKeyboardOnTap() -> some View {
        #if os(iOS)
        self
            .background {
                HubIOSKeyboardDismissBridge()
                    .accessibilityHidden(true)
            }
        #else
        self
        #endif
    }
}
