import SwiftUI; enum ChatSearchPhase: Equatable { case idle; case loading; case done; case failed }
struct ChatSearchResultsList: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; var hits: [ChatHistoryHit]; var loaded: Set<String>; var allowRemoteJump: Bool = false; var current: Int; var query: String; var phase: ChatSearchPhase; var senderName: (ChatHistoryHit) -> String; var onSelect: (Int) -> Void
    var body: some View {
        Group {
            if hits.isEmpty {
                switch phase {
                case .failed: HubEmptyState(hub.t("chatSearchFailed"), systemImage: "exclamationmark.triangle")
                case .done: HubEmptyState(hub.t("chatSearchNoResults"), systemImage: "magnifyingglass")
                case .idle, .loading:
                    ProgressView().controlSize(platformProgressControlSize).frame(maxWidth: .infinity, maxHeight: .infinity)
                }
            } else {
                ScrollViewReader { proxy in
                    List {
                        Color.clear
                            .frame(height: 0.5).id("__search_top__").listRowInsets(EdgeInsets()).listRowSeparator(.hidden).listRowBackground(Color.clear)
                        ForEach(Array(hits.enumerated()), id: \.element.id) { i, hit in row(i, hit) }
                    }.listStyle(.plain).scrollContentBackground(.hidden).scrollDismissesKeyboard(.immediately).onChange(of: query) { _, _ in proxy.scrollTo("__search_top__", anchor: .top) }
                }
            }
        }.frame(maxWidth: .infinity, maxHeight: .infinity).background(p.page).accessibilityIdentifier("chat.search.results")
    }
    private func row(_ i: Int, _ hit: ChatHistoryHit) -> some View { let canJump = ChatSearchLogic.isHitJumpable(hit, loaded: loaded, allowUnloadedJump: allowRemoteJump); let time = fastFormatShortTime(hit.createdAt); let head = time.isEmpty ? senderName(hit) : "\(senderName(hit)) · \(time)"; return Button { onSelect(i) } label: { VStack(alignment: .leading, spacing: 3) { HStack(alignment: .firstTextBaseline, spacing: 8) { Text(head).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(canJump ? p.text : p.mute).lineLimit(1); Spacer(minLength: 4); if !canJump { Text(hub.t("chatSearchNotLoaded")).font(AppFont.font(.caption)).foregroundStyle(p.mute).lineLimit(1) } }; Text(highlighted(hit.excerpt ?? "", dim: !canJump)).font(AppFont.font(.secondary)).lineLimit(2).multilineTextAlignment(.leading) }.padding(.horizontal, 10).padding(.vertical, 8).frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading).contentShape(Rectangle()) }.buttonStyle(HubListRowButtonStyle(selected: i == current, cornerRadius: 12)).accessibilityAddTraits(i == current ? .isSelected : []).disabled(!canJump).listRowInsets(EdgeInsets(top: 2, leading: 12, bottom: 2, trailing: 12)).listRowSeparator(.hidden).listRowBackground(Color.clear).accessibilityIdentifier("chat.search.hit") }
    private func highlighted(_ text: String, dim: Bool) -> AttributedString { var out = AttributedString(); for seg in ChatSearchLogic.highlightSegments(text, query: query) { var part = AttributedString(seg.text); if seg.hit { part.font = AppFont.font(.secondary, weight: .bold); part.foregroundColor = dim ? p.text2 : p.text } else { part.foregroundColor = dim ? p.mute : p.text2 }; out += part }; return out }
}
struct ChatSearchBarView: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; @Environment(\.hubCompact) private var compact; @Binding var query: String; var focusTrigger: Int; var phase: ChatSearchPhase; var hasHits: Bool; var position: (index: Int, total: Int); var resultsVisible: Bool; var onToggleResults: () -> Void; var onStep: (ChatSearchLogic.Direction) -> Void; var onClose: () -> Void; private var hasQuery: Bool { !ChatSearchLogic.normalizedQuery(query).isEmpty }
    var body: some View {
        VStack(spacing: 0) {
            if compact {
                VStack(spacing: 4) {
                    HStack(spacing: 8) {
                        searchField
                        Button(action: onClose) { Text(hub.t("close")).font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(p.text2).padding(.horizontal, 8).frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget).contentShape(Rectangle()) }
                        .buttonStyle(.plain)
                    }
                    if hasQuery {
                        HStack(spacing: 4) {
                            statusView
                            Spacer(minLength: 8)
                            navButtons
                        }
                    }
                }.padding(.horizontal, 12).padding(.vertical, 6)
            } else {
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: platformIsTouch ? 4 : 6) {
                        searchField
                            .frame(minWidth: 200, maxWidth: .infinity)
                        if hasQuery { statusView.padding(.leading, 4); navButtons }
                        closeButton
                    }
                    VStack(alignment: .leading, spacing: 6) {
                        HStack(spacing: platformIsTouch ? 4 : 6) {
                            searchField
                                .frame(minWidth: 120, maxWidth: .infinity)
                            closeButton
                        }
                        if hasQuery {
                            HStack(spacing: 6) {
                                statusView
                                Spacer(minLength: 4)
                                navButtons
                            }
                        }
                    }
                }.frame(maxWidth: ChatThreadMetrics.maxContentWidth).padding(.horizontal, ChatThreadMetrics.horizontalPadding(compact: false, inSidebar: false)).padding(.vertical, 8).frame(maxWidth: .infinity)
            }
        }.background(p.page).overlay(alignment: .bottom) { Rectangle().fill(p.s2).frame(height: 0.5) }.accessibilityIdentifier("chat.search.bar")
    }
    private var closeButton: some View {
        Button(action: onClose) { Label(hub.t("close"), systemImage: "xmark").labelStyle(.iconOnly).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.text2).frame(width: platformMinHitTarget, height: platformMinHitTarget).contentShape(Circle()) }
        .buttonStyle(.plain)
        .help(hub.t("close")).accessibilityLabel(hub.t("close")).accessibilityIdentifier("chat.search.close")
    }
    private var searchField: some View { HubSearchBar(text: $query, placeholder: hub.t("chatSearchPh"), identifier: "chat.search.input", floatingGlass: false, focusOnGlobalShortcut: false, focusTrigger: focusTrigger, onSubmit: { onStep(.older) }, onEscape: onClose) }
    private var statusView: some View {
        status
            .font(AppFont.font(.caption)).foregroundStyle(p.text2).lineLimit(1).fixedSize(horizontal: true, vertical: false)
    }
    private var navButtons: some View {
        let hitSize = platformMinHitTarget
        return HStack(spacing: platformIsTouch ? 4 : 2) { Button(action: onToggleResults) { Label(hub.t("chatSearch"), systemImage: "list.bullet").labelStyle(.iconOnly).foregroundStyle(!hasHits ? p.mute : (resultsVisible ? p.text : p.text2)).frame(width: hitSize, height: hitSize).contentShape(Circle()) }.help(hub.t("chatSearch")).accessibilityLabel(hub.t("chatSearch")).accessibilityAddTraits(resultsVisible ? .isSelected : []).disabled(!hasHits); Button { onStep(.older) } label: { Label(hub.t("chatSearchOlder"), systemImage: "chevron.up").labelStyle(.iconOnly).foregroundStyle(position.total == 0 ? p.mute : p.text2).frame(width: hitSize, height: hitSize).contentShape(Circle()) }.help(hub.t("chatSearchOlder")).accessibilityLabel(hub.t("chatSearchOlder")).disabled(position.total == 0); Button { onStep(.newer) } label: { Label(hub.t("chatSearchNewer"), systemImage: "chevron.down").labelStyle(.iconOnly).foregroundStyle(position.total == 0 ? p.mute : p.text2).frame(width: hitSize, height: hitSize).contentShape(Circle()) }.help(hub.t("chatSearchNewer")).accessibilityLabel(hub.t("chatSearchNewer")).disabled(position.total == 0) }.font(AppFont.font(.secondary, weight: .medium))
        .buttonStyle(.plain)
    }
    @ViewBuilder private var status: some View {
        if phase == .failed { Text(hub.t("chatSearchFailed")).foregroundStyle(p.danger) } else if !hasHits && phase == .done { Text(hub.t("chatSearchNoResults")) } else if !hasHits { ProgressView().controlSize(platformInlineProgressControlSize) } else { Text("\(position.index)/\(position.total)").monospacedDigit() }
    }
}
struct ChatJumpToLatestButton: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; var newCount: Int; var action: () -> Void
    var body: some View {
        let label = newCount > 0 ? hub.t("jumpToLatestNew", ["count": "\(newCount)"]) : hub.t("jumpToLatest")
        Button(action: action) { Image(systemName: "arrow.down").font(AppFont.font(.body, weight: .semibold)) }.composerGlassButton().composerCircleFloatShadow(dark: p.dark).accessibilityLabel(label).help(label)
        .overlay(alignment: .topTrailing) {
            if newCount > 0 { Text(newCount > 99 ? "99+" : "\(newCount)").font(AppFont.font(.caption, weight: .semibold)).monospacedDigit().foregroundStyle(Color.white).padding(.horizontal, 6).frame(minWidth: 20, minHeight: 18).background(p.danger, in: Capsule()).offset(x: 6, y: -6).allowsHitTesting(false).accessibilityHidden(true).transition(.scale(scale: 0.7).combined(with: .opacity)) }
        }.animation(.easeOut(duration: 0.15), value: newCount > 0).help(label).accessibilityLabel(label).accessibilityIdentifier("chat.jumpToLatest")
    }
}
