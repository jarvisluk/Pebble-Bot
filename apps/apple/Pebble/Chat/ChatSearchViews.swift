import SwiftUI

enum ChatSearchPhase: Equatable {
    case idle
    case loading
    case done
    case failed
}

/// 对话内搜索结果：原生 `List`，每行「发送方 · 时间」+ 两行摘要（命中词加粗）。不在已加载窗口内的命中只展示、不可点。
struct ChatSearchResultsList: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var hits: [ChatHistoryHit]
    var loaded: Set<String>
    var current: Int
    var query: String
    var phase: ChatSearchPhase
    var senderName: (ChatHistoryHit) -> String
    var onSelect: (Int) -> Void

    var body: some View {
        Group {
            if hits.isEmpty {
                switch phase {
                case .failed:
                    ContentUnavailableView(hub.t("chatSearchFailed"), systemImage: "exclamationmark.triangle")
                case .done:
                    ContentUnavailableView(hub.t("chatSearchNoResults"), systemImage: "magnifyingglass")
                case .idle, .loading:
                    ProgressView()
                        .controlSize(.small)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                }
            } else {
                List {
                    ForEach(Array(hits.enumerated()), id: \.element.id) { i, hit in
                        row(i, hit)
                    }
                }
                .listStyle(.plain)
                .scrollContentBackground(.hidden)
                .scrollDismissesKeyboard(.immediately)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .background(p.page)
        .accessibilityIdentifier("chat.search.results")
    }

    private func row(_ i: Int, _ hit: ChatHistoryHit) -> some View {
        let isLoaded = loaded.contains(hit.messageId)
        let time = formatShortTime(hit.createdAt)
        let head = time.isEmpty ? senderName(hit) : "\(senderName(hit)) · \(time)"
        return Button {
            onSelect(i)
        } label: {
            VStack(alignment: .leading, spacing: 3) {
                HStack(alignment: .firstTextBaseline, spacing: 8) {
                    Text(head)
                        .font(AppFont.font(.secondary, weight: .semibold))
                        .foregroundStyle(isLoaded ? p.text : p.mute)
                        .lineLimit(1)
                    Spacer(minLength: 4)
                    if !isLoaded {
                        Text(hub.t("chatSearchNotLoaded"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                    }
                }
                Text(highlighted(hit.excerpt ?? "", dim: !isLoaded))
                    .font(AppFont.font(.secondary))
                    .lineLimit(2)
                    .multilineTextAlignment(.leading)
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 8)
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(HubListRowButtonStyle(selected: i == current, cornerRadius: 12))
        .disabled(!isLoaded)
        .listRowInsets(EdgeInsets(top: 2, leading: 12, bottom: 2, trailing: 12))
        .listRowSeparator(.hidden)
        .listRowBackground(Color.clear)
        .accessibilityIdentifier("chat.search.hit")
    }

    private func highlighted(_ text: String, dim: Bool) -> AttributedString {
        var out = AttributedString()
        for seg in ChatSearchLogic.highlightSegments(text, query: query) {
            var part = AttributedString(seg.text)
            if seg.hit {
                part.font = AppFont.font(.secondary, weight: .bold)
                part.foregroundColor = dim ? p.text2 : p.text
            } else {
                part.foregroundColor = dim ? p.mute : p.text2
            }
            out += part
        }
        return out
    }
}

/// 搜索激活时顶栏下方的单行导航：`n/m` 计数（或无结果 / 失败）、结果列表开关、较早 / 较新切换。
struct ChatSearchNavBar: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var phase: ChatSearchPhase
    var hasHits: Bool
    var position: (index: Int, total: Int)
    var resultsVisible: Bool
    var onToggleResults: () -> Void
    var onStep: (ChatSearchLogic.Direction) -> Void

    var body: some View {
        HStack(spacing: 4) {
            status
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.text2)
                .lineLimit(1)
            Spacer(minLength: 8)
            Button(action: onToggleResults) {
                Label(hub.t("chatSearch"), systemImage: "list.bullet")
                    .labelStyle(.iconOnly)
                    .foregroundStyle(!hasHits ? p.mute : (resultsVisible ? p.text : p.text2))
                    .frame(minWidth: 44, minHeight: 36)
                    .contentShape(Rectangle())
            }
            .help(hub.t("chatSearch"))
            .disabled(!hasHits)
            Button {
                onStep(.older)
            } label: {
                Label(hub.t("chatSearchOlder"), systemImage: "chevron.up")
                    .labelStyle(.iconOnly)
                    .frame(minWidth: 44, minHeight: 36)
                    .contentShape(Rectangle())
            }
            .help(hub.t("chatSearchOlder"))
            .disabled(position.total == 0)
            Button {
                onStep(.newer)
            } label: {
                Label(hub.t("chatSearchNewer"), systemImage: "chevron.down")
                    .labelStyle(.iconOnly)
                    .frame(minWidth: 44, minHeight: 36)
                    .contentShape(Rectangle())
            }
            .help(hub.t("chatSearchNewer"))
            .disabled(position.total == 0)
        }
        .font(AppFont.font(.body, weight: .medium))
        .buttonStyle(.borderless)
        .padding(.leading, 16)
        .padding(.trailing, 8)
        .padding(.vertical, 2)
        .background(p.page)
        .overlay(alignment: .bottom) {
            Rectangle().fill(p.s2).frame(height: 0.5)
        }
        .accessibilityIdentifier("chat.search.nav")
    }

    @ViewBuilder
    private var status: some View {
        if phase == .failed {
            Text(hub.t("chatSearchFailed"))
        } else if !hasHits && phase == .done {
            Text(hub.t("chatSearchNoResults"))
        } else if !hasHits {
            ProgressView().controlSize(.small)
        } else {
            Text("\(position.index)/\(position.total)").monospacedDigit()
        }
    }
}

/// 离开底部约一屏时浮在输入框右上方的圆形「回到最新」按钮（复用输入区圆形按钮原语：iOS 26 Liquid Glass / macOS 浮层圆钮），
/// 离开期间的新消息以 `--lilac` 角标计数。
struct ChatJumpToLatestButton: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var newCount: Int
    var action: () -> Void

    var body: some View {
        let label = newCount > 0 ? hub.t("jumpToLatestNew", ["count": "\(newCount)"]) : hub.t("jumpToLatest")
        Button(action: action) {
            Image(systemName: "arrow.down")
                .font(AppFont.font(.body, weight: .semibold))
        }
        .composerGlassButton()
        .shadow(color: .black.opacity(p.dark ? 0.5 : 0.12), radius: 8, y: 2)
        .overlay(alignment: .topTrailing) {
            if newCount > 0 {
                Text(newCount > 99 ? "99+" : "\(newCount)")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .monospacedDigit()
                    .foregroundStyle(p.lilacInk)
                    .padding(.horizontal, 6)
                    .frame(minWidth: 20, minHeight: 18)
                    .background(p.lilac, in: Capsule())
                    .offset(x: 6, y: -6)
                    .allowsHitTesting(false)
                    .accessibilityHidden(true)
            }
        }
        .help(label)
        .accessibilityLabel(label)
        .accessibilityIdentifier("chat.jumpToLatest")
    }
}
