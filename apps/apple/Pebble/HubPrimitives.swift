import SwiftUI

struct PressStyle: ButtonStyle {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .scaleEffect(!reduceMotion && configuration.isPressed ? 0.97 : 1)
            .animation(reduceMotion ? nil : .easeOut(duration: 0.15), value: configuration.isPressed)
    }
}

struct Tag: View {
    var text: String
    var bg: Color
    var fg: Color
    var body: some View {
        Text(text)
            .font(AppFont.font(.caption, weight: .semibold))
            .foregroundStyle(fg)
            .lineLimit(1)
            .fixedSize(horizontal: true, vertical: false)
            .padding(.horizontal, 8)
            .padding(.vertical, 3)
            .background(bg, in: Capsule())
    }
}

struct StatusIndicator: View {
    var text: String
    var color: Color
    var showDot: Bool = true
    var body: some View {
        HStack(spacing: 5) {
            if showDot {
                Circle()
                    .fill(color)
                    .frame(width: 6, height: 6)
                    .accessibilityHidden(true)
            }
            Text(text)
                .font(AppFont.font(.caption, weight: .medium))
                .foregroundStyle(color)
                .lineLimit(1)
                .fixedSize(horizontal: true, vertical: false)
        }
    }
}

struct StatusText: View {
    @Environment(\.palette) private var p
    var text: String
    var error = true
    var body: some View {
        Label(text, systemImage: error ? "exclamationmark.triangle.fill" : "checkmark.circle.fill")
            .font(AppFont.font(.body))
            .foregroundStyle(error ? p.danger : p.sageInk)
    }
}

struct ConfirmItem: Identifiable {
    let id = UUID()
    var title: String
    var message: String
    var destructive = true
    var action: () async -> Void
}

extension View {
    func confirmAlert(_ item: Binding<ConfirmItem?>) -> some View {
        alert(item.wrappedValue?.title ?? "", isPresented: Binding(get: { item.wrappedValue != nil }, set: { if !$0 { item.wrappedValue = nil } }),
              presenting: item.wrappedValue) { c in
            Button(L.t("cancel"), role: .cancel) {}
            Button(L.t("confirm"), role: c.destructive ? .destructive : nil) { Task { await c.action() } }
        } message: { c in Text(c.message) }
    }
}

struct FlowLayout: Layout {
    var spacing: CGFloat = 8

    func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let maxW = proposal.width ?? .infinity
        let boundedW = maxW.isFinite && maxW > 0
        let itemProposal = ProposedViewSize(width: boundedW ? maxW : nil, height: nil)
        var x: CGFloat = 0, y: CGFloat = 0, rowH: CGFloat = 0, width: CGFloat = 0
        for v in subviews {
            let raw = v.sizeThatFits(itemProposal)
            let w = boundedW ? min(raw.width, maxW) : raw.width
            if x > 0, x + w > maxW { x = 0; y += rowH + spacing; rowH = 0 }
            x += w + spacing
            rowH = max(rowH, raw.height)
            width = max(width, x - spacing)
        }
        return CGSize(width: proposal.width ?? width, height: y + rowH)
    }

    func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        let maxW = bounds.width
        let boundedW = maxW.isFinite && maxW > 0
        let itemProposal = ProposedViewSize(width: boundedW ? maxW : nil, height: nil)
        var x = bounds.minX, y = bounds.minY, rowH: CGFloat = 0
        for v in subviews {
            let raw = v.sizeThatFits(itemProposal)
            let w = boundedW ? min(raw.width, maxW) : raw.width
            if x > bounds.minX, x + w > bounds.maxX { x = bounds.minX; y += rowH + spacing; rowH = 0 }
            v.place(at: CGPoint(x: x, y: y), proposal: ProposedViewSize(width: w, height: raw.height))
            x += w + spacing
            rowH = max(rowH, raw.height)
        }
    }
}

struct HubSegmentedPicker<Selection: Hashable>: View {
    @Binding var selection: Selection
    var options: [(Selection, String)]

    var body: some View {
        Picker("", selection: $selection) {
            ForEach(Array(options.enumerated()), id: \.offset) { _, opt in
                Text(opt.1).tag(opt.0)
            }
        }
        .pickerStyle(.segmented)
        .labelsHidden()
        .frame(maxWidth: .infinity)
    }
}

