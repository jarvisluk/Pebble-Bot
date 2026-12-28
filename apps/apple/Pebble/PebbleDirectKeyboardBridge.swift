// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/PebbleDirectKeyboardBridge.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import CoreGraphics
import SwiftUI

/// Pure geometry and visibility policy for binding remote desktop / terminal keyboard accessory
/// bars strictly to the actual on-screen system software keyboard (ignoring hardware-keyboard
/// shortcut strips, dismissed frames, inactive tabs, and unfocused inputs).
public enum PebbleSoftKeyboardGeometry {
    /// Minimum visible overlap height (pt) required to treat the keyboard frame as an actual
    /// on-screen software keyboard rather than an iPadOS hardware-keyboard shortcut/prediction
    /// strip (~44–85 pt) or a dismissed zero-height rect.
    public static let minimumSoftwareKeyboardHeight: CGFloat = 120

    public static func visibleHeight(
        keyboardFrameInWindow: CGRect,
        windowBounds: CGRect
    ) -> CGFloat {
        guard windowBounds.width > 0, windowBounds.height > 0 else { return 0 }
        guard keyboardFrameInWindow.width > 0, keyboardFrameInWindow.height > 0 else { return 0 }
        let intersection = keyboardFrameInWindow.intersection(windowBounds)
        guard !intersection.isNull, intersection.width >= 1, intersection.height >= 1 else { return 0 }
        guard keyboardFrameInWindow.minY < windowBounds.maxY - 1 else { return 0 }
        return intersection.height
    }

    public static func isSoftwareKeyboardVisible(
        keyboardFrameInWindow: CGRect,
        windowBounds: CGRect,
        minHeight: CGFloat = minimumSoftwareKeyboardHeight
    ) -> Bool {
        visibleHeight(keyboardFrameInWindow: keyboardFrameInWindow, windowBounds: windowBounds) >= minHeight
    }

    public static func shouldShowAccessoryBar(
        isTouchPlatform: Bool,
        isTabActive: Bool,
        isReadOnly: Bool,
        isSceneActive: Bool,
        isSoftKeyboardVisible: Bool,
        isInputFocused: Bool
    ) -> Bool {
        isTouchPlatform && isTabActive && !isReadOnly && isSceneActive && isSoftKeyboardVisible && isInputFocused
    }
}

#if os(iOS) // nativecheck:allow
import UIKit

/// Observes UIKit keyboard notifications and exposes whether an actual system software keyboard
/// (not an external-keyboard shortcut strip) is currently visible in the active window.
@MainActor
public final class PebbleSoftKeyboardObserver: ObservableObject {
    @Published public private(set) var isVisible: Bool = false
    @Published public private(set) var visibleHeight: CGFloat = 0
    @Published public private(set) var animationDuration: Double = 0.25

    private var tokens: [NSObjectProtocol] = []

    public init() {
        let nc = NotificationCenter.default
        let frameEvents: [(Notification.Name, Bool)] = [
            (UIResponder.keyboardWillShowNotification, false),
            (UIResponder.keyboardDidShowNotification, true),
            (UIResponder.keyboardWillChangeFrameNotification, false),
            (UIResponder.keyboardDidChangeFrameNotification, true),
        ]
        for (name, isDid) in frameEvents {
            tokens.append(
                nc.addObserver(forName: name, object: nil, queue: .main) { [weak self] note in
                    let userInfo = note.userInfo
                    MainActor.assumeIsolated {
                        self?.handleFrameNotification(userInfo: userInfo, isDidEvent: isDid)
                    }
                }
            )
        }
        let hideEvents: [Notification.Name] = [
            UIResponder.keyboardWillHideNotification,
            UIResponder.keyboardDidHideNotification,
            UIApplication.willResignActiveNotification,
            UIApplication.didEnterBackgroundNotification,
        ]
        for name in hideEvents {
            tokens.append(
                nc.addObserver(forName: name, object: nil, queue: .main) { [weak self] note in
                    let duration = (note.userInfo?[UIResponder.keyboardAnimationDurationUserInfoKey] as? Double) ?? 0.25
                    MainActor.assumeIsolated {
                        self?.update(visible: false, height: 0, duration: duration)
                    }
                }
            )
        }
    }

    deinit {
        let nc = NotificationCenter.default
        for token in tokens {
            nc.removeObserver(token)
        }
    }

    private func handleFrameNotification(userInfo: [AnyHashable: Any]?, isDidEvent: Bool) {
        let duration = (userInfo?[UIResponder.keyboardAnimationDurationUserInfoKey] as? Double) ?? 0.25
        guard let endFrame = userInfo?[UIResponder.keyboardFrameEndUserInfoKey] as? CGRect,
              let window = Self.activeWindow() else {
            if isDidEvent {
                update(visible: false, height: 0, duration: duration)
            }
            return
        }
        let localEnd = window.convert(endFrame, from: window.screen.coordinateSpace)
        let overlap = PebbleSoftKeyboardGeometry.visibleHeight(
            keyboardFrameInWindow: localEnd,
            windowBounds: window.bounds
        )
        let shown = overlap >= PebbleSoftKeyboardGeometry.minimumSoftwareKeyboardHeight
        update(visible: shown, height: shown ? overlap : 0, duration: duration)
    }

