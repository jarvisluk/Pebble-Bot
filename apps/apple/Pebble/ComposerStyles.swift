import SwiftUI

#if os(macOS)
let composerControlHeight: CGFloat = 36
let composerInlineActionSize: CGFloat = 32
#else
let composerControlHeight: CGFloat = 44
let composerInlineActionSize: CGFloat = 38
#endif
let composerFieldCornerRadius: CGFloat = composerControlHeight / 2

extension View {
    @ViewBuilder
    func composerCardSurface(onCard: Bool = false) -> some View {
        #if os(iOS)
        self.modifier(IOSComposerCardSurfaceModifier(onCard: onCard))
        #else
        self.modifier(MacComposerCardSurfaceModifier(onCard: onCard))
        #endif
    }

    @ViewBuilder
    func composerInlineIconButton(onCard: Bool = false) -> some View {
        #if os(iOS)
        self.buttonStyle(IOSComposerInlineIconButtonStyle())
        #else
        self.buttonStyle(MacComposerInlineIconButtonStyle(onCard: onCard))
        #endif
    }

    @ViewBuilder
    func composerModelTriggerButton(onCard: Bool = false) -> some View {
        #if os(iOS)
        self.buttonStyle(IOSComposerModelTriggerButtonStyle())
        #else
        self.buttonStyle(MacComposerModelTriggerButtonStyle(onCard: onCard))
        #endif
    }

    @ViewBuilder
    func composerInlineSendButton(accent: Color) -> some View {
        #if os(iOS)
        self.buttonStyle(IOSComposerInlineSendButtonStyle(accent: accent))
        #else
        self.buttonStyle(MacComposerInlineSendButtonStyle(accent: accent))
        #endif
    }

    @ViewBuilder
    func composerGlassButton(onCard: Bool = false) -> some View {
        #if os(iOS)
        self.buttonStyle(IOSComposerCircleButtonStyle(onCard: onCard))
        #else
        self.buttonStyle(MacComposerCircleButtonStyle(onCard: onCard))
        #endif
    }

    @ViewBuilder
    func composerGlassField(onCard: Bool = false) -> some View {
        #if os(iOS)
        self.modifier(IOSComposerFieldModifier(onCard: onCard))
        #else
        self.modifier(MacComposerFieldModifier(onCard: onCard))
        #endif
    }

    @ViewBuilder
    func composerPermissionMenu(isPlan: Bool, onCard: Bool = false) -> some View {
        #if os(iOS)
        self.modifier(IOSComposerPillModifier(isPlan: isPlan, onCard: onCard))
        #else
        self.menuStyle(.button)
            .buttonStyle(MacComposerPillButtonStyle(isPlan: isPlan, onCard: onCard))
            .menuIndicator(.hidden)
            .fixedSize()
        #endif
    }

    @ViewBuilder
    func composerSendButton(accent: Color) -> some View {
        #if os(iOS)
        self.buttonStyle(IOSComposerSendButtonStyle(accent: accent))
        #else
        self.buttonStyle(MacComposerSendButtonStyle(accent: accent))
        #endif
    }

    @ViewBuilder
    func composerCircleFloatShadow(dark: Bool) -> some View {
        #if os(iOS)
        if #available(iOS 26.0, *) {
            self
        } else {
            self.shadow(color: .black.opacity(dark ? 0.45 : 0.14), radius: 10, y: 3)
        }
        #else
        self.shadow(color: .black.opacity(dark ? 0.45 : 0.14), radius: 10, y: 3)
        #endif
    }
}

#if os(macOS)
private struct MacComposerCardSurfaceModifier: ViewModifier {
    @Environment(\.palette) private var p
    var onCard: Bool = false

    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: 24, style: .continuous)
        let floatFill = p.float
        content
            .background(onCard ? p.s1 : floatFill, in: shape)
            .overlay(shape.stroke(p.s2, lineWidth: 1))
            .shadow(color: .black.opacity(p.dark ? 0.28 : 0.08), radius: 10, y: 3)
    }
}