struct HubMenuPicker<Selection: Hashable>: View {
    @Environment(\.palette) private var p
    var title: String
    @Binding var selection: Selection
    var options: [(Selection, String)]
    var fallbackLabel: String? = nil
    var disabled: Bool = false

    private var currentLabel: String {
        options.first(where: { $0.0 == selection })?.1 ?? fallbackLabel ?? ""
    }

    var body: some View {
        if disabled || options.isEmpty {
            LabeledContent {
                Text(currentLabel)
                    .foregroundStyle(p.mute)
                    .lineLimit(1)
                    .truncationMode(.middle)
            } label: {
                Text(title)
                    .lineLimit(1)
                    .fixedSize(horizontal: true, vertical: false)
                    .layoutPriority(1)
            }
            .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
        } else {
            LabeledContent {
                Menu {
                    ForEach(Array(options.enumerated()), id: \.offset) { _, opt in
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
                    HStack(alignment: .center, spacing: 4) {
                        Text(currentLabel)
                            .foregroundStyle(p.text2)
                            .lineLimit(1)
                            .truncationMode(.middle)
                        Image(systemName: "chevron.up.chevron.down")
                            .font(AppFont.font(.caption, weight: .medium))
                            .foregroundStyle(p.mute)
                    }
                    .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .trailing)
                    .contentShape(Rectangle())
                }
                .hubBorderlessMenu()
                .menuIndicator(.hidden)
                .accessibilityLabel(title)
                .help(title)
                .accessibilityValue(currentLabel)
            } label: {
                Text(title)
                    .lineLimit(1)
                    .fixedSize(horizontal: true, vertical: false)
                    .layoutPriority(1)
            }
        }
    }
}

struct HubSheetScaffold<Content: View>: View {
    @Environment(\.palette) private var p
    #if !os(iOS)
    @Environment(\.controlActiveState) private var controlActiveState
    #endif
    var title: String
    var closeTitle: String = L.t("close")
    var onClose: (() -> Void)? = nil
    var enableCancelShortcut = true
    var actionTitle: String? = nil
    var actionRole: ButtonRole? = nil
    var actionDisabled = false
    var loading = false
    var onAction: (() -> Void)? = nil
    var actionIdentifier: String? = nil
    var searchText: Binding<String>? = nil
    var searchPrompt: String = ""
    var searchIdentifier: String? = nil
    var surface: Color? = nil
    var onHeaderHeightChange: ((CGFloat) -> Void)? = nil
    @ViewBuilder var content: () -> Content

    #if !os(iOS)
    @ViewBuilder
    private var macHeaderBar: some View {
        VStack(spacing: 0) {
            HStack(spacing: 8) {
                Group {
                    if let onClose {
                        let closeBtn = Button(closeTitle, action: onClose)
                            .buttonStyle(.bordered)
                            .buttonBorderShape(.capsule)
                            .controlSize(platformControlSize)
                        if enableCancelShortcut {
                            closeBtn.keyboardShortcut(.cancelAction)
                        } else {
                            closeBtn
                        }
                    } else {
                        Color.clear.frame(width: 68, height: 1)
                    }
                }
                .frame(minWidth: 68, alignment: .leading)

                Text(title)
                    .font(AppFont.font(.cardTitle, weight: .semibold))
                    .foregroundStyle(p.text)
                    .lineLimit(1)
                    .truncationMode(.tail)
                    .frame(maxWidth: .infinity)

                Group {
                    if let actionTitle, let onAction {
                        let isDisabled = actionDisabled || loading
                        let fg: Color = isDisabled ? p.mute : (actionRole == .destructive ? .white : (controlActiveState == .inactive ? p.text : p.onAccent))
                        let actionBtn = Button(role: actionRole, action: onAction) {
                            HubLoadingLabel(loading: loading) {
                                Text(actionTitle)
                                    .foregroundStyle(fg)
                            }
                        }
                        .buttonStyle(.borderedProminent)
                        .buttonBorderShape(.capsule)
                        .controlSize(platformControlSize)
                        .tint(actionRole == .destructive ? p.danger : p.accent)
                        .disabled(isDisabled)
                        .accessibilityIdentifier(actionIdentifier ?? "")
                        if actionRole == .destructive {
                            actionBtn
                        } else {
                            actionBtn.keyboardShortcut(.defaultAction)
                        }
                    } else {
                        Color.clear.frame(width: 68, height: 1)
                    }
                }
                .frame(minWidth: 68, alignment: .trailing)
            }
            .padding(.horizontal, 16)
            .padding(.top, 14)
            .padding(.bottom, 10)

            if let searchText {
                HubSearchBar(
                    text: searchText,
                    placeholder: searchPrompt,
                    identifier: searchIdentifier,
                    floatingGlass: true
                )
                .padding(.horizontal, 16)
                .padding(.bottom, 8)
            }
        }
    }
    #endif

