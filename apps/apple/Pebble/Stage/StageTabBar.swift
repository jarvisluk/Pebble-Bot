import SwiftUI

struct StageTabBar: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var tabs: [StageTab]
    var activeTabId: String
    var inCard: Bool = false
    var onSelect: (String) -> Void
    var onClose: (String) -> Void
    var onNewTab: () -> Void

    @State private var hoveredTabId: String? = nil

    var body: some View {
        ScrollViewReader { proxy in
            ScrollView(.horizontal, showsIndicators: false) {
                HStack(spacing: 2) {
                    ForEach(Array(tabs.enumerated()), id: \.element.id) { idx, tab in
                        let active = tab.id == activeTabId
                        let hovered = hoveredTabId == tab.id
                        let nextActive = idx + 1 < tabs.count && tabs[idx + 1].id == activeTabId

                        HStack(spacing: 4) {
                            Button {
                                onSelect(tab.id)
                            } label: {
                                HStack(spacing: 6) {
                                    Image(systemName: StageStateOps.symbolName(for: tab.kind, rawKind: tab.rawKind))
                                        .font(AppFont.font(.caption, weight: .medium))
                                        .foregroundStyle(active ? p.text : p.text2)
                                    Text(tab.title)
                                        .font(AppFont.font(.secondary, weight: active ? .semibold : .medium))
                                        .foregroundStyle(active ? p.text : p.text2)
                                        .lineLimit(1)
                                }
                                .padding(.leading, 10)
                                .padding(.trailing, tab.closable ? 2 : 10)
                                .padding(.vertical, 5)
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(.plain)

                            if tab.closable {
                                Button {
                                    onClose(tab.id)
                                } label: {
                                    Image(systemName: "xmark")
                                        .font(AppFont.font(.caption, weight: .semibold))
                                        .imageScale(.small)
                                        .foregroundStyle(p.mute.opacity(active ? 0.9 : 0.6))
                                        .frame(width: 28, height: 28)
                                        .contentShape(Circle())
                                }
                                .buttonStyle(.plain)
                                .padding(.trailing, 4)
                                .accessibilityLabel(hub.t("stageCloseTab"))
                            }
                        }
                        .frame(maxWidth: 210)
                        .background(
                            RoundedRectangle(cornerRadius: 8, style: .continuous)
                                .fill(active ? p.s1 : (hovered ? p.s1.opacity(0.55) : Color.clear))
                        )
                        .animation(.easeOut(duration: 0.14), value: active)
                        .animation(.easeOut(duration: 0.12), value: hovered)
                        .onHover { over in
                            hoveredTabId = over ? tab.id : (hoveredTabId == tab.id ? nil : hoveredTabId)
                        }
                        .id(tab.id)

                        if idx < tabs.count - 1 && !active && !nextActive {
                            Rectangle()
                                .fill(p.s2)
                                .frame(width: 0.5, height: 14)
                                .padding(.horizontal, 2)
                        }
                    }

                    Button {
                        onNewTab()
                    } label: {
                        Image(systemName: "plus")
                            .font(AppFont.font(.secondary, weight: .medium))
                            .foregroundStyle(p.text2)
                            .frame(width: 28, height: 28)
                            .contentShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                    }
                    .buttonStyle(.plain)
                    .padding(.leading, 2)
                    .help(hub.t("stageOpenNewTab"))
                    .accessibilityLabel(hub.t("stageOpenNewTab"))
                }
                .padding(.horizontal, 12)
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
        .frame(height: 44)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(inCard ? p.card : p.page)
        .overlay(alignment: .bottom) {
            Rectangle().fill(p.s2).frame(height: 0.5)
        }
    }
}
