import SwiftUI
extension View {
    func hubForm(compactBottom: Bool = false, onContentHeightChange: ((CGFloat) -> Void)? = nil) -> some View { modifier(HubSurface(form: true, compactBottom: compactBottom, onContentHeightChange: onContentHeightChange)) }; func hubSettingsForm(topScrollFade: Bool = true) -> some View { modifier(HubSurface(form: true, maxWidth: 720, topScrollFade: topScrollFade)) }
    @ViewBuilder func hubColumnList(compact: Bool, page: Color) -> some View {
        #if os(iOS)
        if compact { self.listStyle(.insetGrouped).scrollContentBackground(.hidden).background(page) } else { self }
        #else
        self
        #endif
    }
    @ViewBuilder func hubPlainCompactList(page: Color) -> some View {
        #if os(iOS)
        if #available(iOS 26.0, *) {
            self
                .listStyle(.plain).scrollContentBackground(.hidden).scrollEdgeEffectStyle(.soft, for: .top).scrollDismissesKeyboard(.interactively).environment(\.defaultMinListRowHeight, 0).background(page.ignoresSafeArea())
        } else {
            self
                .listStyle(.plain).scrollContentBackground(.hidden).scrollDismissesKeyboard(.interactively).environment(\.defaultMinListRowHeight, 0).background(page.ignoresSafeArea())
        }
        #else
        self
            .listStyle(.plain).scrollContentBackground(.hidden).scrollDismissesKeyboard(.interactively).background(page.ignoresSafeArea())
        #endif
    }
    func monoInput() -> some View { self.font(AppFont.font(.secondary, design: .monospaced)).autocorrectionDisabled().noAutocap() }; @ViewBuilder func hubFlushFormRow() -> some View { if #available(iOS 18.0, macOS 15.0, *) { self.containerValue(\.hubFlushRow, true) } else { self.listRowInsets(EdgeInsets()) } }; @ViewBuilder func hubChromelessFormRow() -> some View { if #available(iOS 18.0, macOS 15.0, *) { self.containerValue(\.hubChromelessRow, true) } else { self.listRowBackground(Color.clear).listRowInsets(EdgeInsets()) } }
}
func hubMultilineEditorHeight(
    text: String,
    minHeight: CGFloat,
    maxHeight: CGFloat,
    lineHeight: CGFloat,
    verticalPadding: CGFloat = 22
) -> CGFloat {
    let lo = max(platformMinHitTarget, minHeight)
    let hi = max(lo, maxHeight)
    guard hi > lo, lineHeight > 0 else { return lo }
    let maxLinesNeeded = max(1, Int(ceil((hi - verticalPadding) / lineHeight)))
    var visualLines = 1
    var lineBytes = 0
    for b in text.utf8 {
        if b == 0x0D { continue }
        if b == 0x0A {
            visualLines &+= 1
            lineBytes = 0
            if visualLines >= maxLinesNeeded { return hi }
        } else {
            lineBytes &+= 1
            if lineBytes >= 56 {
                visualLines &+= 1
                lineBytes = 0
                if visualLines >= maxLinesNeeded { return hi }
            }
        }
    }
    let estimated = CGFloat(visualLines) * lineHeight + verticalPadding
    return min(hi, max(lo, estimated.rounded(.up)))
}
private extension View {
    @ViewBuilder func hubConditionalNoAutocap(_ enabled: Bool) -> some View {
        if enabled { self.noAutocap() } else { self }
    }
}
struct HubMultilineTextEditor: View {
    @Environment(\.palette) private var p
    @Binding var text: String
    var placeholder: String = ""
    var accessibilityLabel: String? = nil
    var monospaced: Bool = false
    var fontRole: AppFont.Role? = nil
    var minHeight: CGFloat = 100
    var maxHeight: CGFloat = 200
    var cornerRadius: CGFloat = 10
    var surface: Color? = nil
    var disableAutocorrection: Bool = false
    var noAutocapitalization: Bool = false
    var urlKeyboard: Bool = false
    var secretSemantics: Bool = false
    var disabled: Bool = false

    private var resolvedRole: AppFont.Role {
        fontRole ?? (monospaced ? .secondary : .body)
    }

    private var resolvedFont: Font {
        AppFont.font(resolvedRole, design: monospaced ? .monospaced : .default)
    }

    private var editorHeight: CGFloat {
        let lineHeight = AppFont.pointSize(for: resolvedRole) * 1.42
        return hubMultilineEditorHeight(
            text: text,
            minHeight: minHeight,
            maxHeight: max(minHeight, maxHeight),
            lineHeight: lineHeight,
            verticalPadding: 22
        )
    }