    var body: some View {
        let bg = surface ?? p.page
        #if os(iOS)
        NavigationStack {
            let root = content()
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                .background(bg.ignoresSafeArea())
                .navigationTitle(title)
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    if let onClose {
                        ToolbarItem(placement: .cancellationAction) {
                            let closeBtn = Button(closeTitle, action: onClose)
                            if enableCancelShortcut {
                                closeBtn.keyboardShortcut(.cancelAction)
                            } else {
                                closeBtn
                            }
                        }
                    }
                    if let actionTitle, let onAction {
                        ToolbarItem(placement: .confirmationAction) {
                            Button(role: actionRole, action: onAction) {
                                HubLoadingLabel(loading: loading) { Text(actionTitle) }
                            }
                            .tint(actionRole == .destructive ? p.danger : nil)
                            .disabled(actionDisabled || loading)
                            .accessibilityIdentifier(actionIdentifier ?? "")
                        }
                    }
                }
            if let searchText {
                root.searchable(text: searchText, prompt: searchPrompt)
            } else {
                root
            }
        }
        #else
        content()
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .hubSafeAreaBar(edge: .top, fadeColor: bg) {
                macHeaderBar
                    .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height in
                        if height > 0 {
                            onHeaderHeightChange?(height)
                        }
                    }
            }
            .background(bg.ignoresSafeArea())
        #endif
    }
}

@MainActor
final class HubChatScrollController {
    var isPinnedToBottom = true
    var hasUserScrolledAway = false
    var isUserScrolling = false
    var isJumpingToLatest = false
    var didInitialScroll = false
    var suppressAwayUntil = Date.distantPast
    var scrollBottomTask: Task<Void, Never>? = nil
    var jumpSettleTask: Task<Void, Never>? = nil
    var searchScrollTask: Task<Void, Never>? = nil
    var departingFallbackTask: Task<Void, Never>? = nil
    var onScrollEdge: ((Edge, Bool, Bool) -> Void)? = nil

    func scrollToEdge(_ edge: Edge, animated: Bool, force: Bool = false) {
        onScrollEdge?(edge, animated, force)
    }

    func cancelAutoScroll() {
        scrollBottomTask?.cancel()
        scrollBottomTask = nil
    }

    func cancelJumpToLatest() {
        jumpSettleTask?.cancel()
        jumpSettleTask = nil
        isJumpingToLatest = false
    }

    func cancelAllTasks() {
        cancelAutoScroll()
        searchScrollTask?.cancel()
        searchScrollTask = nil
        departingFallbackTask?.cancel()
        departingFallbackTask = nil
        cancelJumpToLatest()
    }
}

private struct HubChatScrollMetrics: Equatable {
    let isNearBottom: Bool
    let isCloseToBottom: Bool
    let isNearTop: Bool
    let isScrollable: Bool
    let scrollZone: ChatSearchLogic.ScrollZone
    let contentHeightBucket: Int
    let containerWidthBucket: Int
    let viewportHeightBucket: Int
    let bottomInsetBucket: Int
    let offsetBucket: Int
    let needsBottomSnap: Bool
}

private final class HubScrollObserverState {
    var userScrolling = false
    var lastReportedPin: Bool? = nil
    var contentHeight: Double = 0
    var normalizedY: Double = 0
}

private struct HubChatScrollObserverModifier: ViewModifier {
    var onPinChanged: (Bool) -> Void
    var onContentHeightChanged: () -> Void
    var onScrollZoneChanged: ((ChatSearchLogic.ScrollZone) -> Void)? = nil
    var onUserScrollStart: (() -> Void)? = nil
    var onUserScrollStateChanged: ((Bool) -> Void)? = nil
    var onNearTop: ((Double, Double) -> Void)? = nil
    var isProgrammaticSettling: (() -> Bool)? = nil
    @State private var obs = HubScrollObserverState()