private struct MacComposerInlineIconButtonStyle: ButtonStyle {
    @Environment(\.palette) private var p
    @Environment(\.isEnabled) private var isEnabled
    @State private var hovering = false
    var onCard: Bool = false

    func makeBody(configuration: Configuration) -> some View {
        let hoverFill = onCard ? p.s2 : p.s1
        let pressFill = onCard ? p.s3 : p.s2
        configuration.label
            .frame(width: composerInlineActionSize, height: composerInlineActionSize)
            .foregroundStyle(isEnabled ? p.text : p.mute)
            .background(
                Circle().fill(configuration.isPressed ? pressFill : (hovering ? hoverFill : .clear))
            )
            .contentShape(Circle())
            .onHover { hovering = $0 }
    }
}

private struct MacComposerModelTriggerButtonStyle: ButtonStyle {
    @Environment(\.palette) private var p
    @Environment(\.isEnabled) private var isEnabled
    @State private var hovering = false
    var onCard: Bool = false

    func makeBody(configuration: Configuration) -> some View {
        let hoverFill = onCard ? p.s2 : p.s1
        let pressFill = onCard ? p.s3 : p.s2
        configuration.label
            .foregroundStyle(isEnabled ? p.text : p.mute)
            .padding(.horizontal, 8)
            .frame(height: 30)
            .background(
                Capsule().fill(configuration.isPressed ? pressFill : (hovering ? hoverFill : .clear))
            )
            .contentShape(Capsule())
            .onHover { hovering = $0 }
    }
}

private struct MacComposerInlineSendButtonStyle: ButtonStyle {
    @Environment(\.palette) private var p
    @Environment(\.isEnabled) private var isEnabled
    var accent: Color

    func makeBody(configuration: Configuration) -> some View {
        let fg: Color = isEnabled ? contrastText(colorToHex(accent) ?? "#171717") : p.mute
        let bg: Color = isEnabled ? (configuration.isPressed ? accent.opacity(0.82) : accent) : p.s2
        configuration.label
            .frame(width: composerInlineActionSize, height: composerInlineActionSize)
            .foregroundStyle(fg)
            .background(Circle().fill(bg))
            .contentShape(Circle())
    }
}

private struct MacComposerCircleButtonStyle: ButtonStyle {
    @Environment(\.palette) private var p
    @Environment(\.isEnabled) private var isEnabled
    @State private var hovering = false
    var onCard: Bool = false

    func makeBody(configuration: Configuration) -> some View {
        let floatFill = p.float
        let idleFill = onCard ? p.s1 : floatFill
        let hoverFill = onCard ? p.s2 : p.s1
        configuration.label
            .frame(width: composerControlHeight, height: composerControlHeight)
            .foregroundStyle(isEnabled ? p.text : p.mute)
            .background(
                Circle().fill(configuration.isPressed ? p.s2 : (hovering ? hoverFill : idleFill))
            )
            .overlay(Circle().stroke(p.s2, lineWidth: 1))
            .contentShape(Circle())
            .onHover { hovering = $0 }
    }
}

private struct MacComposerPillButtonStyle: ButtonStyle {
    @Environment(\.palette) private var p
    @Environment(\.isEnabled) private var isEnabled
    @State private var hovering = false
    var isPlan: Bool = false
    var onCard: Bool = false

    func makeBody(configuration: Configuration) -> some View {
        let floatFill = p.float
        let idleFill = isPlan ? p.lilac : (onCard ? p.s1 : floatFill)
        let hoverFill = isPlan ? p.lilac : (onCard ? p.s2 : p.s1)
        let pressFill = isPlan ? p.lilac.opacity(0.85) : p.s2
        let fg = isPlan ? p.lilacInk : (isEnabled ? p.text2 : p.mute)
        let stroke = isPlan ? p.lilacInk.opacity(0.4) : p.s2
        configuration.label
            .foregroundStyle(fg)
            .padding(.horizontal, 12)
            .frame(height: composerControlHeight)
            .background(
                Capsule().fill(configuration.isPressed ? pressFill : (hovering ? hoverFill : idleFill))
            )
            .overlay(Capsule().stroke(stroke, lineWidth: 1))
            .contentShape(Capsule())
            .onHover { hovering = $0 }
    }
}