    var body: some View {
        let bg = surface ?? p.s1
        let shape = RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
        ZStack(alignment: .topLeading) {
            editorView
                .font(resolvedFont)
                .foregroundStyle(p.text)
                .scrollContentBackground(.hidden)
                .scrollIndicators(.visible)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                #if os(macOS)
                .padding(.horizontal, 4)
                .padding(.vertical, 6)
                #else
                .padding(.horizontal, 4)
                .padding(.vertical, 0)
                #endif
                .disabled(disabled)
            if text.isEmpty && !placeholder.isEmpty {
                Text(placeholder)
                    .font(resolvedFont)
                    .foregroundStyle(p.mute)
                    .frame(maxWidth: .infinity, alignment: .topLeading)
                    #if os(macOS)
                    .padding(.horizontal, 9)
                    .padding(.vertical, 6)
                    #else
                    .padding(.horizontal, 9)
                    .padding(.vertical, 8)
                    #endif
                    .allowsHitTesting(false)
            }
        }
        .frame(maxWidth: .infinity)
        .frame(height: editorHeight)
        .background(bg, in: shape)
        .overlay(shape.stroke(p.s2, lineWidth: 0.5))
        .clipShape(shape)
    }

    @ViewBuilder
    private var editorView: some View {
        let base = TextEditor(text: $text)
        if secretSemantics {
            configuredEditor(base.hubSecretInputSemantics(kind: nil, allowAutofill: false))
        } else if monospaced || disableAutocorrection || noAutocapitalization {
            configuredEditor(
                base
                    .autocorrectionDisabled(monospaced || disableAutocorrection)
                    .hubConditionalNoAutocap(monospaced || noAutocapitalization)
            )
        } else {
            configuredEditor(base)
        }
    }

    @ViewBuilder
    private func configuredEditor<V: View>(_ view: V) -> some View {
        if urlKeyboard {
            labeledEditor(view.urlKeyboard())
        } else {
            labeledEditor(view)
        }
    }

