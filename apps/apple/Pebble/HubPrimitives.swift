import SwiftUI
#if os(iOS)
import UIKit
#endif
// Delegate PressStyle directly to canonical PebblePressButtonStyle (pebble-kit SSOT).
typealias PressStyle = PebblePressButtonStyle
struct Tag: View {
    var text: String; var bg: Color; var fg: Color; var body: some View { Text(text).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(fg).lineLimit(1).minimumScaleFactor(0.8).truncationMode(.tail).padding(.horizontal, 8).padding(.vertical, 3).background(bg, in: Capsule()).layoutPriority(0.5) }
}
struct StatusIndicator: View {
    var text: String; var color: Color; var showDot: Bool = true
    var body: some View {
        HStack(spacing: 5) {
            if showDot { Circle().fill(color).frame(width: 6, height: 6).accessibilityHidden(true) }
            Text(text).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(color).lineLimit(1).minimumScaleFactor(0.8).truncationMode(.tail)
        }.layoutPriority(0.5)
    }
}
struct StatusText: View {
    @Environment(\.palette) private var p; var text: String; var error = true; var body: some View { Label(text, systemImage: error ? "exclamationmark.triangle.fill" : "checkmark.circle.fill").font(AppFont.font(.body)).foregroundStyle(error ? p.danger : p.sageInk) }
}
struct ConfirmItem: Identifiable { let id = UUID(); var title: String; var message: String; var destructive = true; var action: () async -> Void }
extension View {
    func confirmAlert(_ item: Binding<ConfirmItem?>) -> some View { alert(item.wrappedValue?.title ?? "", isPresented: Binding(get: { item.wrappedValue != nil }, set: { if !$0 { item.wrappedValue = nil } }), presenting: item.wrappedValue) { c in Button(L.t("cancel"), role: .cancel) {}; Button(L.t("confirm"), role: c.destructive ? .destructive : nil) { Task { await c.action() } } } message: { c in Text(c.message) } }
}
struct FlowLayout: Layout {
    var spacing: CGFloat = 8; func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize { let maxW = proposal.width ?? .infinity; let boundedW = maxW.isFinite && maxW > 0; let itemProposal = ProposedViewSize(width: boundedW ? maxW : nil, height: nil); var x: CGFloat = 0, y: CGFloat = 0, rowH: CGFloat = 0, width: CGFloat = 0; for v in subviews { let raw = v.sizeThatFits(itemProposal); let w = boundedW ? min(raw.width, maxW) : raw.width; if x > 0, x + w > maxW { x = 0; y += rowH + spacing; rowH = 0 }; x += w + spacing; rowH = max(rowH, raw.height); width = max(width, x - spacing) }; return CGSize(width: proposal.width ?? width, height: y + rowH) }; func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) { let maxW = bounds.width; let boundedW = maxW.isFinite && maxW > 0; let itemProposal = ProposedViewSize(width: boundedW ? maxW : nil, height: nil); var x = bounds.minX, y = bounds.minY, rowH: CGFloat = 0; for v in subviews { let raw = v.sizeThatFits(itemProposal); let w = boundedW ? min(raw.width, maxW) : raw.width; if x > bounds.minX, x + w > bounds.maxX { x = bounds.minX; y += rowH + spacing; rowH = 0 }; v.place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(width: w, height: raw.height)); x += w + spacing; rowH = max(rowH, raw.height) } }
}
struct HubAdaptiveBannerRow<Content: View, Actions: View>: View {
    var spacing: CGFloat = 8
    let content: Content
    let actions: Actions
    init(spacing: CGFloat = 8, @ViewBuilder content: () -> Content, @ViewBuilder actions: () -> Actions) {
        self.spacing = spacing
        self.content = content()
        self.actions = actions()
    }
    var body: some View {
        ViewThatFits(in: .horizontal) {
            HStack(alignment: .center, spacing: spacing) {
                content
                    .frame(maxWidth: .infinity, alignment: .leading)
                HStack(spacing: spacing) {
                    actions
                }
                .lineLimit(1)
                .fixedSize(horizontal: true, vertical: false)
            }
            VStack(alignment: .leading, spacing: spacing) {
                content
                    .frame(maxWidth: .infinity, alignment: .leading)
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: spacing) {
                        actions
                    }
                    .lineLimit(1)
                    .fixedSize(horizontal: true, vertical: false)
                    .frame(maxWidth: .infinity, alignment: .trailing)
                    FlowLayout(spacing: spacing) {
                        actions
                    }
                    .lineLimit(1)
                    .minimumScaleFactor(0.85)
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}
enum HubSegmentedFallbackStyle: Equatable {
    case grid
    case menu
}
struct HubSegmentedPicker<Selection: Hashable>: View {
    @Environment(\.hubCompact) private var compact
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @Binding var selection: Selection
    var options: [(Selection, String)]
    var compactFallback: HubSegmentedFallbackStyle = .grid

    private var currentLabel: String {
        options.first(where: { $0.0 == selection })?.1 ?? options.first?.1 ?? ""
    }

    var body: some View {
        let labels = options.map(\.1)
        if HubSegmentedLayout.shouldUseFallback(
            labels: labels,
            isCompact: compact,
            isAccessibilitySize: dynamicTypeSize.isAccessibilitySize
        ) {
            switch compactFallback {
            case .grid:
                HubOptionGrid(
                    selection: $selection,
                    options: options,
                    columns: HubSegmentedLayout.fallbackGridColumns(labels: labels, isCompact: compact)
                )
            case .menu:
                Menu {
                    ForEach(options.indices, id: \.self) { idx in
                        let opt = options[idx]
                        Button {
                            selection = opt.0
                        } label: {
                            if selection == opt.0 {
                                Label(opt.1, systemImage: "checkmark")
                            } else {
                                Text(opt.1)
                            }
                        }
                    }
                } label: {
                    HStack(spacing: 4) {
                        Text(currentLabel)
                            .font(AppFont.font(.secondary, weight: .medium))
                            .lineLimit(1)
                            .minimumScaleFactor(0.85)
                        Image(systemName: "chevron.up.chevron.down")
                            .font(AppFont.font(.caption, weight: .semibold))
                            .imageScale(.small)
                            .accessibilityHidden(true)
                    }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .menuIndicator(.hidden)
                .accessibilityValue(currentLabel)
            }
        } else {
            Picker("", selection: $selection) {
                ForEach(options.indices, id: \.self) { idx in let opt = options[idx]; Text(opt.1).tag(opt.0) }
            }.pickerStyle(.segmented).labelsHidden().frame(maxWidth: .infinity)
        }
    }
}
/// Native multi-column grid of selectable bordered/prominent buttons for 4+ or wide-label choices
/// inside narrow containers (e.g. 320pt floating drawers, inspector panels, or compact sheets)
/// where a single-row `.pickerStyle(.segmented)` clips or truncates segment labels.
struct HubOptionGrid<Selection: Hashable>: View {
    @Environment(\.palette) private var p
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @Binding var selection: Selection
    var options: [(Selection, String)]
    var columns: Int = 2
    var onSelect: ((Selection) -> Void)? = nil

    private var effectiveColumns: Int {
        let clamped = max(1, columns)
        return dynamicTypeSize.isAccessibilitySize ? 1 : clamped
    }

    private var gridColumns: [GridItem] {
        Array(repeating: GridItem(.flexible(minimum: 0), spacing: 8), count: effectiveColumns)
    }

    var body: some View {
        LazyVGrid(columns: gridColumns, spacing: 8) {
            ForEach(options.indices, id: \.self) { idx in
                let opt = options[idx]
                let isSelected = opt.0 == selection
                if isSelected {
                    Button {
                        guard selection != opt.0 else { return }
                        selection = opt.0
                        onSelect?(opt.0)
                    } label: {
                        Text(opt.1)
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .lineLimit(2)
                            .multilineTextAlignment(.center)
                            .minimumScaleFactor(0.8)
                            .frame(maxWidth: .infinity, minHeight: platformIsTouch ? 24 : 0)
                            .hubProminentForeground()
                    }
                    .buttonStyle(.borderedProminent)
                    .buttonBorderShape(.roundedRectangle(radius: 8))
                    .tint(p.accent)
                    .controlSize(platformControlSize)
                    .accessibilityAddTraits(.isSelected)
                } else {
                    Button {
                        guard selection != opt.0 else { return }
                        selection = opt.0
                        onSelect?(opt.0)
                    } label: {
                        Text(opt.1)
                            .font(AppFont.font(.secondary, weight: .medium))
                            .lineLimit(2)
                            .multilineTextAlignment(.center)
                            .minimumScaleFactor(0.8)
                            .frame(maxWidth: .infinity, minHeight: platformIsTouch ? 24 : 0)
                    }
                    .buttonStyle(.bordered)
                    .buttonBorderShape(.roundedRectangle(radius: 8))
                    .controlSize(platformControlSize)
                }
            }
        }
    }
}
struct HubMenuPicker<Selection: Hashable>: View {
    @Environment(\.palette) private var p; var title: String; @Binding var selection: Selection; var options: [(Selection, String)]; var fallbackLabel: String? = nil; var disabled: Bool = false; private var currentLabel: String { options.first(where: { $0.0 == selection })?.1 ?? fallbackLabel ?? "" }
    var body: some View {
        if disabled || options.isEmpty { LabeledContent { Text(currentLabel).foregroundStyle(p.mute).lineLimit(1).minimumScaleFactor(0.85).truncationMode(.middle) } label: { Text(title).lineLimit(2).multilineTextAlignment(.leading) }.frame(minHeight: platformIsTouch ? 24 : 0, alignment: .leading) } else {
            LabeledContent {
                Menu {
                    ForEach(options.indices, id: \.self) { idx in
                        let opt = options[idx]
                        Button { selection = opt.0 } label: {
                            if selection == opt.0 { Label(opt.1, systemImage: "checkmark") } else { Text(opt.1) }
                        }
                    }
                } label: {
                    HStack(alignment: .center, spacing: 4) {
                        Text(currentLabel).foregroundStyle(p.text2).lineLimit(1).minimumScaleFactor(0.85).truncationMode(.middle)
                        Image(systemName: "chevron.up.chevron.down").font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.mute)
                    }.frame(minHeight: platformIsTouch ? 24 : 0, alignment: .trailing).contentShape(Rectangle())
                }.hubBorderlessMenu().menuIndicator(.hidden).accessibilityLabel(title).help(title).accessibilityValue(currentLabel)
            } label: { Text(title).lineLimit(2).multilineTextAlignment(.leading) }
        }
    }
}
struct HubSheetScaffold<Content: View>: View {
    @Environment(\.palette) private var p
    #if !os(iOS)
    @Environment(\.controlActiveState) private var controlActiveState
    #endif
    var title: String; var closeTitle: String = L.t("close"); var onClose: (() -> Void)? = nil; var enableCancelShortcut = true; var actionTitle: String? = nil; var actionRole: ButtonRole? = nil; var actionDisabled = false; var loading = false; var onAction: (() -> Void)? = nil; var actionIdentifier: String? = nil; var searchText: Binding<String>? = nil; var searchPrompt: String = ""; var searchIdentifier: String? = nil; var surface: Color? = nil; var onHeaderHeightChange: ((CGFloat) -> Void)? = nil
    @ViewBuilder var content: () -> Content
    #if !os(iOS)
    @ViewBuilder private var macHeaderBar: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                Group {
                    if let onClose {
                        let closeBtn = Button(closeTitle, action: onClose).buttonStyle(.bordered).buttonBorderShape(.capsule)
                            .controlSize(platformControlSize)
                            .lineLimit(1)
                            .minimumScaleFactor(0.85)
                        if enableCancelShortcut { closeBtn.keyboardShortcut(.cancelAction) } else { closeBtn }
                    } else { Color.clear.frame(width: 68, height: 1) }
                }.frame(minWidth: 68, alignment: .leading)
                Text(title).font(AppFont.font(.cardTitle, weight: .semibold)).foregroundStyle(p.text).lineLimit(1).minimumScaleFactor(0.85).truncationMode(.tail).frame(maxWidth: .infinity)
                Group {
                    if let actionTitle, let onAction {
                        let isDisabled = actionDisabled || loading; let fg: Color = isDisabled ? p.mute : (actionRole == .destructive ? .white : (controlActiveState == .inactive ? p.text : p.onAccent))
                        let actionBtn = Button(role: actionRole, action: onAction) {
                            HubLoadingLabel(loading: loading) { Text(actionTitle).lineLimit(1).minimumScaleFactor(0.85).foregroundStyle(fg) }
                        }.buttonStyle(.borderedProminent).buttonBorderShape(.capsule)
                        .controlSize(platformControlSize)
                        .tint(actionRole == .destructive ? p.danger : p.accent).disabled(isDisabled).accessibilityIdentifier(actionIdentifier ?? "")
                        if actionRole == .destructive { actionBtn } else { actionBtn.keyboardShortcut(.defaultAction) }
                    } else { Color.clear.frame(width: 68, height: 1) }
                }.frame(minWidth: 68, alignment: .trailing)
            }.padding(.horizontal, 16).padding(.top, 14).padding(.bottom, 10)
            if let searchText { HubSearchBar(text: searchText, placeholder: searchPrompt, identifier: searchIdentifier, floatingGlass: true).padding(.horizontal, 16).padding(.bottom, 8) }
        }
    }
    #endif
    var body: some View {
        let bg = surface ?? p.page
        #if os(iOS)
        NavigationStack {
            let root = content().frame(maxWidth: .infinity, maxHeight: .infinity).background(bg.ignoresSafeArea()).navigationTitle(title).navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    if let onClose {
                        ToolbarItem(placement: .cancellationAction) {
                            let closeBtn = Button(closeTitle, action: onClose)
                            if enableCancelShortcut { closeBtn.keyboardShortcut(.cancelAction) } else { closeBtn }
                        }
                    }
                    if let actionTitle, let onAction {
                        ToolbarItem(placement: .confirmationAction) {
                            Button(role: actionRole, action: onAction) {
                                HubLoadingLabel(loading: loading) { Text(actionTitle) }
                            }.tint(actionRole == .destructive ? p.danger : nil).disabled(actionDisabled || loading).accessibilityIdentifier(actionIdentifier ?? "")
                        }
                    }
                }
            if let searchText { root.searchable(text: searchText, prompt: searchPrompt) } else { root }
        }
        #else
        content().frame(maxWidth: .infinity, maxHeight: .infinity)
            .hubSafeAreaBar(edge: .top, fadeColor: bg) {
                macHeaderBar
                    .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height in if height > 0 { onHeaderHeightChange?(height) } }
            }.background(bg.ignoresSafeArea())
        #endif
    }
}
@MainActor final class HubChatScrollController {
    var isPinnedToBottom = true; var hasUserScrolledAway = false; var isUserScrolling = false; var isJumpingToLatest = false; var didInitialScroll = false; var suppressAwayUntil = Date.distantPast; var keyboardSettlingUntil: TimeInterval = 0; var lastNormalizedY: Double = 0; var lastContentHeight: Double = 0; var lastContainerHeight: Double = 0; var pendingRestoreY: Double? = nil; var syncBaselineIds: Set<String> = []; var scrollBottomTask: Task<Void, Never>? = nil; var jumpSettleTask: Task<Void, Never>? = nil; var searchScrollTask: Task<Void, Never>? = nil; var onScrollEdge: ((Edge, Bool, Bool) -> Void)? = nil
    var isKeyboardSettling: Bool { Date().timeIntervalSinceReferenceDate < keyboardSettlingUntil }
    private var lastBottomScrollAt: TimeInterval = 0
    private var lastBottomScrollAnimated = false
    private var trailingBottomScrollTask: Task<Void, Never>? = nil
    private var pendingTrailingAnimated = false
    func scrollToEdge(_ edge: Edge, animated: Bool, force: Bool = false) {
        if edge == .bottom && !force {
            let now = Date().timeIntervalSinceReferenceDate
            let elapsed = now - lastBottomScrollAt
            if elapsed < 0.045 && (!animated || lastBottomScrollAnimated) {
                pendingTrailingAnimated = pendingTrailingAnimated || animated
                if trailingBottomScrollTask == nil {
                    let delayMs = max(1, Int(((0.045 - elapsed) * 1000.0).rounded(.up)))
                    trailingBottomScrollTask = Task { @MainActor [weak self] in
                        try? await Task.sleep(for: .milliseconds(delayMs))
                        guard let self, !Task.isCancelled else { return }
                        self.trailingBottomScrollTask = nil
                        let anim = self.pendingTrailingAnimated
                        self.pendingTrailingAnimated = false
                        guard self.isPinnedToBottom, !self.isUserScrolling, !self.isJumpingToLatest else { return }
                        self.lastBottomScrollAt = Date().timeIntervalSinceReferenceDate
                        self.lastBottomScrollAnimated = anim
                        self.onScrollEdge?(.bottom, anim, false)
                    }
                }
                return
            }
            trailingBottomScrollTask?.cancel()
            trailingBottomScrollTask = nil
            pendingTrailingAnimated = false
            lastBottomScrollAt = now; lastBottomScrollAnimated = animated
        } else if edge == .bottom {
            trailingBottomScrollTask?.cancel()
            trailingBottomScrollTask = nil
            pendingTrailingAnimated = false
            lastBottomScrollAt = Date().timeIntervalSinceReferenceDate; lastBottomScrollAnimated = animated
        }
        onScrollEdge?(edge, animated, force)
    }
    func cancelAutoScroll() { scrollBottomTask?.cancel(); scrollBottomTask = nil; trailingBottomScrollTask?.cancel(); trailingBottomScrollTask = nil; pendingTrailingAnimated = false }; func cancelJumpToLatest() { jumpSettleTask?.cancel(); jumpSettleTask = nil; isJumpingToLatest = false }; func cancelAllTasks() { cancelAutoScroll(); searchScrollTask?.cancel(); searchScrollTask = nil; cancelJumpToLatest() }
}
private struct HubChatScrollMetrics: Equatable { let isNearBottom: Bool; let isCloseToBottom: Bool; let isNearTop: Bool; let isScrollable: Bool; let scrollZone: ChatSearchLogic.ScrollZone; let contentHeightBucket: Int; let containerWidthBucket: Int; let viewportHeightBucket: Int; let bottomInsetBucket: Int; let offsetBucket: Int; let needsBottomSnap: Bool }
private final class HubScrollObserverState { var userScrolling = false; var lastReportedPin: Bool? = nil; var contentHeight: Double = 0; var normalizedY: Double = 0; var inAction = false }
private func safeScrollBucket(_ value: Double, step: Double) -> Int {
    guard value.isFinite, step > 0 else { return 0 }
    let scaled = (value / step).rounded()
    guard scaled.isFinite, scaled >= Double(Int.min / 2), scaled <= Double(Int.max / 2) else { return 0 }
    return Int(scaled)
}
private struct HubChatScrollObserverModifier: ViewModifier {
    var onPinChanged: (Bool) -> Void; var onContentHeightChanged: () -> Void; var onScrollZoneChanged: ((ChatSearchLogic.ScrollZone) -> Void)? = nil; var onUserScrollStart: (() -> Void)? = nil; var onUserScrollStateChanged: ((Bool) -> Void)? = nil; var onNearTop: ((Double, Double) -> Void)? = nil; var isProgrammaticSettling: (() -> Bool)? = nil; var isKeyboardSettling: (() -> Bool)? = nil; @State private var obs = HubScrollObserverState(); private func emitPin(_ pinned: Bool) { guard obs.lastReportedPin != pinned else { return }; obs.lastReportedPin = pinned; onPinChanged(pinned) }
    func body(content: Content) -> some View {
        if #available(iOS 18.0, macOS 15.0, *) {
            content
                .onScrollPhaseChange { prevPhase, nextPhase in let active = (nextPhase == .interacting || nextPhase == .decelerating); if obs.userScrolling != active { obs.userScrolling = active; onUserScrollStateChanged?(active) }; if nextPhase == .interacting && prevPhase != .interacting { onUserScrollStart?() } }.onScrollGeometryChange(for: HubChatScrollMetrics.self) { geo in
                    let rawContentH = Double(geo.contentSize.height); let rawContainerH = Double(geo.containerSize.height)
                    let contentH = rawContentH.isFinite ? max(0, rawContentH) : 0
                    let containerH = rawContainerH.isFinite ? max(0, rawContainerH) : 0
                    let visibleMaxY = Double(geo.visibleRect.maxY).isFinite ? Double(geo.visibleRect.maxY) : 0
                    let bottomInset = Double(geo.contentInsets.bottom).isFinite ? Double(geo.contentInsets.bottom) : 0
                    let topInset = Double(geo.contentInsets.top).isFinite ? Double(geo.contentInsets.top) : 0
                    let offsetY = Double(geo.contentOffset.y).isFinite ? Double(geo.contentOffset.y) : 0
                    let dist = ChatSearchLogic.distanceToBottom(contentSizeHeight: contentH, visibleRectMaxY: visibleMaxY, bottomInset: bottomInset)
                    let normalizedY = max(0, offsetY + topInset)
                    obs.contentHeight = contentH; obs.normalizedY = normalizedY
                    let heightBucket = safeScrollBucket(contentH, step: 4.0)
                    let widthBucket = safeScrollBucket(Double(geo.containerSize.width), step: 2.0)
                    let viewportHeightBucket = safeScrollBucket(containerH, step: 4.0)
                    let bottomInsetBucket = safeScrollBucket(bottomInset, step: 4.0)
                    let offsetBucket = safeScrollBucket(offsetY, step: 4.0)
                    let zone = ChatSearchLogic.scrollZone(distance: dist, viewport: containerH)
                    return HubChatScrollMetrics(isNearBottom: dist <= 96, isCloseToBottom: dist <= 40, isNearTop: normalizedY <= ChatTimelineWindow.nearTopThreshold, isScrollable: containerH > 0 && contentH > containerH + 100, scrollZone: zone, contentHeightBucket: heightBucket, containerWidthBucket: widthBucket, viewportHeightBucket: viewportHeightBucket, bottomInsetBucket: bottomInsetBucket, offsetBucket: offsetBucket, needsBottomSnap: containerH > 0 && contentH > containerH + 1 && dist > 4)
                } action: { oldVal, newVal in
                    guard !obs.inAction, newVal.viewportHeightBucket > 0, newVal.contentHeightBucket > 0 else { return }
                    obs.inAction = true; defer { obs.inAction = false }
                    let resized = oldVal.containerWidthBucket != newVal.containerWidthBucket || platformLiveSplitResizeActive
                    let pureGrowth = ChatSearchLogic.isPureContentGrowth(prevHeightBucket: oldVal.contentHeightBucket, nextHeightBucket: newVal.contentHeightBucket, prevOffsetBucket: oldVal.offsetBucket, nextOffsetBucket: newVal.offsetBucket, userScrolling: obs.userScrolling)
                    let passiveShrink = ChatSearchLogic.isPassiveViewportShrink(prevViewportBucket: oldVal.viewportHeightBucket, nextViewportBucket: newVal.viewportHeightBucket, prevBottomInsetBucket: oldVal.bottomInsetBucket, nextBottomInsetBucket: newVal.bottomInsetBucket, prevOffsetBucket: oldVal.offsetBucket, nextOffsetBucket: newVal.offsetBucket, userScrolling: obs.userScrolling)
                    let passiveExpand = ChatSearchLogic.isPassiveViewportExpand(prevViewportBucket: oldVal.viewportHeightBucket, nextViewportBucket: newVal.viewportHeightBucket, prevBottomInsetBucket: oldVal.bottomInsetBucket, nextBottomInsetBucket: newVal.bottomInsetBucket, userScrolling: obs.userScrolling)
                    if pureGrowth || passiveShrink || passiveExpand {
                        if newVal.isCloseToBottom { emitPin(true) }
                        if !resized && !obs.userScrolling && newVal.needsBottomSnap && pureGrowth { onContentHeightChanged() }
                        return
                    }
                    let heightChanged = oldVal.contentHeightBucket != newVal.contentHeightBucket; let settling = isProgrammaticSettling?() == true; let kbSettling = isKeyboardSettling?() == true; let suppressLayoutUnpin = ChatSearchLogic.shouldIgnoreNonUserGeometryUnpin(userScrolling: obs.userScrolling, withinSuppressionWindow: settling, heightChanged: heightChanged, keyboardSettling: kbSettling); let upward = ChatSearchLogic.isUserUpwardScroll(prevHeightBucket: oldVal.contentHeightBucket, nextHeightBucket: newVal.contentHeightBucket, prevViewportBucket: oldVal.viewportHeightBucket, nextViewportBucket: newVal.viewportHeightBucket, prevBottomInsetBucket: oldVal.bottomInsetBucket, nextBottomInsetBucket: newVal.bottomInsetBucket, prevOffsetBucket: oldVal.offsetBucket, nextOffsetBucket: newVal.offsetBucket, resized: resized)
                    if upward { if suppressLayoutUnpin { if !resized && !kbSettling && newVal.needsBottomSnap { onContentHeightChanged() }; return }; if !(resized && !obs.userScrolling) { onUserScrollStart?(); emitPin(false) } } else if !newVal.isNearBottom { if !obs.userScrolling && (settling || kbSettling || resized) { if !resized && !kbSettling && newVal.needsBottomSnap { onContentHeightChanged() }; return }; emitPin(false) } else if newVal.isCloseToBottom && (!obs.userScrolling || newVal.offsetBucket >= oldVal.offsetBucket) { emitPin(true) }; if !kbSettling && (newVal.scrollZone != oldVal.scrollZone || newVal.scrollZone == .far) { onScrollZoneChanged?(newVal.scrollZone) }; if !resized && !kbSettling && newVal.isNearTop && newVal.isScrollable && !newVal.isNearBottom { onNearTop?(obs.contentHeight, obs.normalizedY) }; if !resized && !kbSettling && !upward && oldVal.contentHeightBucket != newVal.contentHeightBucket && !obs.userScrolling && newVal.needsBottomSnap { onContentHeightChanged() }
                }
        } else { content }
    }
}
struct HubChatScrollObserverCallbacks {
    var onPinChanged: (Bool) -> Void
    var onContentHeightChanged: () -> Void
    var onScrollZoneChanged: ((ChatSearchLogic.ScrollZone) -> Void)? = nil
    var onUserScrollStart: (() -> Void)? = nil
    var onUserScrollStateChanged: ((Bool) -> Void)? = nil
    var onNearTop: ((Double, Double) -> Void)? = nil
    var onNearBottom: (() -> Void)? = nil
    var isProgrammaticSettling: (() -> Bool)? = nil
    var isKeyboardSettling: (() -> Bool)? = nil
}
struct HubScrollEdgeCommand: Equatable { var seq: Int; var edge: Edge; var animated: Bool }
struct HubScrollPrependAnchor: Equatable { var seq: Int; var prevContentHeight: Double; var prevNormalizedY: Double }
@available(iOS 18.0, macOS 15.0, *) private struct HubSmoothGeoSnapshot: Equatable {
    let prependHeightBucket: Double
    let restoreHeightBucket: Int
    let viewportHeightBucket: Int
    let bottomInsetBucket: Int
    let overscrollBucket: Int
    let observerMetrics: HubChatScrollMetrics?
}
@available(iOS 18.0, macOS 15.0, *) private final class HubScrollGeoBox {
    var targetY: Double = 0
    var distanceToBottom: Double = 0
    var bottomOverscroll: Double = 0
    var contentHeight: Double = 0
    var containerHeight: Double = 0
    var usableHeight: Double = 0
    var normalizedY: Double = 0
    var hasContainer = false
    var appliedPrependSeq: Int = 0
    var isApplyingScroll = false
    var settleState = ChatKeyboardScrollSettleState()
    var keyboardDidHideCleanupTask: Task<Void, Never>? = nil
    var obs = HubScrollObserverState()
}
@available(iOS 18.0, macOS 15.0, *) private struct HubSmoothScrollToBottomModifier: ViewModifier {
    var trigger: Int; var edgeCommand: HubScrollEdgeCommand?; var controller: HubChatScrollController?; var prependAnchor: HubScrollPrependAnchor?
    var reduceMotion: Bool; var bottomId: String; var fallbackProxy: ScrollViewProxy; var observer: HubChatScrollObserverCallbacks? = nil; @State private var scrollPosition = ScrollPosition(idType: Never.self); @State private var geoBox = HubScrollGeoBox()
    private func emitPin(_ pinned: Bool) {
        guard let observer, geoBox.obs.lastReportedPin != pinned else { return }
        geoBox.obs.lastReportedPin = pinned
        observer.onPinChanged(pinned)
    }
    private func scrollToEdge(_ edge: Edge, animated: Bool, force: Bool, duration: Double = 0.28, useKeyboardCurve: Bool = false) {
        guard !geoBox.isApplyingScroll else { return }
        if !force, controller?.isUserScrolling == true { return }
        var effectiveEdge = edge
        if edge == .bottom, geoBox.hasContainer {
            let effectiveViewport = geoBox.usableHeight > 0 ? geoBox.usableHeight : geoBox.containerHeight
            if geoBox.contentHeight <= effectiveViewport + 1 {
                if geoBox.bottomOverscroll > 2.0 || (force && geoBox.normalizedY > 1.0) {
                    effectiveEdge = .top
                } else {
                    return
                }
            } else if !ChatSearchLogic.shouldEmitBottomScroll(distanceToBottom: geoBox.distanceToBottom, bottomOverscroll: geoBox.bottomOverscroll, force: force) {
                return
            }
        }
        geoBox.isApplyingScroll = true
        defer { geoBox.isApplyingScroll = false }
        let perform = {
            if effectiveEdge == .top {
                scrollPosition.scrollTo(edge: .top)
            } else if geoBox.hasContainer {
                if geoBox.bottomOverscroll > 2.0 {
                    let effectiveViewport = geoBox.usableHeight > 0 ? geoBox.usableHeight : geoBox.containerHeight
                    let targetY = max(0, geoBox.contentHeight - effectiveViewport)
                    scrollPosition.scrollTo(y: targetY)
                } else {
                    scrollPosition.scrollTo(edge: .bottom)
                }
            } else {
                fallbackProxy.scrollTo(bottomId, anchor: .bottom)
            }
        }
        if !animated || reduceMotion {
            var t = Transaction()
            t.disablesAnimations = true
            withTransaction(t) { perform() }
        } else if useKeyboardCurve {
            // Fast-out critically-damped curve matching UIKit's keyboard animation curve so thread and composer settle in lockstep.
            withAnimation(.timingCurve(0.20, 0.84, 0.30, 1.0, duration: duration)) { perform() }
        } else {
            withAnimation(.smooth(duration: duration)) { perform() }
        }
    }
    private func syncKeyboardSettlingDeadline() {
        let deadline = max(geoBox.settleState.hideDeadline, geoBox.settleState.showDeadline)
        if let ctl = controller, deadline > ctl.keyboardSettlingUntil {
            ctl.keyboardSettlingUntil = deadline
        }
    }
    private func performKeyboardAction(_ action: ChatKeyboardScrollAction) {
        syncKeyboardSettlingDeadline()
        switch action {
        case .none:
            return
        case let .clampBottom(animated, duration):
            guard geoBox.hasContainer, geoBox.bottomOverscroll > 2.0, controller?.isUserScrolling != true else { return }
            scrollToEdge(.bottom, animated: animated, force: true, duration: duration, useKeyboardCurve: animated)
        case let .followBottom(animated, duration):
            guard geoBox.hasContainer,
                  controller?.isPinnedToBottom == true,
                  controller?.isUserScrolling != true,
                  controller?.isJumpingToLatest != true else { return }
            let effectiveViewport = geoBox.usableHeight > 0 ? geoBox.usableHeight : geoBox.containerHeight
            guard geoBox.contentHeight > effectiveViewport + 1, geoBox.distanceToBottom > 4.0 else { return }
            scrollToEdge(.bottom, animated: animated, force: false, duration: duration, useKeyboardCurve: animated)
        }
    }
    private func scheduleKeyboardDidHideCleanup() {
        geoBox.keyboardDidHideCleanupTask?.cancel()
        let now = Date().timeIntervalSinceReferenceDate
        let remaining = geoBox.settleState.hideDeadline - now
        if remaining <= 0.02 {
            let action = geoBox.settleState.onKeyboardDidHide(
                now: now,
                currentOverscroll: geoBox.bottomOverscroll,
                isUserScrolling: controller?.isUserScrolling == true
            )
            performKeyboardAction(action)
            return
        }
        let delayMs = max(20, min(Int((remaining * 1000.0).rounded()), 240))
        geoBox.keyboardDidHideCleanupTask = Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(delayMs))
            guard !Task.isCancelled else { return }
            geoBox.keyboardDidHideCleanupTask = nil
            let action = geoBox.settleState.onKeyboardDidHide(
                now: Date().timeIntervalSinceReferenceDate,
                currentOverscroll: geoBox.bottomOverscroll,
                isUserScrolling: controller?.isUserScrolling == true
            )
            performKeyboardAction(action)
        }
    }
    private func applyRestoreYIfReady(contentHeight: Double) {
        guard !geoBox.isApplyingScroll,
              contentHeight.isFinite,
              geoBox.hasContainer,
              let targetY = controller?.pendingRestoreY else { return }
        let effectiveViewport = geoBox.usableHeight > 0 ? geoBox.usableHeight : geoBox.containerHeight
        guard contentHeight > effectiveViewport + 1 else { return }
        controller?.pendingRestoreY = nil
        let clampedY = max(0, min(targetY, contentHeight - effectiveViewport))
        geoBox.isApplyingScroll = true
        defer { geoBox.isApplyingScroll = false }
        var t = Transaction(); t.disablesAnimations = true
        withTransaction(t) { scrollPosition.scrollTo(point: CGPoint(x: 0, y: clampedY)) }
    }
    private func applyPrependIfReady(contentHeight: Double) {
        guard !geoBox.isApplyingScroll, contentHeight.isFinite, let anchor = prependAnchor, anchor.seq != geoBox.appliedPrependSeq, contentHeight > anchor.prevContentHeight + 1.0 else { return }
        geoBox.appliedPrependSeq = anchor.seq
        let rawY = ChatTimelineWindow.preservedPrependTargetY(prevContentHeight: anchor.prevContentHeight, newContentHeight: contentHeight, prevNormalizedY: anchor.prevNormalizedY)
        guard rawY.isFinite, rawY >= 0 else { return }
        let effectiveViewport = geoBox.usableHeight > 0 ? geoBox.usableHeight : geoBox.containerHeight
        let maxY = geoBox.hasContainer ? max(0, contentHeight - effectiveViewport) : rawY
        let restoredY = min(rawY, maxY)
        geoBox.isApplyingScroll = true
        defer { geoBox.isApplyingScroll = false }
        var t = Transaction(); t.disablesAnimations = true
        withTransaction(t) { scrollPosition.scrollTo(point: CGPoint(x: 0, y: restoredY)) }
    }
    func body(content: Content) -> some View {
        let base = content
            .scrollPosition($scrollPosition).onScrollGeometryChange(for: HubSmoothGeoSnapshot.self) { geo in
                let rawContentH = Double(geo.contentSize.height); let rawContainerH = Double(geo.containerSize.height)
                let contentH = rawContentH.isFinite ? max(0, rawContentH) : 0
                let containerH = rawContainerH.isFinite ? max(0, rawContainerH) : 0
                let visibleMaxY = Double(geo.visibleRect.maxY).isFinite ? Double(geo.visibleRect.maxY) : 0
                let topInset = Double(geo.contentInsets.top).isFinite ? max(0, Double(geo.contentInsets.top)) : 0
                let bottomInset = Double(geo.contentInsets.bottom).isFinite ? max(0, Double(geo.contentInsets.bottom)) : 0
                let offsetY = Double(geo.contentOffset.y).isFinite ? Double(geo.contentOffset.y) : 0
                // In SwiftUI ScrollGeometry, containerSize.height is already the inset-adjusted usable viewport height.
                let usableH = containerH
                let normalizedY = max(0, offsetY + topInset)
                let targetY = ChatSearchLogic.bottomScrollTargetY(contentSizeHeight: contentH, containerHeight: containerH)
                let dist = ChatSearchLogic.distanceToBottom(contentSizeHeight: contentH, visibleRectMaxY: visibleMaxY, bottomInset: bottomInset)
                let overscroll = ChatSearchLogic.bottomOverscroll(contentSizeHeight: contentH, usableViewportHeight: usableH, normalizedY: normalizedY)
                geoBox.targetY = targetY.isFinite ? max(0, targetY) : 0
                geoBox.contentHeight = contentH
                geoBox.containerHeight = containerH
                geoBox.usableHeight = usableH
                geoBox.normalizedY = normalizedY
                controller?.lastNormalizedY = normalizedY
                controller?.lastContentHeight = contentH
                controller?.lastContainerHeight = containerH
                geoBox.distanceToBottom = dist
                geoBox.bottomOverscroll = overscroll
                geoBox.hasContainer = containerH > 0
                let viewportBucket = safeScrollBucket(containerH, step: 4.0)
                let insetBucket = safeScrollBucket(bottomInset, step: 4.0)
                let obsMetrics: HubChatScrollMetrics?
                if observer != nil {
                    geoBox.obs.contentHeight = contentH
                    geoBox.obs.normalizedY = normalizedY
                    let heightBucket = safeScrollBucket(contentH, step: 4.0)
                    let widthBucket = safeScrollBucket(Double(geo.containerSize.width), step: 2.0)
                    let offsetBucket = safeScrollBucket(offsetY, step: 4.0)
                    let zone = ChatSearchLogic.scrollZone(distance: dist, viewport: containerH)
                    obsMetrics = HubChatScrollMetrics(
                        isNearBottom: dist <= 96,
                        isCloseToBottom: dist <= 40,
                        isNearTop: normalizedY <= ChatTimelineWindow.nearTopThreshold,
                        isScrollable: containerH > 0 && contentH > containerH + 100,
                        scrollZone: zone,
                        contentHeightBucket: heightBucket,
                        containerWidthBucket: widthBucket,
                        viewportHeightBucket: viewportBucket,
                        bottomInsetBucket: insetBucket,
                        offsetBucket: offsetBucket,
                        needsBottomSnap: containerH > 0 && contentH > containerH + 1 && dist > 4
                    )
                } else {
                    obsMetrics = nil
                }
                return HubSmoothGeoSnapshot(
                    prependHeightBucket: prependAnchor != nil ? (contentH / 2.0).rounded() : 0,
                    restoreHeightBucket: controller?.pendingRestoreY != nil ? safeScrollBucket(contentH, step: 4.0) : 0,
                    viewportHeightBucket: viewportBucket,
                    bottomInsetBucket: insetBucket,
                    overscrollBucket: overscroll > 2.0 ? max(1, safeScrollBucket(overscroll, step: 4.0)) : 0,
                    observerMetrics: obsMetrics
                )
            } action: { oldVal, newVal in
                applyRestoreYIfReady(contentHeight: geoBox.contentHeight)
                applyPrependIfReady(contentHeight: geoBox.contentHeight)
                let viewportExpanded = ChatSearchLogic.isPassiveViewportExpand(
                    prevViewportBucket: oldVal.viewportHeightBucket,
                    nextViewportBucket: newVal.viewportHeightBucket,
                    prevBottomInsetBucket: oldVal.bottomInsetBucket,
                    nextBottomInsetBucket: newVal.bottomInsetBucket,
                    userScrolling: controller?.isUserScrolling == true
                )
                let viewportShrank = (oldVal.viewportHeightBucket > 0 && newVal.viewportHeightBucket < oldVal.viewportHeightBucket) ||
                    (oldVal.bottomInsetBucket > 0 && newVal.bottomInsetBucket > oldVal.bottomInsetBucket)
                let kbAction = geoBox.settleState.onGeometryChange(
                    now: Date().timeIntervalSinceReferenceDate,
                    viewportExpanded: viewportExpanded,
                    viewportShrank: viewportShrank,
                    overscroll: geoBox.bottomOverscroll,
                    overscrollBucket: newVal.overscrollBucket,
                    targetY: geoBox.targetY,
                    distanceToBottom: geoBox.distanceToBottom,
                    isPinnedToBottom: controller?.isPinnedToBottom == true,
                    isUserScrolling: controller?.isUserScrolling == true,
                    isJumpingToLatest: controller?.isJumpingToLatest == true
                )
                performKeyboardAction(kbAction)
                if let observer, let oldObs = oldVal.observerMetrics, let newObs = newVal.observerMetrics {
                    let obs = geoBox.obs
                    guard !obs.inAction, newObs.viewportHeightBucket > 0, newObs.contentHeightBucket > 0 else { return }
                    obs.inAction = true; defer { obs.inAction = false }
                    let resized = oldObs.containerWidthBucket != newObs.containerWidthBucket || platformLiveSplitResizeActive
                    let pureGrowth = ChatSearchLogic.isPureContentGrowth(prevHeightBucket: oldObs.contentHeightBucket, nextHeightBucket: newObs.contentHeightBucket, prevOffsetBucket: oldObs.offsetBucket, nextOffsetBucket: newObs.offsetBucket, userScrolling: obs.userScrolling)
                    let passiveShrink = ChatSearchLogic.isPassiveViewportShrink(prevViewportBucket: oldObs.viewportHeightBucket, nextViewportBucket: newObs.viewportHeightBucket, prevBottomInsetBucket: oldObs.bottomInsetBucket, nextBottomInsetBucket: newObs.bottomInsetBucket, prevOffsetBucket: oldObs.offsetBucket, nextOffsetBucket: newObs.offsetBucket, userScrolling: obs.userScrolling)
                    let passiveExpand = ChatSearchLogic.isPassiveViewportExpand(prevViewportBucket: oldObs.viewportHeightBucket, nextViewportBucket: newObs.viewportHeightBucket, prevBottomInsetBucket: oldObs.bottomInsetBucket, nextBottomInsetBucket: newObs.bottomInsetBucket, userScrolling: obs.userScrolling)
                    if pureGrowth || passiveShrink || passiveExpand {
                        if newObs.isCloseToBottom { emitPin(true) }
                        if !resized && !obs.userScrolling && newObs.needsBottomSnap && pureGrowth { observer.onContentHeightChanged() }
                        return
                    }
                    let heightChanged = oldObs.contentHeightBucket != newObs.contentHeightBucket
                    let settling = observer.isProgrammaticSettling?() == true
                    let kbSettling = observer.isKeyboardSettling?() == true
                    let suppressLayoutUnpin = ChatSearchLogic.shouldIgnoreNonUserGeometryUnpin(userScrolling: obs.userScrolling, withinSuppressionWindow: settling, heightChanged: heightChanged, keyboardSettling: kbSettling)
                    let upward = ChatSearchLogic.isUserUpwardScroll(prevHeightBucket: oldObs.contentHeightBucket, nextHeightBucket: newObs.contentHeightBucket, prevViewportBucket: oldObs.viewportHeightBucket, nextViewportBucket: newObs.viewportHeightBucket, prevBottomInsetBucket: oldObs.bottomInsetBucket, nextBottomInsetBucket: newObs.bottomInsetBucket, prevOffsetBucket: oldObs.offsetBucket, nextOffsetBucket: newObs.offsetBucket, resized: resized)
                    if upward {
                        if suppressLayoutUnpin {
                            if !resized && !kbSettling && newObs.needsBottomSnap { observer.onContentHeightChanged() }
                            return
                        }
                        if !(resized && !obs.userScrolling) { observer.onUserScrollStart?(); emitPin(false) }
                    } else if !newObs.isNearBottom {
                        if !obs.userScrolling && (settling || kbSettling || resized) {
                            if !resized && !kbSettling && newObs.needsBottomSnap { observer.onContentHeightChanged() }
                            return
                        }
                        emitPin(false)
                    } else if newObs.isCloseToBottom && (!obs.userScrolling || newObs.offsetBucket >= oldObs.offsetBucket) {
                        emitPin(true)
                    }
                    if !kbSettling && (newObs.scrollZone != oldObs.scrollZone || newObs.scrollZone == .far) {
                        observer.onScrollZoneChanged?(newObs.scrollZone)
                    }
                    if !resized && !kbSettling && newObs.isNearTop && newObs.isScrollable && !newObs.isNearBottom {
                        observer.onNearTop?(obs.contentHeight, obs.normalizedY)
                    }
                    if !resized && !kbSettling && newObs.isNearBottom && newObs.isScrollable && !upward {
                        observer.onNearBottom?()
                    }
                    if !resized && !kbSettling && !upward && oldObs.contentHeightBucket != newObs.contentHeightBucket && !obs.userScrolling && newObs.needsBottomSnap {
                        observer.onContentHeightChanged()
                    }
                }
            }
            .onScrollPhaseChange { prevPhase, nextPhase in
                let wasActive = (prevPhase == .interacting || prevPhase == .decelerating)
                let isActive = (nextPhase == .interacting || nextPhase == .decelerating)
                if let observer {
                    if geoBox.obs.userScrolling != isActive {
                        geoBox.obs.userScrolling = isActive
                        observer.onUserScrollStateChanged?(isActive)
                    }
                    if nextPhase == .interacting && prevPhase != .interacting {
                        observer.onUserScrollStart?()
                    }
                }
                if wasActive && !isActive && geoBox.bottomOverscroll > 2.0 {
                    let kbAction = geoBox.settleState.onUserScrollEnded(
                        now: Date().timeIntervalSinceReferenceDate,
                        currentOverscroll: geoBox.bottomOverscroll,
                        targetY: geoBox.targetY
                    )
                    performKeyboardAction(kbAction)
                }
            }
            .onAppear { controller?.onScrollEdge = { edge, animated, force in scrollToEdge(edge, animated: animated, force: force) } }
            .onDisappear {
                geoBox.keyboardDidHideCleanupTask?.cancel()
                geoBox.keyboardDidHideCleanupTask = nil
                controller?.onScrollEdge = nil
            }
            .onChange(of: trigger) { _, next in guard next > 0 else { return }; scrollToEdge(.bottom, animated: true, force: true) }
            .onChange(of: edgeCommand) { _, next in guard let next else { return }; scrollToEdge(next.edge, animated: next.animated, force: false) }
            .onChange(of: prependAnchor) { _, _ in applyPrependIfReady(contentHeight: geoBox.contentHeight) }
        #if os(iOS)
        return base
            .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardWillHideNotification)) { note in
                let duration = (note.userInfo?[UIResponder.keyboardAnimationDurationUserInfoKey] as? Double) ?? 0.25
                let beginFrame = note.userInfo?[UIResponder.keyboardFrameBeginUserInfoKey] as? CGRect
                let endFrame = note.userInfo?[UIResponder.keyboardFrameEndUserInfoKey] as? CGRect
                let delta: Double = {
                    if let beginFrame, let endFrame { return max(0, Double(endFrame.minY - beginFrame.minY)) }
                    return max(0, Double(beginFrame?.height ?? 0))
                }()
                let kbAction = geoBox.settleState.onKeyboardWillHide(
                    now: Date().timeIntervalSinceReferenceDate,
                    duration: duration,
                    keyboardDelta: delta,
                    currentOverscroll: geoBox.bottomOverscroll,
                    targetY: geoBox.targetY,
                    isUserScrolling: controller?.isUserScrolling == true
                )
                performKeyboardAction(kbAction)
            }
            .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardDidHideNotification)) { _ in
                scheduleKeyboardDidHideCleanup()
            }
            .onReceive(NotificationCenter.default.publisher(for: UIResponder.keyboardWillChangeFrameNotification)) { note in
                let duration = (note.userInfo?[UIResponder.keyboardAnimationDurationUserInfoKey] as? Double) ?? 0.25
                guard let beginFrame = note.userInfo?[UIResponder.keyboardFrameBeginUserInfoKey] as? CGRect,
                      let endFrame = note.userInfo?[UIResponder.keyboardFrameEndUserInfoKey] as? CGRect else { return }
                if let window = KeyboardAvoidanceMonitor.shared.activeWindow() {
                    let localBegin = window.convert(beginFrame, from: window.screen.coordinateSpace)
                    let localEnd = window.convert(endFrame, from: window.screen.coordinateSpace)
                    let beginOverlap = KeyboardDockGeometry.dockedOverlapHeight(keyboardFrameInWindow: localBegin, windowBounds: window.bounds)
                    let endOverlap = KeyboardDockGeometry.dockedOverlapHeight(keyboardFrameInWindow: localEnd, windowBounds: window.bounds)
                    // Floating / split / undocked keyboards in Split View do not change the docked overlap height; ignore them.
                    if beginOverlap <= 0 && endOverlap <= 0 { return }
                }
                let now = Date().timeIntervalSinceReferenceDate
                if endFrame.minY > beginFrame.minY + 1 {
                    let delta = Double(endFrame.minY - beginFrame.minY)
                    // Ignore tiny downward accessory-bar tweaks unless keyboard actually reached screen bottom
                    let screenMaxY = (UIApplication.shared.connectedScenes
                        .compactMap { ($0 as? UIWindowScene)?.screen.bounds.maxY }
                        .first) ?? 0
                    let isFullHide = screenMaxY > 0 && endFrame.minY >= screenMaxY - 2
                    guard isFullHide || delta >= 40 else { return }
                    let kbAction = geoBox.settleState.onKeyboardWillHide(
                        now: now,
                        duration: duration,
                        keyboardDelta: delta,
                        currentOverscroll: geoBox.bottomOverscroll,
                        targetY: geoBox.targetY,
                        isUserScrolling: controller?.isUserScrolling == true
                    )
                    performKeyboardAction(kbAction)
                } else if endFrame.minY < beginFrame.minY - 1 {
                    let delta = Double(beginFrame.minY - endFrame.minY)
                    guard delta >= 20 || geoBox.distanceToBottom > 4.0 else { return }
                    let kbAction = geoBox.settleState.onKeyboardWillShow(
                        now: now,
                        duration: duration,
                        keyboardDelta: delta,
                        distanceToBottom: geoBox.distanceToBottom,
                        targetY: geoBox.targetY,
                        isPinnedToBottom: controller?.isPinnedToBottom == true,
                        isUserScrolling: controller?.isUserScrolling == true,
                        isJumpingToLatest: controller?.isJumpingToLatest == true
                    )
                    performKeyboardAction(kbAction)
                }
            }
        #else
        return base
        #endif
    }
}
private struct HubLegacySmoothScrollToBottomModifier: ViewModifier {
    var trigger: Int; var edgeCommand: HubScrollEdgeCommand?; var controller: HubChatScrollController?
    var reduceMotion: Bool; var bottomId: String; var proxy: ScrollViewProxy; private func scrollToEdge(_ edge: Edge, animated: Bool) { let targetId = edge == .top ? "top" : bottomId; let anchor: UnitPoint = edge == .top ? .top : .bottom; if !animated || reduceMotion { proxy.scrollTo(targetId, anchor: anchor) } else { withAnimation(.easeOut(duration: 0.28)) { proxy.scrollTo(targetId, anchor: anchor) } } }
    func body(content: Content) -> some View { content.onAppear { controller?.onScrollEdge = { edge, animated, _ in scrollToEdge(edge, animated: animated) } }.onDisappear { controller?.onScrollEdge = nil }.onChange(of: trigger) { _, next in guard next > 0 else { return }; scrollToEdge(.bottom, animated: true) }.onChange(of: edgeCommand) { _, next in guard let next else { return }; scrollToEdge(next.edge, animated: next.animated) } }
}
extension View {
    func hubChatScrollObserver(onPinChanged: @escaping (Bool) -> Void, onContentHeightChanged: @escaping () -> Void, onScrollZoneChanged: ((ChatSearchLogic.ScrollZone) -> Void)? = nil, onUserScrollStart: (() -> Void)? = nil, onUserScrollStateChanged: ((Bool) -> Void)? = nil, onNearTop: ((Double, Double) -> Void)? = nil, isProgrammaticSettling: (() -> Bool)? = nil, isKeyboardSettling: (() -> Bool)? = nil) -> some View { modifier(HubChatScrollObserverModifier(onPinChanged: onPinChanged, onContentHeightChanged: onContentHeightChanged, onScrollZoneChanged: onScrollZoneChanged, onUserScrollStart: onUserScrollStart, onUserScrollStateChanged: onUserScrollStateChanged, onNearTop: onNearTop, isProgrammaticSettling: isProgrammaticSettling, isKeyboardSettling: isKeyboardSettling)) }; @ViewBuilder func hubSmoothScrollToBottom(trigger: Int, edgeCommand: HubScrollEdgeCommand? = nil, controller: HubChatScrollController? = nil, prependAnchor: HubScrollPrependAnchor? = nil, reduceMotion: Bool, bottomId: String = "bottom", fallbackProxy: ScrollViewProxy) -> some View { if #available(iOS 18.0, macOS 15.0, *) { modifier(HubSmoothScrollToBottomModifier(trigger: trigger, edgeCommand: edgeCommand, controller: controller, prependAnchor: prependAnchor, reduceMotion: reduceMotion, bottomId: bottomId, fallbackProxy: fallbackProxy)) } else { modifier(HubLegacySmoothScrollToBottomModifier(trigger: trigger, edgeCommand: edgeCommand, controller: controller, reduceMotion: reduceMotion, bottomId: bottomId, proxy: fallbackProxy)) } }
    @ViewBuilder func hubChatScrollEngine(trigger: Int, edgeCommand: HubScrollEdgeCommand? = nil, controller: HubChatScrollController? = nil, prependAnchor: HubScrollPrependAnchor? = nil, reduceMotion: Bool, bottomId: String = "bottom", fallbackProxy: ScrollViewProxy, observer: HubChatScrollObserverCallbacks) -> some View {
        if #available(iOS 18.0, macOS 15.0, *) {
            modifier(HubSmoothScrollToBottomModifier(trigger: trigger, edgeCommand: edgeCommand, controller: controller, prependAnchor: prependAnchor, reduceMotion: reduceMotion, bottomId: bottomId, fallbackProxy: fallbackProxy, observer: observer))
        } else {
            modifier(HubLegacySmoothScrollToBottomModifier(trigger: trigger, edgeCommand: edgeCommand, controller: controller, reduceMotion: reduceMotion, bottomId: bottomId, proxy: fallbackProxy))
        }
    }
    @ViewBuilder func hubSafeAreaBar<Bar: View>(isPresented: Bool = true, edge: VerticalEdge, fadeColor: Color? = nil, @ViewBuilder content: () -> Bar) -> some View {
        if isPresented {
            let edgeSet: Edge.Set = edge == .top ? .top : .bottom
            let base = Group {
                if #available(iOS 26.0, macOS 26.0, *) { self.scrollEdgeEffectStyle(.soft, for: edgeSet).safeAreaBar(edge: edge, spacing: 0) { content() } } else {
                    self.safeAreaInset(edge: edge, spacing: 0) {
                        if let fadeColor { content().background(LinearGradient(stops: [.init(color: fadeColor, location: 0), .init(color: fadeColor, location: 0.78), .init(color: fadeColor.opacity(0), location: 1)], startPoint: edge == .top ? .top : .bottom, endPoint: edge == .top ? .bottom : .top) .ignoresSafeArea(edges: edgeSet)) } else { content() }
                    }
                }
            }
            if edge == .bottom { base.hubIgnoreUndockedKeyboard() } else { base }
        } else {
            self
        }
    }
    @ViewBuilder func hubSplitColumnSurface(inGlassColumn: Bool, fallback: Color) -> some View {
        if inGlassColumn { self } else { self.background { fallback.ignoresSafeArea() } }
    }
    @ViewBuilder func hubFloatingComposerBar<Bar: View>(isPresented: Bool = true, fadeColor: Color? = nil, @ViewBuilder content: () -> Bar) -> some View {
        if isPresented {
            #if os(iOS)
            Group {
                if #available(iOS 26.0, *) {
                    self.scrollEdgeEffectHidden(true, for: .bottom)
                        .safeAreaInset(edge: .bottom, spacing: 0) { content() }
                } else {
                    self.safeAreaInset(edge: .bottom, spacing: 0) { content() }
                }
            }.hubIgnoreUndockedKeyboard()
            #else
            if #available(macOS 26.0, *) {
                self.scrollEdgeEffectHidden(true, for: .bottom)
                    .safeAreaInset(edge: .bottom, spacing: 0) { content() }
            } else {
                self.safeAreaInset(edge: .bottom, spacing: 0) { content() }
            }
            #endif
        } else {
            self
        }
    }
}
struct BotTagBadge: View {
    @Environment(\.palette) private var p; var tag: String; var onSelected: Bool = false; private var clean: String { tag.trimmingCharacters(in: .whitespacesAndNewlines) }
    var body: some View {
        if !clean.isEmpty { Text(clean).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.text2).lineLimit(1).truncationMode(.tail).padding(.horizontal, 6).padding(.vertical, 2).background(onSelected ? p.card : p.s1, in: Capsule()).frame(maxWidth: 112, alignment: .leading).fixedSize(horizontal: true, vertical: false) }
    }
}
func clampBotTagInput(_ raw: String) -> String {
    guard !raw.isEmpty else { return "" }
    var needsCollapse = false
    for b in raw.utf8 {
        if b == 0x0D || b == 0x0A || b == 0x09 {
            needsCollapse = true
            break
        }
    }
    if !needsCollapse {
        if raw.utf8.count <= 16 { return raw }
        var count = 0
        var idx = raw.startIndex
        while idx < raw.endIndex && count < 16 {
            idx = raw.index(after: idx)
            count &+= 1
        }
        return idx == raw.endIndex ? raw : String(raw[..<idx])
    }
    var out = ""
    out.reserveCapacity(min(raw.utf8.count, 16))
    var count = 0
    var inControlRun = false
    for ch in raw {
        if ch == "\r" || ch == "\n" || ch == "\t" || ch == "\r\n" {
            if !inControlRun {
                if count >= 16 { break }
                out.append(" ")
                count &+= 1
                inControlRun = true
            }
        } else {
            inControlRun = false
            if count >= 16 { break }
            out.append(ch)
            count &+= 1
        }
    }
    return out
}
func stripHTTPPrefix(_ raw: String) -> String {
    if raw.hasPrefix("https://") { return String(raw.dropFirst(8)) }
    if raw.hasPrefix("http://") { return String(raw.dropFirst(7)) }
    return raw
}
struct HubSearchBar: View {
    @Environment(\.palette) private var p; @Binding var text: String; var placeholder: String; var identifier: String? = nil; var floatingGlass: Bool = false; var height: CGFloat = platformSearchBarHeight; var focusOnGlobalShortcut: Bool = false; var focusTrigger: Int = 0; var onSubmit: (() -> Void)? = nil; var onEscape: (() -> Void)? = nil; @FocusState private var isFocused: Bool
    var body: some View {
        let field = HStack(spacing: 6) {
            Image(systemName: "magnifyingglass").font(AppFont.font(.secondary)).foregroundStyle(.secondary)
            TextField(placeholder, text: $text).textFieldStyle(.plain).font(AppFont.font(.secondary)).autocorrectionDisabled().noAutocap().focused($isFocused).onSubmit { onSubmit?() }
                .onKeyPress(.escape) {
                    if let onEscape { onEscape(); return .handled }
                    if !text.isEmpty { text = ""; return .handled }
                    isFocused = false
                    return .handled
                }.accessibilityIdentifier(identifier ?? "")
            if !text.isEmpty {
                Button {
                    text = ""
                    isFocused = true
                } label: { Image(systemName: "xmark.circle.fill").font(AppFont.font(.secondary)).foregroundStyle(.secondary).frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget).contentShape(Circle()) }
                .buttonStyle(.plain)
                .padding(.horizontal, platformIsTouch ? -10 : -4).padding(.vertical, platformIsTouch ? -6 : -4).help(L.t("clear")).accessibilityLabel(L.t("clear")).transition(.opacity.combined(with: .scale(scale: 0.85)))
            }
        }.animation(.easeOut(duration: 0.12), value: text.isEmpty).padding(.horizontal, 10).padding(.vertical, 4).frame(minHeight: max(height, platformSearchBarHeight)).onReceive(NotificationCenter.default.publisher(for: .hubFocusSearch)) { _ in if focusOnGlobalShortcut { isFocused = true } }.onChange(of: focusTrigger, initial: true) { _, seq in if seq > 0 { DispatchQueue.main.async { isFocused = true } } }
        if floatingGlass { if #available(iOS 26.0, macOS 26.0, *) { field.glassEffect(.regular.interactive(), in: Capsule()) } else { field.background(p.s1, in: Capsule()) } } else { field.background(p.s1, in: Capsule()) }
    }
}
struct HubListRowButtonStyle: ButtonStyle {
    @Environment(\.palette) private var p; var selected: Bool = false; var cornerRadius: CGFloat = 12; var fullWidth: Bool = true; @State private var hovering = false
    func makeBody(configuration: Configuration) -> some View { let fill: Color = if selected { Color.primary.opacity(p.dark ? 0.14 : 0.08) } else if configuration.isPressed { Color.primary.opacity(p.dark ? 0.12 : 0.07) } else if hovering { Color.primary.opacity(p.dark ? 0.06 : 0.04) } else { Color.clear }; configuration.label.frame(maxWidth: fullWidth ? .infinity : nil, alignment: .leading).background(RoundedRectangle(cornerRadius: cornerRadius, style: .continuous) .fill(fill)).contentShape(RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)).animation(.easeOut(duration: 0.12), value: hovering).animation(.easeOut(duration: 0.10), value: configuration.isPressed).onHover { hovering = $0 } }
}
struct HubLoadingLabel<Label: View>: View {
    var loading: Bool; @ViewBuilder var label: () -> Label
    var body: some View {
        label().opacity(loading ? 0 : 1)
            .overlay {
                if loading {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                }
            }
    }
}
private struct HubProminentForegroundModifier: ViewModifier {
    @Environment(\.palette) private var p
    @Environment(\.isEnabled) private var isEnabled
    #if os(macOS)
    @Environment(\.controlActiveState) private var controlActiveState
    #endif
    var disabled: Bool = false; var activeForeground: Color? = nil
    func body(content: Content) -> some View {
        let off = disabled || !isEnabled
        let on = activeForeground ?? p.onAccent
        #if os(macOS)
        let fg: Color = off ? p.mute : (controlActiveState == .inactive ? p.text : on)
        #else
        let fg: Color = off ? p.mute : on
        #endif
        content.foregroundStyle(fg)
    }
}
extension View {
    func hubProminentForeground(disabled: Bool = false, activeForeground: Color? = nil) -> some View { modifier(HubProminentForegroundModifier(disabled: disabled, activeForeground: activeForeground)) }
    /// Resets inherited root `.font(...)` so SwiftUI's native `ContentUnavailableView`
    /// renders its system symbol (~44–48pt) and `.title2` title scale on both macOS and iOS.
    func hubEmptyStateStyle() -> some View { font(nil) }
}
struct HubEmptyIcon: View {
    enum Size {
        case regular
        case medium
        case compact
        var basePointSize: CGFloat {
            switch self {
            case .regular: return 52
            case .medium: return 44
            case .compact: return 34
            }
        }
        var maxPointSize: CGFloat {
            switch self {
            case .regular: return 64
            case .medium: return 56
            case .compact: return 44
            }
        }
    }
    var systemName: String
    var size: Size = .regular
    @ScaledMetric private var scaledSize: CGFloat
    init(_ systemName: String, size: Size = .regular) {
        self.systemName = systemName
        self.size = size
        self._scaledSize = ScaledMetric(wrappedValue: size.basePointSize, relativeTo: .largeTitle)
    }
    var body: some View {
        Image(systemName: systemName)
            .font(.system(size: min(scaledSize, size.maxPointSize), weight: .regular)) // nativecheck:allow — @ScaledMetric empty-state symbol size
            .accessibilityHidden(true)
    }
}
struct HubEmptyState<Actions: View>: View {
    var title: String
    var systemImage: String
    var description: String? = nil
    var iconSize: HubEmptyIcon.Size = .regular
    @ViewBuilder var actions: () -> Actions
    init(_ title: String, systemImage: String, description: String? = nil, iconSize: HubEmptyIcon.Size = .regular, @ViewBuilder actions: @escaping () -> Actions) {
        self.title = title
        self.systemImage = systemImage
        self.description = description
        self.iconSize = iconSize
        self.actions = actions
    }
    var body: some View {
        ContentUnavailableView {
            Label {
                Text(title)
            } icon: {
                HubEmptyIcon(systemImage, size: iconSize)
            }
        } description: {
            if let description, !description.isEmpty {
                Text(description)
            }
        } actions: {
            actions()
        }
        .hubEmptyStateStyle()
    }
}
extension HubEmptyState where Actions == EmptyView {
    init(_ title: String, systemImage: String, description: String? = nil, iconSize: HubEmptyIcon.Size = .regular) {
        self.init(title, systemImage: systemImage, description: description, iconSize: iconSize) { EmptyView() }
    }
}