    private func emitPin(_ pinned: Bool) {
        guard obs.lastReportedPin != pinned else { return }
        obs.lastReportedPin = pinned
        onPinChanged(pinned)
    }

    func body(content: Content) -> some View {
        if #available(iOS 18.0, macOS 15.0, *) {
            content
                .onScrollPhaseChange { prevPhase, nextPhase in
                    let active = (nextPhase == .interacting || nextPhase == .decelerating)
                    if obs.userScrolling != active {
                        obs.userScrolling = active
                        onUserScrollStateChanged?(active)
                    }
                    if nextPhase == .interacting && prevPhase != .interacting {
                        onUserScrollStart?()
                    }
                }
                .onScrollGeometryChange(for: HubChatScrollMetrics.self) { geo in
                    let contentH = Double(geo.contentSize.height)
                    let containerH = Double(geo.containerSize.height)
                    let dist = ChatSearchLogic.distanceToBottom(
                        contentSizeHeight: contentH,
                        visibleRectMaxY: Double(geo.visibleRect.maxY),
                        bottomInset: Double(geo.contentInsets.bottom)
                    )
                    let normalizedY = max(0, Double(geo.contentOffset.y + geo.contentInsets.top))
                    obs.contentHeight = contentH
                    obs.normalizedY = normalizedY
                    let heightBucket = Int((contentH / 4.0).rounded())
                    let widthBucket = Int((Double(geo.containerSize.width) / 2.0).rounded())
                    let viewportHeightBucket = Int((containerH / 4.0).rounded())
                    let bottomInsetBucket = Int((Double(geo.contentInsets.bottom) / 4.0).rounded())
                    let offsetBucket = Int((Double(geo.contentOffset.y) / 4.0).rounded())
                    let zone = ChatSearchLogic.scrollZone(distance: dist, viewport: containerH)
                    return HubChatScrollMetrics(
                        isNearBottom: dist <= 96,
                        isCloseToBottom: dist <= 40,
                        isNearTop: normalizedY <= ChatTimelineWindow.nearTopThreshold,
                        isScrollable: containerH > 0 && contentH > containerH + 100,
                        scrollZone: zone,
                        contentHeightBucket: heightBucket,
                        containerWidthBucket: widthBucket,
                        viewportHeightBucket: viewportHeightBucket,
                        bottomInsetBucket: bottomInsetBucket,
                        offsetBucket: offsetBucket,
                        needsBottomSnap: dist > 4
                    )
                } action: { oldVal, newVal in
                    let resized = oldVal.containerWidthBucket != newVal.containerWidthBucket
                    let pureGrowth = ChatSearchLogic.isPureContentGrowth(
                        prevHeightBucket: oldVal.contentHeightBucket,
                        nextHeightBucket: newVal.contentHeightBucket,
                        prevOffsetBucket: oldVal.offsetBucket,
                        nextOffsetBucket: newVal.offsetBucket,
                        userScrolling: obs.userScrolling
                    )
                    let passiveShrink = ChatSearchLogic.isPassiveViewportShrink(
                        prevViewportBucket: oldVal.viewportHeightBucket,
                        nextViewportBucket: newVal.viewportHeightBucket,
                        prevBottomInsetBucket: oldVal.bottomInsetBucket,
                        nextBottomInsetBucket: newVal.bottomInsetBucket,
                        prevOffsetBucket: oldVal.offsetBucket,
                        nextOffsetBucket: newVal.offsetBucket,
                        userScrolling: obs.userScrolling
                    )
                    if pureGrowth || passiveShrink {
                        if newVal.isCloseToBottom {
                            emitPin(true)
                        }
                        if !resized && !obs.userScrolling && newVal.needsBottomSnap {
                            onContentHeightChanged()
                        }
                        return
                    }
                    let heightChanged = oldVal.contentHeightBucket != newVal.contentHeightBucket
                    let settling = isProgrammaticSettling?() == true
                    let suppressLayoutUnpin = ChatSearchLogic.shouldIgnoreNonUserGeometryUnpin(
                        userScrolling: obs.userScrolling,
                        withinSuppressionWindow: settling,
                        heightChanged: heightChanged
                    )
                    let upward = ChatSearchLogic.isUserUpwardScroll(
                        prevHeightBucket: oldVal.contentHeightBucket,
                        nextHeightBucket: newVal.contentHeightBucket,
                        prevViewportBucket: oldVal.viewportHeightBucket,
                        nextViewportBucket: newVal.viewportHeightBucket,
                        prevBottomInsetBucket: oldVal.bottomInsetBucket,
                        nextBottomInsetBucket: newVal.bottomInsetBucket,
                        prevOffsetBucket: oldVal.offsetBucket,
                        nextOffsetBucket: newVal.offsetBucket,
                        resized: resized
                    )
                    if upward {
                        if suppressLayoutUnpin {
                            if !resized && newVal.needsBottomSnap {
                                onContentHeightChanged()
                            }
                            return
                        }
                        onUserScrollStart?()
                        emitPin(false)
                    } else if !newVal.isNearBottom {
                        if !obs.userScrolling && settling {
                            if !resized && newVal.needsBottomSnap {
                                onContentHeightChanged()
                            }
                            return
                        }
                        emitPin(false)
                    } else if newVal.isCloseToBottom && (!obs.userScrolling || newVal.offsetBucket >= oldVal.offsetBucket) {
                        emitPin(true)
                    }
                    if newVal.scrollZone != oldVal.scrollZone || newVal.scrollZone == .far {
                        onScrollZoneChanged?(newVal.scrollZone)
                    }
                    if !resized && newVal.isNearTop && newVal.isScrollable && !newVal.isNearBottom {
                        onNearTop?(obs.contentHeight, obs.normalizedY)
                    }
                    if !resized && !upward && oldVal.contentHeightBucket != newVal.contentHeightBucket && !obs.userScrolling && newVal.needsBottomSnap {
                        onContentHeightChanged()
                    }
                }
        } else {
            content
        }
    }
}

