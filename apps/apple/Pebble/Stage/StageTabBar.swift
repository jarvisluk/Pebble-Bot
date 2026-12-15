import SwiftUI

struct StageTabBar<Trailing: View>: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var tabs: [StageTab]
    var activeTabId: String
    var inCard: Bool = false
    var inToolbar: Bool = false
    var maxToolbarWidth: CGFloat? = nil
    var minBarHeight: CGFloat? = nil
    var onSelect: (String) -> Void
    var onClose: (String) -> Void
    var onNewTab: () -> Void
    @ViewBuilder var trailing: () -> Trailing

    @State private var hoveredTabId: String? = nil
    @State private var selectionFeedback = 0
    @State private var measuredStripWidth: CGFloat = 0

    init(
        tabs: [StageTab],
        activeTabId: String,
        inCard: Bool = false,
        inToolbar: Bool = false,
        maxToolbarWidth: CGFloat? = nil,
        minBarHeight: CGFloat? = nil,
        onSelect: @escaping (String) -> Void,
        onClose: @escaping (String) -> Void,
        onNewTab: @escaping () -> Void,
        @ViewBuilder trailing: @escaping () -> Trailing
    ) {
        self.tabs = tabs
        self.activeTabId = activeTabId
        self.inCard = inCard
        self.inToolbar = inToolbar
        self.maxToolbarWidth = maxToolbarWidth
        self.minBarHeight = minBarHeight
        self.onSelect = onSelect
        self.onClose = onClose
        self.onNewTab = onNewTab
        self.trailing = trailing
    }

    init(
        tabs: [StageTab],
        activeTabId: String,
        inCard: Bool = false,
        inToolbar: Bool = false,
        maxToolbarWidth: CGFloat? = nil,
        minBarHeight: CGFloat? = nil,
        onSelect: @escaping (String) -> Void,
        onClose: @escaping (String) -> Void,
        onNewTab: @escaping () -> Void
    ) where Trailing == EmptyView {
        self.init(
            tabs: tabs,
            activeTabId: activeTabId,
            inCard: inCard,
            inToolbar: inToolbar,
            maxToolbarWidth: maxToolbarWidth,
            minBarHeight: minBarHeight,
            onSelect: onSelect,
            onClose: onClose,
            onNewTab: onNewTab,
            trailing: { EmptyView() }
        )
    }

    var body: some View {
        let rowHeight: CGFloat = platformStageTabHeight
        let closeWidth: CGFloat = platformStageTabCloseWidth
        let pillVerticalInset: CGFloat = platformIsTouch ? 5 : 1
        let pillCornerRadius: CGFloat = platformIsTouch ? 10 : 8
        let addButton = Button {
            selectionFeedback += 1
            onNewTab()
        } label: {
            Image(systemName: "plus")
                .font(AppFont.font(.secondary, weight: .semibold))
                .dynamicTypeSize(...DynamicTypeSize.xLarge)
                .foregroundStyle(p.text2)
                .frame(minWidth: rowHeight, minHeight: rowHeight)
                .contentShape(Rectangle())
        }
        .buttonStyle(StageTabAddButtonStyle(cornerRadius: pillCornerRadius, inset: pillVerticalInset))
        .hubHoverEffect()
        .help(hub.t("stageOpenNewTab"))
        .accessibilityLabel(hub.t("stageOpenNewTab"))

        let strip = ScrollViewReader { proxy in
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 6) {
                    ForEach(tabs) { tab in
                        let active = tab.id == activeTabId
                        let hovered = hoveredTabId == tab.id
                        let tabFill = active ? p.sel : (hovered ? p.s1 : p.card)
                        let tabStroke = active ? p.s3 : (hovered ? p.s3 : p.s2)
                        let tabStrokeWidth: CGFloat = active ? 1 : 0.75

                        HStack(spacing: 0) {
                            Button {
                                selectionFeedback += 1
                                onSelect(tab.id)
                            } label: {
                                HStack(spacing: 6) {
                                    Image(systemName: StageStateOps.symbolName(for: tab.kind, rawKind: tab.rawKind))
                                        .font(AppFont.font(.caption, weight: active ? .semibold : .medium))
                                        .dynamicTypeSize(...DynamicTypeSize.xLarge)
                                        .foregroundStyle(active ? p.text : p.text2)
                                        .accessibilityHidden(true)
                                    Text(tab.title)
                                        .font(AppFont.font(.secondary, weight: active ? .semibold : .medium))
                                        .foregroundStyle(active ? p.text : p.text2)
                                        .lineLimit(1)
                                        .truncationMode(.tail)
                                }
                                .padding(.leading, inToolbar ? 11 : 12)
                                .padding(.trailing, tab.closable ? 2 : (inToolbar ? 11 : 12))
                                .frame(minHeight: rowHeight)
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(StageTabTriggerButtonStyle())
                            .accessibilityAddTraits(active ? .isSelected : [])

                            if tab.closable {
                                Button {
                                    selectionFeedback += 1
                                    onClose(tab.id)
                                } label: {
                                    Image(systemName: "xmark")
                                        .font(AppFont.font(.caption, weight: .semibold))
                                        .dynamicTypeSize(...DynamicTypeSize.xLarge)
                                        .foregroundStyle(p.text2.opacity(active ? 0.95 : 0.8))
                                        .frame(minWidth: closeWidth, minHeight: rowHeight)
                                        .contentShape(Rectangle())
                                }
                                .buttonStyle(StageTabTriggerButtonStyle())
                                .layoutPriority(1)
                                .accessibilityLabel("\(hub.t("stageCloseTab")): \(tab.title)")
                                .help("\(hub.t("stageCloseTab")): \(tab.title)")
                            }
                        }
                        .frame(maxWidth: inToolbar ? 210 : 230)
                        .background(
                            RoundedRectangle(cornerRadius: pillCornerRadius, style: .continuous)
                                .fill(tabFill)
                                .overlay(
                                    RoundedRectangle(cornerRadius: pillCornerRadius, style: .continuous)
                                        .strokeBorder(tabStroke, lineWidth: tabStrokeWidth)
                                )
                                .padding(.vertical, pillVerticalInset)
                        )
                        .hubHoverEffect()
                        .animation(reduceMotion ? nil : .easeOut(duration: 0.14), value: active)
                        .animation(reduceMotion ? nil : .easeOut(duration: 0.12), value: hovered)
                        .onHover { over in
                            hoveredTabId = over ? tab.id : (hoveredTabId == tab.id ? nil : hoveredTabId)
                        }
                        .id(tab.id)
                    }

                    addButton
                }
                .padding(.horizontal, inToolbar ? 2 : 12)
                .padding(.vertical, inToolbar ? 0 : (platformIsTouch ? 2 : 6))
                .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { nextWidth in
                    if abs(nextWidth - measuredStripWidth) > 1 {
                        measuredStripWidth = nextWidth
                    }
                }
            }
            .onChange(of: activeTabId) { _, nextId in
                guard !nextId.isEmpty else { return }
                if reduceMotion {
                    proxy.scrollTo(nextId, anchor: .center)
                } else {
                    withAnimation(.easeOut(duration: 0.2)) {
                        proxy.scrollTo(nextId, anchor: .center)
                    }
                }
            }
        }

        Group {
            if inToolbar {
                strip
                    .frame(minHeight: rowHeight)
                    .hubStageToolbarTabFrame(
                        tabCount: tabs.count,
                        maxWidth: maxToolbarWidth,
                        contentWidth: measuredStripWidth
                    )
            } else {
                HStack(spacing: 4) {
                    strip
                        .frame(maxWidth: .infinity, alignment: .leading)
                    if Trailing.self != EmptyView.self {
                        trailing()
                            .padding(.trailing, 8)
                    }
                }
                .frame(minHeight: minBarHeight ?? rowHeight)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(inCard ? p.card : p.page)
                .overlay(alignment: .bottom) {
                    Rectangle().fill(p.s2).frame(height: 1)
                }
            }
        }
        .sensoryFeedback(.selection, trigger: selectionFeedback)
    }
}

private struct StageTabTriggerButtonStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .opacity(configuration.isPressed ? 0.68 : 1)
            .animation(.easeOut(duration: 0.1), value: configuration.isPressed)
    }
}

private struct StageTabAddButtonStyle: ButtonStyle {
    @Environment(\.palette) private var p
    var cornerRadius: CGFloat
    var inset: CGFloat
    @State private var hovering = false

    func makeBody(configuration: Configuration) -> some View {
        let fill: Color = if configuration.isPressed {
            p.sel
        } else if hovering {
            p.s1
        } else {
            p.card
        }
        let stroke: Color = (hovering || configuration.isPressed) ? p.s3 : p.s2
        configuration.label
            .background(
                RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                    .fill(fill)
                    .overlay(
                        RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                            .strokeBorder(stroke, lineWidth: 0.75)
                    )
                    .padding(inset)
            )
            .animation(.easeOut(duration: 0.12), value: hovering)
            .animation(.easeOut(duration: 0.1), value: configuration.isPressed)
            .onHover { hovering = $0 }
    }
}
