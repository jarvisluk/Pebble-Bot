// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/PebbleDirectKeyboardBridge.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import SwiftUI

#if os(iOS) // nativecheck:allow
import UIKit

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

    public init(
        isActive: Bool,
        onCommitText: @escaping (String) -> Void,
        onSpecialKey: @escaping (String) -> Void,
        onKeyboardDismissed: (() -> Void)? = nil
    ) {
        self.isActive = isActive
        self.onCommitText = onCommitText
        self.onSpecialKey = onSpecialKey
        self.onKeyboardDismissed = onKeyboardDismissed
    }

    public func makeCoordinator() -> Coordinator {
        Coordinator(
            onCommitText: onCommitText,
            onSpecialKey: onSpecialKey,
            onKeyboardDismissed: onKeyboardDismissed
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
        tf.alpha = 0.01
        tf.isAccessibilityElement = false
        tf.delegate = context.coordinator
        tf.onEmptyDeleteBackward = { [weak coordinator = context.coordinator] in
            coordinator?.onSpecialKey("Backspace")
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

        if isActive {
            if !uiView.isFirstResponder && uiView.window != nil {
                DispatchQueue.main.async {
                    if self.isActive && !uiView.isFirstResponder && uiView.window != nil {
                        uiView.becomeFirstResponder()
                    }
                }
            }
        } else if uiView.isFirstResponder {
            DispatchQueue.main.async {
                if !self.isActive && uiView.isFirstResponder {
                    uiView.resignFirstResponder()
                }
            }
        }
    }

    public final class Coordinator: NSObject, UITextFieldDelegate {
        var onCommitText: (String) -> Void
        var onSpecialKey: (String) -> Void
        var onKeyboardDismissed: (() -> Void)?
        private var isFlushing = false

        init(
            onCommitText: @escaping (String) -> Void,
            onSpecialKey: @escaping (String) -> Void,
            onKeyboardDismissed: (() -> Void)?
        ) {
            self.onCommitText = onCommitText
            self.onSpecialKey = onSpecialKey
            self.onKeyboardDismissed = onKeyboardDismissed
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
/// Cross-platform no-op stub on macOS (hardware keyboard events are handled directly by the canvas).
public struct PebbleDirectKeyboardBridge: View {
    public var isActive: Bool
    public var onCommitText: (String) -> Void
    public var onSpecialKey: (String) -> Void
    public var onKeyboardDismissed: (() -> Void)?

    public init(
        isActive: Bool,
        onCommitText: @escaping (String) -> Void,
        onSpecialKey: @escaping (String) -> Void,
        onKeyboardDismissed: (() -> Void)? = nil
    ) {
        self.isActive = isActive
        self.onCommitText = onCommitText
        self.onSpecialKey = onSpecialKey
        self.onKeyboardDismissed = onKeyboardDismissed
    }

    public var body: some View { EmptyView() }
}
#endif
