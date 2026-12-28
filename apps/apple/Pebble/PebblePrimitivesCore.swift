// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/PebblePrimitives.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-primitives.sh to update.

import SwiftUI

/// Canonical cross-platform SwiftUI primitives shared by Pebble (`bot-hub`)
/// and Pebble Remote Desktop (`pebble-remote-desktop`).
/// Strictly zero `#if os(...)` in shared primitives — platform bridges live in `Platform.swift`.

public struct PebblePressButtonStyle: ButtonStyle {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    private let pressedScale: CGFloat

    public init(pressedScale: CGFloat = 0.97) {
        self.pressedScale = pressedScale
    }

    public func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .scaleEffect(!reduceMotion && configuration.isPressed ? pressedScale : 1.0)
            .opacity(configuration.isPressed ? 0.88 : 1.0)
            .animation(reduceMotion ? nil : .easeOut(duration: 0.12), value: configuration.isPressed)
    }
}

public struct PebbleListRowButtonStyle: ButtonStyle {
    @Environment(\.colorScheme) private var colorScheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    public var selected: Bool
    public var cornerRadius: CGFloat
    public var fullWidth: Bool
    @State private var hovering = false

    public init(selected: Bool = false, cornerRadius: CGFloat = 12, fullWidth: Bool = true) {
        self.selected = selected
        self.cornerRadius = cornerRadius
        self.fullWidth = fullWidth
    }

    public func makeBody(configuration: Configuration) -> some View {
        let isDark = colorScheme == .dark
        let fill: Color = if selected {
            Color.primary.opacity(isDark ? 0.14 : 0.08)
        } else if configuration.isPressed {
            Color.primary.opacity(isDark ? 0.12 : 0.07)
        } else if hovering {
            Color.primary.opacity(isDark ? 0.06 : 0.04)
        } else {
            Color.clear
        }
        configuration.label
            .frame(maxWidth: fullWidth ? .infinity : nil, alignment: .leading)
            .background(
                RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                    .fill(fill)
            )
            .contentShape(RoundedRectangle(cornerRadius: cornerRadius, style: .continuous))
            .animation(reduceMotion ? nil : .easeOut(duration: 0.12), value: hovering)
            .animation(reduceMotion ? nil : .easeOut(duration: 0.10), value: configuration.isPressed)
            .onHover { hovering = $0 }
    }
}

public enum PebbleStatusTone: Sendable, Equatable {
    case neutral
    case ok
    case busy
    case danger
    case lilac

    public func dotColor(colorScheme: ColorScheme) -> Color {
        switch (self, colorScheme) {
        case (.neutral, .dark): return PebbleDesignTokens.DarkColors.mute.swiftUIColor
        case (.neutral, _): return PebbleDesignTokens.LightColors.mute.swiftUIColor
        case (.ok, .dark): return PebbleDesignTokens.DarkColors.sageInk.swiftUIColor
        case (.ok, _): return PebbleDesignTokens.LightColors.sageInk.swiftUIColor
        case (.busy, .dark): return PebbleDesignTokens.DarkColors.busy.swiftUIColor
        case (.busy, _): return PebbleDesignTokens.LightColors.busy.swiftUIColor
        case (.danger, .dark): return PebbleDesignTokens.DarkColors.danger.swiftUIColor
        case (.danger, _): return PebbleDesignTokens.LightColors.danger.swiftUIColor
        case (.lilac, .dark): return PebbleDesignTokens.DarkColors.lilacInk.swiftUIColor
        case (.lilac, _): return PebbleDesignTokens.LightColors.lilacInk.swiftUIColor
        }
    }

    public func textColor(colorScheme: ColorScheme) -> Color {
        switch (self, colorScheme) {
        case (.neutral, .dark): return PebbleDesignTokens.DarkColors.text2.swiftUIColor
        case (.neutral, _): return PebbleDesignTokens.LightColors.text2.swiftUIColor
        case (.ok, .dark): return PebbleDesignTokens.DarkColors.sageInk.swiftUIColor
        case (.ok, _): return PebbleDesignTokens.LightColors.sageInk.swiftUIColor
        case (.busy, .dark): return PebbleDesignTokens.DarkColors.busyInk.swiftUIColor
        case (.busy, _): return PebbleDesignTokens.LightColors.busyInk.swiftUIColor
        case (.danger, .dark): return PebbleDesignTokens.DarkColors.pinkInk.swiftUIColor
        case (.danger, _): return PebbleDesignTokens.LightColors.pinkInk.swiftUIColor
        case (.lilac, .dark): return PebbleDesignTokens.DarkColors.lilacInk.swiftUIColor
        case (.lilac, _): return PebbleDesignTokens.LightColors.lilacInk.swiftUIColor
        }
    }