struct HubScrollEdgeCommand: Equatable {
    var seq: Int
    var edge: Edge
    var animated: Bool
}

struct HubScrollPrependAnchor: Equatable {
    var seq: Int
    var prevContentHeight: Double
    var prevNormalizedY: Double
}

@available(iOS 18.0, macOS 15.0, *)
private final class HubScrollGeoBox {
    var targetY: Double = 0
    var distanceToBottom: Double = 0
    var contentHeight: Double = 0
    var hasContainer = false
    var appliedPrependSeq: Int = 0
}

@available(iOS 18.0, macOS 15.0, *)
private struct HubSmoothScrollToBottomModifier: ViewModifier {
    var trigger: Int
    var edgeCommand: HubScrollEdgeCommand?
    var controller: HubChatScrollController?
    var prependAnchor: HubScrollPrependAnchor?
    var reduceMotion: Bool
    @State private var scrollPosition = ScrollPosition(idType: Never.self)
    @State private var geoBox = HubScrollGeoBox()

    private func scrollToEdge(_ edge: Edge, animated: Bool, force: Bool) {
        if !force, controller?.isUserScrolling == true {
            return
        }
        if edge == .bottom,
           geoBox.hasContainer,
           !ChatSearchLogic.shouldEmitBottomScroll(distanceToBottom: geoBox.distanceToBottom, force: force) {
            return
        }
        let perform = {
            if edge == .top {
                scrollPosition.scrollTo(point: .zero)
            } else if geoBox.hasContainer {
                scrollPosition.scrollTo(point: CGPoint(x: 0, y: geoBox.targetY))
            } else {
                scrollPosition.scrollTo(edge: .bottom)
            }
        }
        if !animated || reduceMotion {
            perform()
        } else {
            withAnimation(.smooth(duration: 0.34)) {
                perform()
            }
        }
    }

    private func applyPrependIfReady(contentHeight: Double) {
        guard let anchor = prependAnchor,
              anchor.seq != geoBox.appliedPrependSeq,
              contentHeight > anchor.prevContentHeight + 1.0 else { return }
        geoBox.appliedPrependSeq = anchor.seq
        let restoredY = ChatTimelineWindow.preservedPrependTargetY(
            prevContentHeight: anchor.prevContentHeight,
            newContentHeight: contentHeight,
            prevNormalizedY: anchor.prevNormalizedY
        )
        var t = Transaction()
        t.disablesAnimations = true
        withTransaction(t) {
            scrollPosition.scrollTo(point: CGPoint(x: 0, y: restoredY))
        }
    }