private struct MacComposerFieldModifier: ViewModifier {
    @Environment(\.palette) private var p
    var onCard: Bool = false

    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: composerFieldCornerRadius, style: .continuous)
        let floatFill = p.float
        content
            .frame(minHeight: composerControlHeight, alignment: .center)
            .background(onCard ? p.s1 : floatFill, in: shape)
            .overlay(shape.stroke(p.s2, lineWidth: 1))
    }
}

private struct MacComposerSendButtonStyle: ButtonStyle {
    @Environment(\.palette) private var p
    @Environment(\.isEnabled) private var isEnabled
    var accent: Color

    func makeBody(configuration: Configuration) -> some View {
        let fg: Color = isEnabled ? contrastText(colorToHex(accent) ?? "#171717") : p.mute
        let bg: Color = isEnabled ? (configuration.isPressed ? accent.opacity(0.82) : accent) : p.s2
        configuration.label
            .frame(width: composerControlHeight, height: composerControlHeight)
            .foregroundStyle(fg)
            .background(Circle().fill(bg))
            .contentShape(Circle())
    }
}

struct HubMacTextFieldStyle: TextFieldStyle {
    @Environment(\.palette) private var p

    func _body(configuration: TextField<Self._Label>) -> some View {
        configuration
            .textFieldStyle(.plain)
            .font(AppFont.font(.body))
            .foregroundStyle(p.text)
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .background(p.s1, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 8, style: .continuous).stroke(p.s2, lineWidth: 1))
    }
}
#else
private struct IOSComposerCardSurfaceModifier: ViewModifier {
    @Environment(\.palette) private var p
    var onCard: Bool = false

    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: 24, style: .continuous)
        if #available(iOS 26.0, *) {
            content.glassEffect(.regular.interactive(), in: shape)
        } else {
            content
                .background(onCard ? AnyShapeStyle(p.s1) : AnyShapeStyle(.regularMaterial), in: shape)
                .overlay(shape.stroke(p.s2, lineWidth: 0.5))
                .shadow(color: .black.opacity(p.dark ? 0.24 : 0.08), radius: 10, y: 3)
        }
    }
}

private struct IOSComposerInlineIconButtonStyle: ButtonStyle {
    @Environment(\.palette) private var p
    @Environment(\.isEnabled) private var isEnabled

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .foregroundStyle(isEnabled ? p.text : p.mute)
            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
            .background(Circle().fill(configuration.isPressed ? p.s1 : .clear))
            .contentShape(Rectangle())
            .hubHoverEffect()
    }
}

private struct IOSComposerModelTriggerButtonStyle: ButtonStyle {
    @Environment(\.palette) private var p
    @Environment(\.isEnabled) private var isEnabled

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .foregroundStyle(isEnabled ? p.text : p.mute)
            .padding(.horizontal, 8)
            .frame(minHeight: platformMinHitTarget)
            .background(
                Capsule().fill(configuration.isPressed ? p.s1 : .clear)
            )
            .contentShape(Capsule())
            .hubHoverEffect()
    }
}

private struct IOSComposerInlineSendButtonStyle: ButtonStyle {
    @Environment(\.palette) private var p
    @Environment(\.isEnabled) private var isEnabled
    var accent: Color