    public func pillBackground(colorScheme: ColorScheme) -> Color {
        switch (self, colorScheme) {
        case (.neutral, .dark): return PebbleDesignTokens.DarkColors.s1.swiftUIColor
        case (.neutral, _): return PebbleDesignTokens.LightColors.s1.swiftUIColor
        case (.ok, .dark): return PebbleDesignTokens.DarkColors.sage.swiftUIColor
        case (.ok, _): return PebbleDesignTokens.LightColors.sage.swiftUIColor
        case (.busy, .dark): return PebbleDesignTokens.DarkColors.s1.swiftUIColor
        case (.busy, _): return PebbleDesignTokens.LightColors.s1.swiftUIColor
        case (.danger, .dark): return PebbleDesignTokens.DarkColors.pink.swiftUIColor
        case (.danger, _): return PebbleDesignTokens.LightColors.pink.swiftUIColor
        case (.lilac, .dark): return PebbleDesignTokens.DarkColors.lilac.swiftUIColor
        case (.lilac, _): return PebbleDesignTokens.LightColors.lilac.swiftUIColor
        }
    }
}

/// Read-only semantic status: unboxed 6pt dot + semantic text (per DESIGN.md).
public struct PebbleUnboxedStatus: View {
    @Environment(\.colorScheme) private var colorScheme
    private let text: String
    private let tone: PebbleStatusTone

    public init(_ text: String, tone: PebbleStatusTone = .neutral) {
        self.text = text
        self.tone = tone
    }

    public var body: some View {
        HStack(spacing: 6) {
            Circle()
                .fill(tone.dotColor(colorScheme: colorScheme))
                .frame(width: 6, height: 6)
            Text(text)
                .font(.footnote.weight(.semibold))
                .foregroundStyle(tone.textColor(colorScheme: colorScheme))
        }
    }
}

/// Compact semantic capsule badge (tags, protocol markers, mode badges).
public struct PebbleStatusBadge: View {
    @Environment(\.colorScheme) private var colorScheme
    private let text: String
    private let tone: PebbleStatusTone

    public init(_ text: String, tone: PebbleStatusTone = .neutral) {
        self.text = text
        self.tone = tone
    }

    public var body: some View {
        Text(text)
            .font(.caption.weight(.semibold))
            .foregroundStyle(tone.textColor(colorScheme: colorScheme))
            .padding(.horizontal, 9)
            .padding(.vertical, 3)
            .background(Capsule().fill(tone.pillBackground(colorScheme: colorScheme)))
    }
}

/// Standard Pebble rounded card container backed by canonical `--card` token.
public struct PebbleSurfaceCard<Content: View>: View {
    @Environment(\.colorScheme) private var colorScheme
    private let cornerRadius: CGFloat
    private let padding: CGFloat
    private let content: () -> Content

    public init(
        cornerRadius: CGFloat = PebbleDesignTokens.Radii.card,
        padding: CGFloat = PebbleDesignTokens.Spacing.lg,
        @ViewBuilder content: @escaping () -> Content
    ) {
        self.cornerRadius = cornerRadius
        self.padding = padding
        self.content = content
    }

    public var body: some View {
        let bg = colorScheme == .dark
            ? PebbleDesignTokens.DarkColors.card.swiftUIColor
            : PebbleDesignTokens.LightColors.card.swiftUIColor
        let stroke = Color.primary.opacity(
            colorScheme == .dark
                ? PebbleDesignTokens.Elevation.borderDarkAlpha
                : PebbleDesignTokens.Elevation.borderLightAlpha
        )

        content()
            .padding(padding)
            .background(
                RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                    .fill(bg)
            )
            .overlay(
                RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                    .strokeBorder(stroke, lineWidth: PebbleDesignTokens.Elevation.hairlineBorderWidth)
                    .allowsHitTesting(false)
            )
    }
}