    @ViewBuilder
    private func labeledEditor<V: View>(_ view: V) -> some View {
        if let accessibilityLabel, !accessibilityLabel.isEmpty {
            view.accessibilityLabel(accessibilityLabel)
        } else {
            view
        }
    }
}
struct HubFormField<Field: View>: View {
    @Environment(\.palette) private var p; var label: String; @ViewBuilder var field: () -> Field
    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(label).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.mute)
            field().labelsHidden().frame(maxWidth: .infinity, minHeight: platformIsTouch ? 24 : 0, alignment: .leading).accessibilityLabel(label)
        }
    }
}
struct HubInlineField<Field: View>: View {
    @Environment(\.palette) private var p; var label: String; @ViewBuilder var field: () -> Field
    var body: some View {
        LabeledContent { field().labelsHidden().multilineTextAlignment(.trailing).foregroundStyle(p.text).frame(minWidth: 56, maxWidth: platformIsTouch ? 160 : 112, minHeight: platformIsTouch ? 24 : 0, alignment: .trailing) } label: { Text(label).layoutPriority(1) }
    }
}
struct HubLabeledContentStyle: LabeledContentStyle {
    @Environment(\.palette) private var p
    func makeBody(configuration: Configuration) -> some View {
        HStack(alignment: .center, spacing: 12) {
            configuration.label
                .foregroundStyle(p.text)
            Spacer(minLength: 12)
            configuration.content
                .foregroundStyle(p.mute)
        }.frame(maxWidth: .infinity, alignment: .leading)
    }
}
struct HubSwitchToggleStyle: ToggleStyle {
    @Environment(\.palette) private var p
    func makeBody(configuration: Configuration) -> some View {
        HStack(alignment: .center, spacing: 12) {
            configuration.label
                .foregroundStyle(p.text)
            Spacer(minLength: 12)
            Toggle("", isOn: configuration.$isOn).labelsHidden().toggleStyle(.switch).tint(p.sageInk).controlSize(platformSwitchControlSize)
        }.frame(minHeight: platformIsTouch ? 44 : 0)
    }
}
struct HubRowButtonStyle: ButtonStyle {
    @Environment(\.palette) private var p; @Environment(\.isEnabled) private var isEnabled; @State private var hovering = false
    func makeBody(configuration: Configuration) -> some View {
        let fg: Color = configuration.role == .destructive ? p.danger : (isEnabled ? p.text : p.mute)
        configuration.label
            .frame(maxWidth: .infinity, minHeight: platformIsTouch ? 44 : 0, alignment: .leading).foregroundStyle(fg).padding(.vertical, platformIsTouch ? 0 : 2).background(RoundedRectangle(cornerRadius: 8, style: .continuous) .fill(configuration.isPressed ? Color.primary.opacity(0.08) : (hovering ? Color.primary.opacity(0.04) : .clear)).padding(.horizontal, -8) .padding(.vertical, -4)).contentShape(Rectangle()).animation(.easeOut(duration: 0.12), value: hovering).animation(.easeOut(duration: 0.10), value: configuration.isPressed)
            .onHover { hovering = $0 }
    }
}
@available(iOS 18.0, macOS 15.0, *) private struct HubFlushRowKey: ContainerValueKey { static let defaultValue = false }; @available(iOS 18.0, macOS 15.0, *) private struct HubChromelessRowKey: ContainerValueKey { static let defaultValue = false }
@available(iOS 18.0, macOS 15.0, *) extension ContainerValues {
    var hubFlushRow: Bool {
        get { self[HubFlushRowKey.self] }
        set { self[HubFlushRowKey.self] = newValue }
    }
    var hubChromelessRow: Bool {
        get { self[HubChromelessRowKey.self] }
        set { self[HubChromelessRowKey.self] = newValue }
    }
}
@available(iOS 18.0, macOS 15.0, *) struct HubFormStyle: FormStyle {
    @Environment(\.palette) private var p; var maxWidth: CGFloat? = nil; var topScrollFade = false; var compactBottom = false; var onContentHeightChange: ((CGFloat) -> Void)? = nil
    func makeBody(configuration: Configuration) -> some View {
        let cardFill = p.formCard
        ScrollView {
            VStack(alignment: .leading, spacing: 22) {
                Group(sections: configuration.content) { sections in
                    ForEach(sections) { section in
                        VStack(alignment: .leading, spacing: 7) {
                            if !section.header.isEmpty {
                                section.header
                                    .font(AppFont.sectionHeader).foregroundStyle(p.mute).padding(.horizontal, 16)
                            }
                            if !section.content.isEmpty {
                                Group(subviews: section.content) { subviews in
                                    let isChromeless = !subviews.isEmpty && subviews.allSatisfy { $0.containerValues.hubChromelessRow }
                                    if isChromeless {
                                        VStack(alignment: .leading, spacing: 8) {
                                            ForEach(subviews) { subview in
                                                subview
                                                    .frame(maxWidth: .infinity, alignment: .leading)
                                            }
                                        }.frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
                                    } else {
                                        VStack(alignment: .leading, spacing: 0) {
                                            let firstId = subviews.first?.id
                                            ForEach(subviews) { subview in
                                                let flush = subview.containerValues.hubFlushRow
                                                if subview.id != firstId { Rectangle().fill(Color.primary.opacity(p.dark ? 0.11 : 0.08)).frame(height: 0.5).padding(.leading, flush ? 0 : 16) }
                                                subview
                                                    .frame(maxWidth: .infinity, minHeight: flush ? 0 : (platformIsTouch ? 24 : 0), alignment: .leading).padding(.horizontal, flush ? 0 : 16).padding(.vertical, flush ? 0 : (platformIsTouch ? 10 : 11))
                                            }
                                        }.frame(minWidth: 0, maxWidth: .infinity, alignment: .leading).background(cardFill, in: RoundedRectangle(cornerRadius: 20, style: .continuous)).clipShape(RoundedRectangle(cornerRadius: 20, style: .continuous))
                                    }
                                }
                            }
                            if !section.footer.isEmpty {
                                section.footer
                                    .font(AppFont.font(.caption)).foregroundStyle(p.mute).fixedSize(horizontal: false, vertical: true).padding(.horizontal, 16)
                            }
                        }
                    }
                }
            }.padding(.horizontal, 16).padding(.top, 8).padding(.bottom, compactBottom ? 14 : 28).frame(minWidth: 240, maxWidth: maxWidth ?? .infinity, alignment: .leading).frame(maxWidth: .infinity, alignment: .center).hubOptionalContentHeightObserver(onContentHeightChange)
        }.hubChatTopScrollEdge(fadeColor: topScrollFade ? p.page : nil)
    }
}
@available(iOS 18.0, macOS 15.0, *) private extension View {
    @ViewBuilder func hubOptionalContentHeightObserver(_ onContentHeightChange: ((CGFloat) -> Void)?) -> some View {
        if let onContentHeightChange {
            self.onGeometryChange(for: Int.self) { Int($0.size.height.rounded()) } action: { height in
                if height > 0 { onContentHeightChange(CGFloat(height)) }
            }
        } else {
            self
        }
    }
}
struct HubSurface: ViewModifier {
    @Environment(\.palette) private var p; var form: Bool; var maxWidth: CGFloat? = nil; var topScrollFade = false; var compactBottom = false; var onContentHeightChange: ((CGFloat) -> Void)? = nil
    func body(content: Content) -> some View {
        if #available(iOS 18.0, macOS 15.0, *) {
            content
                .buttonStyle(HubRowButtonStyle()).labeledContentStyle(HubLabeledContentStyle()).toggleStyle(HubSwitchToggleStyle()).textFieldStyle(.plain).formStyle(HubFormStyle(maxWidth: maxWidth, topScrollFade: topScrollFade, compactBottom: compactBottom, onContentHeightChange: onContentHeightChange)).scrollDismissesKeyboard(.interactively).hubKeyboardDoneToolbar().background(p.page.ignoresSafeArea()).font(AppFont.font(.body))
        } else {
            content
                .formStyle(.grouped).scrollContentBackground(.hidden).hubKeyboardDoneToolbar().background(p.page.ignoresSafeArea()).font(AppFont.font(.body))
        }
    }
}
