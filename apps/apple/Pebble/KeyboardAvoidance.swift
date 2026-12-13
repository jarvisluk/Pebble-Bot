import CoreGraphics
import Observation
import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

enum KeyboardDockGeometry {
    static func isDockedFullWidth(
        keyboardFrameInWindow: CGRect,
        windowBounds: CGRect,
        bottomDockTolerance: CGFloat = 6,
        fullWidthTolerance: CGFloat = 16
    ) -> Bool {
        guard windowBounds.width > 0, windowBounds.height > 0 else { return false }
        guard keyboardFrameInWindow.width > 0, keyboardFrameInWindow.height > 0 else { return false }

        let intersection = keyboardFrameInWindow.intersection(windowBounds)
        guard !intersection.isNull, intersection.height >= 1, intersection.width >= 1 else {
            return false
        }
        guard keyboardFrameInWindow.minY < windowBounds.maxY - 1 else {
            return false
        }

        let isDockedToBottom = keyboardFrameInWindow.maxY >= windowBounds.maxY - bottomDockTolerance
        let spansWindowWidth = intersection.width >= windowBounds.width - fullWidthTolerance
        return isDockedToBottom && spansWindowWidth
    }
}

#if canImport(UIKit)
@MainActor
@Observable
final class KeyboardAvoidanceMonitor {
    static let shared = KeyboardAvoidanceMonitor()

    private(set) var isDockedFullWidth = false

    @ObservationIgnored
    private var tokens: [NSObjectProtocol] = []

    private init() {
        let nc = NotificationCenter.default
        tokens.append(nc.addObserver(
            forName: UIResponder.keyboardWillChangeFrameNotification,
            object: nil,
            queue: .main
        ) { [weak self] note in
            let userInfo = note.userInfo
            MainActor.assumeIsolated {
                self?.handleFrameChange(userInfo: userInfo, isDidChange: false)
            }
        })
        tokens.append(nc.addObserver(
            forName: UIResponder.keyboardDidChangeFrameNotification,
            object: nil,
            queue: .main
        ) { [weak self] note in
            let userInfo = note.userInfo
            MainActor.assumeIsolated {
                self?.handleFrameChange(userInfo: userInfo, isDidChange: true)
            }
        })
        tokens.append(nc.addObserver(
            forName: UIResponder.keyboardDidHideNotification,
            object: nil,
            queue: .main
        ) { [weak self] _ in
            MainActor.assumeIsolated {
                self?.setDocked(false, duration: 0)
            }
        })
    }

    private func handleFrameChange(userInfo: [AnyHashable: Any]?, isDidChange: Bool) {
        guard let endFrame = userInfo?[UIResponder.keyboardFrameEndUserInfoKey] as? CGRect,
              let window = activeWindow() else {
            if isDidChange {
                setDocked(false, duration: 0)
            }
            return
        }

        let localEnd = window.convert(endFrame, from: window.screen.coordinateSpace)
        let docked = KeyboardDockGeometry.isDockedFullWidth(
            keyboardFrameInWindow: localEnd,
            windowBounds: window.bounds
        )
        let duration = isDidChange ? 0 : ((userInfo?[UIResponder.keyboardAnimationDurationUserInfoKey] as? Double) ?? 0)
        setDocked(docked, duration: duration)
    }

    private func setDocked(_ next: Bool, duration: Double) {
        guard isDockedFullWidth != next else { return }
        if duration > 0 {
            withAnimation(.easeOut(duration: duration)) {
                isDockedFullWidth = next
            }
        } else {
            isDockedFullWidth = next
        }
    }

    private func activeWindow() -> UIWindow? {
        let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
        if let active = scenes.first(where: { $0.activationState == .foregroundActive }) {
            if let key = active.windows.first(where: \.isKeyWindow) {
                return key
            }
            if let visible = active.windows.first(where: { !$0.isHidden }) {
                return visible
            }
        }
        for scene in scenes {
            if let key = scene.windows.first(where: \.isKeyWindow) {
                return key
            }
        }
        return scenes.first?.windows.first
    }
}

private struct UndockedKeyboardIgnoreModifier: ViewModifier {
    private let monitor = KeyboardAvoidanceMonitor.shared

    func body(content: Content) -> some View {
        content.ignoresSafeArea(monitor.isDockedFullWidth ? [] : .keyboard, edges: .bottom)
    }
}
#endif

extension View {
    @ViewBuilder
    func hubIgnoreUndockedKeyboard() -> some View {
        #if os(iOS)
        self.modifier(UndockedKeyboardIgnoreModifier())
        #else
        self
        #endif
    }

    @ViewBuilder
    func hubDismissKeyboardOnTap() -> some View {
        #if os(iOS)
        self
            .contentShape(Rectangle())
            .onTapGesture {
                hubDismissKeyboard()
            }
        #else
        self
        #endif
    }
}