    func body(content: Content) -> some View {
        content
            .scrollPosition($scrollPosition)
            .onScrollGeometryChange(for: Double.self) { geo in
                let contentH = Double(geo.contentSize.height)
                let targetY = ChatSearchLogic.bottomScrollTargetY(
                    contentSizeHeight: contentH,
                    containerHeight: Double(geo.containerSize.height)
                )
                geoBox.targetY = targetY
                geoBox.contentHeight = contentH
                geoBox.distanceToBottom = ChatSearchLogic.distanceToBottom(
                    contentSizeHeight: contentH,
                    visibleRectMaxY: Double(geo.visibleRect.maxY),
                    bottomInset: Double(geo.contentInsets.bottom)
                )
                geoBox.hasContainer = geo.containerSize.height > 0
                return prependAnchor != nil ? (contentH / 2.0).rounded() : 0
            } action: { _, _ in
                applyPrependIfReady(contentHeight: geoBox.contentHeight)
            }
            .onAppear {
                controller?.onScrollEdge = { edge, animated, force in
                    scrollToEdge(edge, animated: animated, force: force)
                }
            }
            .onDisappear {
                controller?.onScrollEdge = nil
            }
            .onChange(of: trigger) { _, next in
                guard next > 0 else { return }
                scrollToEdge(.bottom, animated: true, force: true)
            }
            .onChange(of: edgeCommand) { _, next in
                guard let next else { return }
                scrollToEdge(next.edge, animated: next.animated, force: false)
            }
            .onChange(of: prependAnchor) { _, _ in
                applyPrependIfReady(contentHeight: geoBox.contentHeight)
            }
    }
}

private struct HubLegacySmoothScrollToBottomModifier: ViewModifier {
    var trigger: Int
    var edgeCommand: HubScrollEdgeCommand?
    var controller: HubChatScrollController?
    var reduceMotion: Bool
    var bottomId: String
    var proxy: ScrollViewProxy

    private func scrollToEdge(_ edge: Edge, animated: Bool) {
        let targetId = edge == .top ? "top" : bottomId
        let anchor: UnitPoint = edge == .top ? .top : .bottom
        if !animated || reduceMotion {
            proxy.scrollTo(targetId, anchor: anchor)
        } else {
            withAnimation(.easeOut(duration: 0.28)) {
                proxy.scrollTo(targetId, anchor: anchor)
            }
        }
    }

    func body(content: Content) -> some View {
        content
            .onAppear {
                controller?.onScrollEdge = { edge, animated, _ in
                    scrollToEdge(edge, animated: animated)
                }
            }
            .onDisappear {
                controller?.onScrollEdge = nil
            }
            .onChange(of: trigger) { _, next in
                guard next > 0 else { return }
                scrollToEdge(.bottom, animated: true)
            }
            .onChange(of: edgeCommand) { _, next in
                guard let next else { return }
                scrollToEdge(next.edge, animated: next.animated)
            }
    }
}

extension View {
    func hubChatScrollObserver(
        onPinChanged: @escaping (Bool) -> Void,
        onContentHeightChanged: @escaping () -> Void,
        onScrollZoneChanged: ((ChatSearchLogic.ScrollZone) -> Void)? = nil,
        onUserScrollStart: (() -> Void)? = nil,
        onUserScrollStateChanged: ((Bool) -> Void)? = nil,
        onNearTop: ((Double, Double) -> Void)? = nil,
        isProgrammaticSettling: (() -> Bool)? = nil
    ) -> some View {
        modifier(HubChatScrollObserverModifier(
            onPinChanged: onPinChanged,
            onContentHeightChanged: onContentHeightChanged,
            onScrollZoneChanged: onScrollZoneChanged,
            onUserScrollStart: onUserScrollStart,
            onUserScrollStateChanged: onUserScrollStateChanged,
            onNearTop: onNearTop,
            isProgrammaticSettling: isProgrammaticSettling
        ))
    }