    func makeBody(configuration: Configuration) -> some View {
        let fg: Color = isEnabled ? contrastText(colorToHex(accent) ?? "#171717") : p.mute
        let bg: Color = isEnabled ? (configuration.isPressed ? accent.opacity(0.82) : accent) : p.s2
        let base = configuration.label
            .frame(width: composerInlineActionSize, height: composerInlineActionSize)
            .foregroundStyle(fg)
        Group {
            if #available(iOS 26.0, *) {
                if isEnabled {
                    base.glassEffect(.regular.tint(bg).interactive(), in: Circle())
                } else {
                    base.background(Circle().fill(p.s2))
                }
            } else {
                base.background(Circle().fill(bg))
            }
        }
        .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
        .contentShape(Rectangle())
    }
}

private struct IOSComposerCircleButtonStyle: ButtonStyle {
    @Environment(\.palette) private var p
    var onCard: Bool = false

    func makeBody(configuration: Configuration) -> some View {
        let styled = configuration.label
            .foregroundStyle(p.text)
            .frame(width: composerControlHeight, height: composerControlHeight)
            .contentShape(Circle())
            .opacity(configuration.isPressed ? 0.82 : 1)
        if #available(iOS 26.0, *) {
            styled.glassEffect(.regular.interactive(), in: Circle())
        } else {
            styled
                .background(onCard ? AnyShapeStyle(p.s1) : AnyShapeStyle(.regularMaterial), in: Circle())
                .overlay(Circle().stroke(p.s2, lineWidth: 0.5))
        }
    }
}

private struct IOSComposerFieldModifier: ViewModifier {
    @Environment(\.palette) private var p
    var onCard: Bool = false

    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: composerFieldCornerRadius, style: .continuous)
        let sized = content.frame(minHeight: composerControlHeight, alignment: .center)
        if #available(iOS 26.0, *) {
            sized.glassEffect(.regular.interactive(), in: shape)
        } else {
            sized
                .background(onCard ? AnyShapeStyle(p.s1) : AnyShapeStyle(.regularMaterial), in: shape)
                .overlay(shape.stroke(p.s2, lineWidth: 0.5))
        }
    }
}

private struct IOSComposerPillModifier: ViewModifier {
    @Environment(\.palette) private var p
    var isPlan: Bool = false
    var onCard: Bool = false

    func body(content: Content) -> some View {
        let styled = content
            .buttonStyle(.plain)
            .foregroundStyle(isPlan ? p.lilacInk : p.text2)
            .padding(.horizontal, 12)
            .frame(minHeight: composerControlHeight)
            .contentShape(Capsule())
            .hubHoverEffect()
        Group {
            if #available(iOS 26.0, *) {
                styled
                    .glassEffect(isPlan ? .regular.tint(p.lilac).interactive() : .regular.interactive(), in: Capsule())
                    .overlay(Capsule().stroke(isPlan ? p.lilacInk.opacity(0.4) : .clear, lineWidth: 0.5))
            } else {
                styled
                    .background(isPlan ? AnyShapeStyle(p.lilac) : (onCard ? AnyShapeStyle(p.s1) : AnyShapeStyle(.regularMaterial)), in: Capsule())
                    .overlay(Capsule().stroke(isPlan ? p.lilacInk.opacity(0.4) : p.s2, lineWidth: 0.5))
            }
        }
        .fixedSize()
    }
}

private struct IOSComposerSendButtonStyle: ButtonStyle {
    @Environment(\.palette) private var p
    @Environment(\.isEnabled) private var isEnabled
    var accent: Color

    func makeBody(configuration: Configuration) -> some View {
        let fg: Color = isEnabled ? contrastText(colorToHex(accent) ?? "#171717") : p.mute
        let bg: Color = isEnabled ? (configuration.isPressed ? accent.opacity(0.82) : accent) : p.s2
        let base = configuration.label
            .frame(width: composerControlHeight, height: composerControlHeight)
            .foregroundStyle(fg)
            .contentShape(Circle())
        if #available(iOS 26.0, *) {
            if isEnabled {
                base.glassEffect(.regular.tint(bg).interactive(), in: Circle())
            } else {
                base.background(Circle().fill(p.s2))
            }
        } else {
            base.background(Circle().fill(bg))
        }
    }
}
#endif