    private func update(visible: Bool, height: CGFloat, duration: Double) {
        let clampedDuration = duration > 0 ? duration : 0.2
        if abs(animationDuration - clampedDuration) > 0.001 {
            animationDuration = clampedDuration
        }
        let nextHeight = visible ? height : 0
        if isVisible != visible {
            isVisible = visible
        }
        if abs(visibleHeight - nextHeight) >= 0.5 {
            visibleHeight = nextHeight
        }
    }

    private static func activeWindow() -> UIWindow? {
        let scenes = UIApplication.shared.connectedScenes.compactMap { $0 as? UIWindowScene }
        if let active = scenes.first(where: { $0.activationState == .foregroundActive }) {
            if let key = active.windows.first(where: \.isKeyWindow) { return key }
            if let visible = active.windows.first(where: { !$0.isHidden }) { return visible }
        }
        for scene in scenes {
            if let key = scene.windows.first(where: \.isKeyWindow) { return key }
        }
        return scenes.first?.windows.first
    }
}

/// Zero-footprint UIKit direct-input bridge for remote desktop sessions.
///
/// Opens the native iOS/iPadOS soft keyboard without showing a separate draft input box
/// or Submit button. Every committed character, CJK IME composition result, Backspace
/// (including on an empty buffer), Tab, and Return/Enter key streams immediately to the
/// remote host while keeping the soft keyboard open.
public struct PebbleDirectKeyboardBridge: UIViewRepresentable {
    public var isActive: Bool
    public var onCommitText: (String) -> Void
    public var onSpecialKey: (String) -> Void
    public var onKeyboardDismissed: (() -> Void)?
    public var onEditingChanged: ((Bool) -> Void)?

    public init(
        isActive: Bool,
        onCommitText: @escaping (String) -> Void,
        onSpecialKey: @escaping (String) -> Void,
        onKeyboardDismissed: (() -> Void)? = nil,
        onEditingChanged: ((Bool) -> Void)? = nil
    ) {
        self.isActive = isActive
        self.onCommitText = onCommitText
        self.onSpecialKey = onSpecialKey
        self.onKeyboardDismissed = onKeyboardDismissed
        self.onEditingChanged = onEditingChanged
    }

    public func makeCoordinator() -> Coordinator {
        Coordinator(
            onCommitText: onCommitText,
            onSpecialKey: onSpecialKey,
            onKeyboardDismissed: onKeyboardDismissed,
            onEditingChanged: onEditingChanged
        )
    }

    public func makeUIView(context: Context) -> PebbleDirectInputTextField {
        let tf = PebbleDirectInputTextField()
        tf.autocorrectionType = .no
        tf.autocapitalizationType = .none
        tf.spellCheckingType = .no
        tf.smartQuotesType = .no
        tf.smartDashesType = .no
        tf.smartInsertDeleteType = .no
        tf.keyboardType = .default
        tf.returnKeyType = .default
        tf.tintColor = .clear
        tf.textColor = .clear
        tf.backgroundColor = .clear
        // Keep alpha = 1.0 (visually invisible via clear colors inside a 1x1 frame) so UIKit
        // never treats the hidden responder as non-interactive (alpha < 0.01) and drops focus.
        tf.alpha = 1.0
        tf.isAccessibilityElement = false
        tf.delegate = context.coordinator
        tf.onEmptyDeleteBackward = { [weak coordinator = context.coordinator] in
            coordinator?.onSpecialKey("Backspace")
        }
        tf.onMovedToWindow = { [weak tf, weak coordinator = context.coordinator] in
            guard let tf, let coordinator else { return }
            coordinator.syncFocusIfNeeded(on: tf)
        }
        tf.onDetachedFromWindow = { [weak coordinator = context.coordinator] in
            coordinator?.handleWindowDetached()
        }
        tf.addTarget(
            context.coordinator,
            action: #selector(Coordinator.editingChanged(_:)),
            for: .editingChanged
        )
        return tf
    }

    public func updateUIView(_ uiView: PebbleDirectInputTextField, context: Context) {
        context.coordinator.onCommitText = onCommitText
        context.coordinator.onSpecialKey = onSpecialKey
        context.coordinator.onKeyboardDismissed = onKeyboardDismissed
        context.coordinator.onEditingChanged = onEditingChanged
        context.coordinator.desiredActive = isActive
        context.coordinator.syncFocusIfNeeded(on: uiView)
    }

    public final class Coordinator: NSObject, UITextFieldDelegate {
        var onCommitText: (String) -> Void
        var onSpecialKey: (String) -> Void
        var onKeyboardDismissed: (() -> Void)?
        var onEditingChanged: ((Bool) -> Void)?
        var desiredActive: Bool = false
        private var pendingFocusSync = false
        private var isFlushing = false

        init(
            onCommitText: @escaping (String) -> Void,
            onSpecialKey: @escaping (String) -> Void,
            onKeyboardDismissed: (() -> Void)?,
            onEditingChanged: ((Bool) -> Void)?
        ) {
            self.onCommitText = onCommitText
            self.onSpecialKey = onSpecialKey
            self.onKeyboardDismissed = onKeyboardDismissed
            self.onEditingChanged = onEditingChanged
        }