    @ViewBuilder
    func hubSmoothScrollToBottom(
        trigger: Int,
        edgeCommand: HubScrollEdgeCommand? = nil,
        controller: HubChatScrollController? = nil,
        prependAnchor: HubScrollPrependAnchor? = nil,
        reduceMotion: Bool,
        bottomId: String = "bottom",
        fallbackProxy: ScrollViewProxy
    ) -> some View {
        if #available(iOS 18.0, macOS 15.0, *) {
            modifier(HubSmoothScrollToBottomModifier(trigger: trigger, edgeCommand: edgeCommand, controller: controller, prependAnchor: prependAnchor, reduceMotion: reduceMotion))
        } else {
            modifier(HubLegacySmoothScrollToBottomModifier(trigger: trigger, edgeCommand: edgeCommand, controller: controller, reduceMotion: reduceMotion, bottomId: bottomId, proxy: fallbackProxy))
        }
    }

    @ViewBuilder
    func hubSafeAreaBar<Bar: View>(
        edge: VerticalEdge,
        fadeColor: Color? = nil,
        @ViewBuilder content: () -> Bar
    ) -> some View {
        let edgeSet: Edge.Set = edge == .top ? .top : .bottom
        let base = Group {
            if #available(iOS 26.0, macOS 26.0, *) {
                self
                    .scrollEdgeEffectStyle(.soft, for: edgeSet)
                    .safeAreaBar(edge: edge, spacing: 0) {
                        content()
                    }
            } else {
                self.safeAreaInset(edge: edge, spacing: 0) {
                    if let fadeColor {
                        content()
                            .background(
                                LinearGradient(
                                    stops: [
                                        .init(color: fadeColor, location: 0),
                                        .init(color: fadeColor, location: 0.78),
                                        .init(color: fadeColor.opacity(0), location: 1),
                                    ],
                                    startPoint: edge == .top ? .top : .bottom,
                                    endPoint: edge == .top ? .bottom : .top
                                )
                                .ignoresSafeArea(edges: edgeSet)
                            )
                    } else {
                        content()
                    }
                }
            }
        }
        if edge == .bottom {
            base.hubIgnoreUndockedKeyboard()
        } else {
            base
        }
    }

    @ViewBuilder
    func hubFloatingComposerBar<Bar: View>(
        fadeColor: Color,
        @ViewBuilder content: () -> Bar
    ) -> some View {
        #if os(iOS)
        Group {
            if #available(iOS 26.0, *) {
                self
                    .scrollEdgeEffectStyle(.soft, for: .bottom)
                    .safeAreaBar(edge: .bottom, spacing: 0) {
                        content()
                    }
            } else {
                self.safeAreaInset(edge: .bottom, spacing: 0) {
                    content()
                        .background(
                            LinearGradient(
                                stops: [
                                    .init(color: fadeColor.opacity(0), location: 0),
                                    .init(color: fadeColor.opacity(0.65), location: 0.36),
                                    .init(color: fadeColor, location: 0.72),
                                    .init(color: fadeColor, location: 1),
                                ],
                                startPoint: .top,
                                endPoint: .bottom
                            )
                            .ignoresSafeArea(edges: .bottom)
                            .allowsHitTesting(false)
                        )
                }
            }
        }
        .hubIgnoreUndockedKeyboard()
        #else
        self.safeAreaInset(edge: .bottom, spacing: 0) {
            content()
                .background(
                    LinearGradient(
                        stops: [
                            .init(color: fadeColor.opacity(0), location: 0),
                            .init(color: fadeColor.opacity(0.45), location: 0.22),
                            .init(color: fadeColor.opacity(0.90), location: 0.50),
                            .init(color: fadeColor, location: 0.72),
                            .init(color: fadeColor, location: 1),
                        ],
                        startPoint: .top,
                        endPoint: .bottom
                    )
                    .ignoresSafeArea(edges: .bottom)
                    .allowsHitTesting(false)
                )
        }
        #endif
    }
}

struct BotTagBadge: View {
    @Environment(\.palette) private var p
    var tag: String
    var onSelected: Bool = false

    private var clean: String {
        tag.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    var body: some View {
        if !clean.isEmpty {
            Text(clean)
                .font(AppFont.font(.caption, weight: .medium))
                .foregroundStyle(p.text2)
                .lineLimit(1)
                .truncationMode(.tail)
                .padding(.horizontal, 6)
                .padding(.vertical, 2)
                .background(onSelected ? p.card : p.s1, in: Capsule())
                .frame(maxWidth: 112, alignment: .leading)
                .fixedSize(horizontal: true, vertical: false)
        }
    }
}

func clampBotTagInput(_ raw: String) -> String {
    let single = raw.replacingOccurrences(of: "[\\r\\n\\t]+", with: " ", options: .regularExpression)
    if single.count <= 16 { return single }
    return String(single.prefix(16))
}

struct HubSearchBar: View {
    @Environment(\.palette) private var p
    @Binding var text: String
    var placeholder: String
    var identifier: String? = nil
    var floatingGlass: Bool = false
    var height: CGFloat = platformSearchBarHeight
    var focusOnGlobalShortcut: Bool = false
    var focusTrigger: Int = 0
    var onSubmit: (() -> Void)? = nil
    var onEscape: (() -> Void)? = nil
    @FocusState private var isFocused: Bool

