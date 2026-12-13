import SwiftUI

struct StageTabBar: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var tabs: [StageTab]
    var activeTabId: String
    var inCard: Bool = false
    var inToolbar: Bool = false
    var onSelect: (String) -> Void
    var onClose: (String) -> Void
    var onNewTab: () -> Void

    @ScaledMetric(relativeTo: .caption) private var dividerHeight: CGFloat = 14
    @State private var hoveredTabId: String? = nil
    @State private var selectionFeedback = 0

    var body: some View {
        let pillVerticalInset: CGFloat = platformIsTouch ? 5 : 0
        let pillCornerRadius: CGFloat = platformIsTouch ? 9 : 8
        let addButton = Button {
            selectionFeedback += 1
            onNewTab()
        } label: {
            Image(systemName: "plus")
                .font(AppFont.font(.secondary, weight: .medium))
                .dynamicTypeSize(...DynamicTypeSize.xLarge)
                .foregroundStyle(p.text2)
                .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                .contentShape(Rectangle())
        }
        .buttonStyle(StageTabAddButtonStyle(cornerRadius: pillCornerRadius, inset: pillVerticalInset))
        .hubHoverEffect()
        .help(hub.t("stageOpenNewTab"))
        .accessibilityLabel(hub.t("stageOpenNewTab"))

        let strip = ScrollViewReader { proxy in
            HStack(spacing: 2) {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 2) {
                        ForEach(Array(tabs.enumerated()), id: \.element.id) { idx, tab in
                            let active = tab.id == activeTabId
                            let hovered = hoveredTabId == tab.id
                            let nextActive = idx + 1 < tabs.count && tabs[idx + 1].id == activeTabId

                            HStack(spacing: 0) {
                                Button {
                                    selectionFeedback += 1
                                    onSelect(tab.id)
                                } label: {
                                    HStack(spacing: 6) {
                                        Image(systemName: StageStateOps.symbolName(for: tab.kind, rawKind: tab.rawKind))
                                            .font(AppFont.font(.caption, weight: .medium))
                                            .dynamicTypeSize(...DynamicTypeSize.xLarge)
                                            .foregroundStyle(active ? p.text : p.text2)
                                            .accessibilityHidden(true)
                                        Text(tab.title)
                                            .font(AppFont.font(.secondary, weight: active ? .semibold : .medium))
                                            .foregroundStyle(active ? p.text : p.text2)
                                            .lineLimit(1)
                                            .truncationMode(.tail)
                                    }
                                    .padding(.leading, inToolbar ? 8 : 12)
                                    .padding(.trailing, tab.closable ? 0 : (inToolbar ? 8 : 12))
                                    .frame(minHeight: platformMinHitTarget)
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
                                            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                                            .contentShape(Rectangle())
                                    }
                                    .buttonStyle(StageTabTriggerButtonStyle())
                                    .layoutPriority(1)
                                    .accessibilityLabel("\(hub.t("stageCloseTab")): \(tab.title)")
                                    .help("\(hub.t("stageCloseTab")): \(tab.title)")
                                }
                            }
                            .frame(maxWidth: inToolbar ? 190 : 230)
                            .background(
                                RoundedRectangle(cornerRadius: pillCornerRadius, style: .continuous)
                                    .fill(active ? p.s1 : (hovered ? p.s1.opacity(0.55) : Color.clear))
                                    .padding(.vertical, pillVerticalInset)
                            )
                            .hubHoverEffect()
                            .animation(reduceMotion ? nil : .easeOut(duration: 0.14), value: active)
                            .animation(reduceMotion ? nil : .easeOut(duration: 0.12), value: hovered)
                            .onHover { over in
                                hoveredTabId = over ? tab.id : (hoveredTabId == tab.id ? nil : hoveredTabId)
                            }
                            .id(tab.id)

                            if idx < tabs.count - 1 && !active && !nextActive {
                                Rectangle()
                                    .fill(p.s2)
                                    .frame(width: 0.5, height: min(dividerHeight, 22))
                                    .padding(.horizontal, 2)
                            }
                        }

                        if !inToolbar {
                            addButton
                                .padding(.leading, 2)
                        }
                    }
                    .padding(.horizontal, inToolbar ? 2 : 12)
                    .padding(.vertical, inToolbar ? 0 : (platformIsTouch ? 2 : 6))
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

                if inToolbar {
                    addButton
                        .layoutPriority(1)
                }
            }
        }

        Group {
            if inToolbar {
                strip
                    .frame(minHeight: platformMinHitTarget)
                    .hubStageToolbarTabFrame(tabCount: tabs.count)
            } else {
                strip
                    .frame(minHeight: platformMinHitTarget)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(inCard ? p.card : p.page)
                    .overlay(alignment: .bottom) {
                        Rectangle().fill(p.s2).frame(height: 0.5)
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
            p.s1
        } else if hovering {
            p.s1.opacity(0.65)
        } else {
            Color.clear
        }
        configuration.label
            .background(
                RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                    .fill(fill)
                    .padding(inset)
            )
            .animation(.easeOut(duration: 0.12), value: hovering)
            .animation(.easeOut(duration: 0.1), value: configuration.isPressed)
            .onHover { hovering = $0 }
    }
}