        @MainActor
        func syncFocusIfNeeded(on textField: PebbleDirectInputTextField) {
            if desiredActive {
                guard !textField.isFirstResponder, textField.window != nil else { return }
                guard !pendingFocusSync else { return }
                pendingFocusSync = true
                DispatchQueue.main.async { [weak self, weak textField] in
                    guard let self else { return }
                    self.pendingFocusSync = false
                    guard let textField, self.desiredActive, !textField.isFirstResponder, textField.window != nil else { return }
                    let focused = textField.becomeFirstResponder()
                    if !focused {
                        self.desiredActive = false
                        self.onEditingChanged?(false)
                        self.onKeyboardDismissed?()
                    }
                }
            } else if textField.isFirstResponder {
                guard !pendingFocusSync else { return }
                pendingFocusSync = true
                DispatchQueue.main.async { [weak self, weak textField] in
                    guard let self else { return }
                    self.pendingFocusSync = false
                    guard let textField, !self.desiredActive, textField.isFirstResponder else { return }
                    _ = textField.resignFirstResponder()
                }
            }
        }

        @MainActor
        func handleWindowDetached() {
            onEditingChanged?(false)
        }

        @objc func editingChanged(_ textField: UITextField) {
            guard !isFlushing else { return }
            // Wait until IME composition (e.g. Chinese pinyin / Japanese kana) commits.
            guard textField.markedTextRange == nil else { return }
            guard let text = textField.text, !text.isEmpty else { return }
            isFlushing = true
            textField.text = ""
            isFlushing = false
            dispatchCommittedText(text)
        }

        public func textFieldDidBeginEditing(_ textField: UITextField) {
            onEditingChanged?(true)
        }

        public func textFieldShouldReturn(_ textField: UITextField) -> Bool {
            // Flush any lingering uncommitted text before sending Return/Enter.
            if textField.markedTextRange == nil, let text = textField.text, !text.isEmpty {
                isFlushing = true
                textField.text = ""
                isFlushing = false
                dispatchCommittedText(text)
            }
            onSpecialKey("Enter")
            return false // Keep soft keyboard open for continuous typing.
        }

        public func textFieldDidEndEditing(_ textField: UITextField) {
            textField.text = ""
            onEditingChanged?(false)
            // Ignore transient resigns when SwiftUI briefly detaches the view during layout.
            guard textField.window != nil, desiredActive else { return }
            desiredActive = false
            onKeyboardDismissed?()
        }

        private func dispatchCommittedText(_ text: String) {
            if text == "\n" || text == "\r" {
                onSpecialKey("Enter")
                return
            }
            if text == "\t" {
                onSpecialKey("Tab")
                return
            }
            onCommitText(text)
        }
    }
}

public final class PebbleDirectInputTextField: UITextField {
    public var onEmptyDeleteBackward: (() -> Void)?
    public var onMovedToWindow: (() -> Void)?
    public var onDetachedFromWindow: (() -> Void)?

    public override func willMove(toWindow newWindow: UIWindow?) {
        super.willMove(toWindow: newWindow)
        if newWindow == nil {
            if isFirstResponder {
                _ = resignFirstResponder()
            }
            onDetachedFromWindow?()
        }
    }

    public override func didMoveToWindow() {
        super.didMoveToWindow()
        if window != nil {
            onMovedToWindow?()
        }
    }

    public override func deleteBackward() {
        let isEmptyAndUnmarked = (text ?? "").isEmpty && markedTextRange == nil
        if isEmptyAndUnmarked {
            onEmptyDeleteBackward?()
            return
        }
        super.deleteBackward()
    }
}
#else
/// Cross-platform no-op observer on macOS (no system on-screen software keyboard).
@MainActor
public final class PebbleSoftKeyboardObserver: ObservableObject {
    @Published public private(set) var isVisible: Bool = false
    @Published public private(set) var visibleHeight: CGFloat = 0
    @Published public private(set) var animationDuration: Double = 0.25

    public init() {}
}

/// Cross-platform no-op stub on macOS (hardware keyboard events are handled directly by the canvas).
public struct PebbleDirectKeyboardBridge: View {
    public var isActive: Bool
    public var onCommitText: (String) -> Void
    public var onSpecialKey: (String) -> Void
    public var onKeyboardDismissed: (() -> Void)?
    public var onEditingChanged: ((Bool) -> Void)?

    public init(
        isActive: Bool,
        onCommitText: @escaping (String) -> Void,
        onSpecialKey: @escaping (String) -> Void,
        onKeyboardDismissed: (() -> Void)? = nil,
        onEditingChanged: ((Bool) -> Void)? = nil
    ) {
        self.isActive = isActive
        self.onCommitText = onCommitText
        self.onSpecialKey = onSpecialKey
        self.onKeyboardDismissed = onKeyboardDismissed
        self.onEditingChanged = onEditingChanged
    }

    public var body: some View { EmptyView() }
}
#endif