    var body: some View {
        let field = HStack(spacing: 6) {
            Image(systemName: "magnifyingglass")
                .font(AppFont.font(.secondary))
                .foregroundStyle(.secondary)
            TextField(placeholder, text: $text)
                .textFieldStyle(.plain)
                .font(AppFont.font(.secondary))
                .autocorrectionDisabled()
                .noAutocap()
                .focused($isFocused)
                .onSubmit {
                    onSubmit?()
                }
                .onKeyPress(.escape) {
                    if let onEscape {
                        onEscape()
                        return .handled
                    }
                    if !text.isEmpty {
                        text = ""
                        return .handled
                    }
                    isFocused = false
                    return .handled
                }
                .accessibilityIdentifier(identifier ?? "")
            if !text.isEmpty {
                Button {
                    text = ""
                    isFocused = true
                } label: {
                    Image(systemName: "xmark.circle.fill")
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(.secondary)
                        .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                        .contentShape(Circle())
                }
                .buttonStyle(.plain)
                .padding(.horizontal, platformIsTouch ? -10 : -4)
                .padding(.vertical, platformIsTouch ? -6 : -4)
                .help(L.t("clear"))
                .accessibilityLabel(L.t("clear"))
                .transition(.opacity.combined(with: .scale(scale: 0.85)))
            }
        }
        .animation(.easeOut(duration: 0.12), value: text.isEmpty)
        .padding(.horizontal, 10)
        .padding(.vertical, 4)
        .frame(minHeight: max(height, platformSearchBarHeight))
        .onReceive(NotificationCenter.default.publisher(for: .hubFocusSearch)) { _ in
            if focusOnGlobalShortcut {
                isFocused = true
            }
        }
        .onChange(of: focusTrigger, initial: true) { _, seq in
            if seq > 0 {
                DispatchQueue.main.async {
                    isFocused = true
                }
            }
        }

        if floatingGlass {
            if #available(iOS 26.0, macOS 26.0, *) {
                field.glassEffect(.regular.interactive(), in: Capsule())
            } else {
                field.background(p.s1, in: Capsule())
            }
        } else {
            field.background(p.s1, in: Capsule())
        }
    }
}

/// 跨平台列表行按钮样式：提供统一圆角、宽屏选中胶囊与悬停/按压反馈。
struct HubListRowButtonStyle: ButtonStyle {
    @Environment(\.palette) private var p
    var selected: Bool = false
    var cornerRadius: CGFloat = 12
    var fullWidth: Bool = true
    @State private var hovering = false

    func makeBody(configuration: Configuration) -> some View {
        let fill: Color = if selected {
            Color.primary.opacity(p.dark ? 0.14 : 0.08)
        } else if configuration.isPressed {
            Color.primary.opacity(p.dark ? 0.12 : 0.07)
        } else if hovering {
            Color.primary.opacity(p.dark ? 0.06 : 0.04)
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
            .animation(.easeOut(duration: 0.12), value: hovering)
            .animation(.easeOut(duration: 0.10), value: configuration.isPressed)
            .onHover { hovering = $0 }
    }
}

/// 跨平台高对比度主操作胶囊按钮（深色白底黑字 / 浅色黑底白字）。
/// 按钮加载态：保留原按钮与标题占位，仅隐藏标题并原位叠加转圈。
/// 禁止把按钮整体替换为裸 `ProgressView`，否则胶囊 / 工具栏项会塌陷变形、宽度跳动。
struct HubLoadingLabel<Label: View>: View {
    var loading: Bool
    @ViewBuilder var label: () -> Label

    var body: some View {
        label()
            .opacity(loading ? 0 : 1)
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
    var disabled: Bool = false
    var activeForeground: Color? = nil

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
    func hubProminentForeground(disabled: Bool = false, activeForeground: Color? = nil) -> some View {
        modifier(HubProminentForegroundModifier(disabled: disabled, activeForeground: activeForeground))
    }
}
