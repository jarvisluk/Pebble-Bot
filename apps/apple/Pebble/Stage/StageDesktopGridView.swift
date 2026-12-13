import SwiftUI

struct StageDesktopGridView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact
    @Environment(\.hubWindowVisible) private var windowVisible

    var isActive: Bool
    var inWideStage: Bool
    var onOpenScreen: (String, String, String?) -> Void

    @State private var screens: [GridScreenItem] = []
    @State private var splitMode = false
    @AppStorage("pebble.grid.hideSelf") private var hideSelfScreens = true
    @State private var waking: Set<String> = []
    @State private var client = DesktopGridClient()
    @ScaledMetric(relativeTo: .caption) private var dotSize: CGFloat = 6
    @State private var selectionFeedback = 0

    private struct GridScreenItem: Identifiable, Hashable {
        var id: String
        var canonicalId: String
        var name: String
        var online: Bool
        var selfControl: Bool
        var powerState: String?
        var owner: String?
    }

    private var hasSelfScreens: Bool {
        screens.contains(where: \.selfControl)
    }

    private var hasNonSelfScreens: Bool {
        screens.contains(where: { !$0.selfControl })
    }

    private var filteringSelf: Bool {
        hideSelfScreens && hasSelfScreens && hasNonSelfScreens
    }

    private var visibleScreens: [GridScreenItem] {
        let base = filteringSelf ? screens.filter { !$0.selfControl } : screens
        if !compact && splitMode {
            return Array(base.prefix(2))
        }
        return base
    }

    private var columns: [GridItem] {
        if compact {
            return [GridItem(.flexible(), spacing: 10)]
        }
        return [
            GridItem(.flexible(), spacing: 10),
            GridItem(.flexible(), spacing: 10),
        ]
    }

    var body: some View {
        let pageBg = inWideStage ? p.card : p.page
        let showSelfToggle = hasSelfScreens && hasNonSelfScreens
        let showLayoutPicker = !compact && (filteringSelf ? screens.filter { !$0.selfControl }.count : screens.count) > 2
        let baseGrid = Group {
            if visibleScreens.isEmpty {
                ContentUnavailableView(hub.t("stageScreenEmpty"), systemImage: "rectangle.on.rectangle.slash")
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ScrollView {
                    LazyVGrid(columns: columns, spacing: 10) {
                        ForEach(visibleScreens) { sc in
                            screenTile(sc)
                        }
                    }
                    .padding(12)
                }
                .refreshable {
                    await refreshDirectory()
                    reconnectStream()
                }
            }
        }
        Group {
            if showSelfToggle || showLayoutPicker {
                baseGrid.hubSafeAreaBar(edge: .top, fadeColor: pageBg) {
                    ViewThatFits(in: .horizontal) {
                        HStack(spacing: 8) {
                            Spacer()
                            gridTopBarControls(showSelfToggle: showSelfToggle, showLayoutPicker: showLayoutPicker)
                        }
                        VStack(alignment: .trailing, spacing: 8) {
                            gridTopBarControls(showSelfToggle: showSelfToggle, showLayoutPicker: showLayoutPicker)
                        }
                    }
                    .padding(.horizontal, 12)
                    .padding(.vertical, 8)
                }
            } else {
                baseGrid
            }
        }
        .background(pageBg)
        .sensoryFeedback(.selection, trigger: selectionFeedback)
        .task(id: "\(isActive)-\(windowVisible)") {
            guard isActive, windowVisible else {
                client.disconnect()
                return
            }
            await refreshDirectory()
            reconnectStream()
        }
        .onChange(of: splitMode) { _, _ in
            guard isActive, windowVisible else { return }
            reconnectStream()
        }
        .onChange(of: hideSelfScreens) { _, _ in
            guard isActive, windowVisible else { return }
            reconnectStream()
        }
        .onDisappear {
            client.disconnect()
        }
    }

    @ViewBuilder
    private func gridTopBarControls(showSelfToggle: Bool, showLayoutPicker: Bool) -> some View {
        if showSelfToggle {
            if filteringSelf {
                Text(hub.t("stageGridSelfHiddenPill"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
            }
            Button(filteringSelf ? hub.t("stageGridShowSelf") : hub.t("stageGridHideSelf")) {
                selectionFeedback += 1
                hideSelfScreens.toggle()
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
        }
        if showLayoutPicker {
            HubSegmentedPicker(
                selection: $splitMode,
                options: [
                    (value: false, label: hub.t("stageGridLayout")),
                    (value: true, label: hub.t("stageSplitLayout")),
                ]
            )
            .frame(minWidth: 140, idealWidth: 190, maxWidth: 240)
        }
    }

    @ViewBuilder
    private func screenTile(_ sc: GridScreenItem) -> some View {
        let takeover = hub.takeovers.first { $0.target == sc.id || $0.target == sc.canonicalId }
        let liveSt = client.states[sc.id] ?? (sc.online ? "connecting" : "offline")
        let isAsleep = liveSt == "frozen" || liveSt == "stopped" || sc.powerState == "frozen" || sc.powerState == "stopped"
        let isOffline = !sc.online || liveSt == "offline"
        let isPermDenied = liveSt == "permission_denied"
        let isAi = sc.owner == "ai"
        let statusTag: String = {
            if takeover != nil { return hub.t("stageTakeoverAction") }
            if isPermDenied { return hub.t("stageScreenPermDenied") }
            if isAsleep { return hub.t("stageScreenFrozen") }
            if isOffline { return hub.t("stageScreenOffline") }
            return ""
        }()

        ZStack {
            Button {
                onOpenScreen(sc.id, sc.name, takeover?.botId)
            } label: {
                ZStack(alignment: .bottom) {
                    p.stage

                    if let img = client.images[sc.id] {
                        Image(platform: img)
                            .resizable()
                            .aspectRatio(contentMode: .fit)
                            .frame(maxWidth: .infinity, maxHeight: .infinity)
                    }

                    if !isAsleep && (isOffline || isPermDenied) {
                        Text(isPermDenied ? hub.t("stageScreenPermDenied") : hub.t("stageScreenOffline"))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.stageMute)
                            .multilineTextAlignment(.center)
                            .padding(12)
                            .frame(maxWidth: .infinity, maxHeight: .infinity)
                    } else if !isAsleep && client.images[sc.id] == nil {
                        VStack(spacing: 6) {
                            ProgressView()
                                .controlSize(platformProgressControlSize)
                                .tint(p.stageText)
                            Text(hub.t("deskStateConnecting"))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.stageMute)
                        }
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                    }

                    LinearGradient(
                        colors: [Color.clear, Color.black.opacity(0.5)],
                        startPoint: .top,
                        endPoint: .bottom
                    )
                    .frame(minHeight: 56)
                    .allowsHitTesting(false)

                    HStack(spacing: 8) {
                        HStack(spacing: 6) {
                            let dot = min(dotSize, 10)
                            if takeover != nil {
                                Circle().fill(p.danger).frame(width: dot, height: dot).accessibilityHidden(true)
                            } else if isAi {
                                Circle().fill(p.busy).frame(width: dot, height: dot).accessibilityHidden(true)
                            }
                            Text(sc.name)
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.stageText)
                                .lineLimit(1)
                            if sc.selfControl {
                                Text(hub.t("deskSelfControlTag"))
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.stageMute)
                                    .lineLimit(1)
                            }
                        }
                        .padding(.horizontal, 10)
                        .padding(.vertical, 5)
                        .background(p.stagePill.opacity(0.84), in: Capsule())

                        Spacer(minLength: 4)

                        if takeover != nil {
                            Text(hub.t("stageTakeoverAction"))
                                .font(AppFont.font(.caption, weight: .semibold))
                                .foregroundStyle(p.stage)
                                .lineLimit(1)
                                .fixedSize(horizontal: true, vertical: false)
                                .padding(.horizontal, 10)
                                .padding(.vertical, 5)
                                .background(p.stageText, in: Capsule())
                        }
                    }
                    .padding(10)
                }
                .aspectRatio(16 / 9, contentMode: .fit)
                .clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
                .contentShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
            }
            .buttonStyle(PressStyle())
            .accessibilityLabel(statusTag.isEmpty ? sc.name : "\(sc.name), \(statusTag)")

            if isAsleep {
                VStack(spacing: 8) {
                    Text(hub.t("stageScreenFrozen"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.stageMute)
                        .multilineTextAlignment(.center)
                    Button {
                        selectionFeedback += 1
                        Task { await wakeScreen(sc.id) }
                    } label: {
                        HubLoadingLabel(loading: waking.contains(sc.id)) {
                            Text(hub.t("stageScreenWake"))
                                .lineLimit(1)
                        }
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.stageText)
                    .foregroundStyle(p.stage)
                    .controlSize(platformControlSize)
                    .disabled(waking.contains(sc.id))
                }
                .padding(12)
            }
        }
    }

    private func refreshDirectory() async {
        guard let dir = try? await hub.fetchDesktopDirectory() else { return }
        var next: [GridScreenItem] = []
        var seen = Set<String>()
        if let machines = dir.machines, !machines.isEmpty {
            for m in machines {
                let tid = m.id
                if !seen.insert(tid).inserted { continue }
                next.append(GridScreenItem(
                    id: tid,
                    canonicalId: m.canonicalId ?? m.machineId,
                    name: m.displayName,
                    online: m.online ?? true,
                    selfControl: m.selfControl ?? hub.isSelfControlDesktopTarget(tid),
                    powerState: m.powerState,
                    owner: m.screen?.owner
                ))
                for vs in m.virtualScreens ?? [] {
                    if !seen.insert(vs.id).inserted { continue }
                    next.append(GridScreenItem(
                        id: vs.id,
                        canonicalId: vs.canonicalId ?? vs.id,
                        name: (vs.name ?? "").isEmpty ? vs.id : vs.name!,
                        online: m.online ?? true,
                        selfControl: false,
                        powerState: vs.powerState,
                        owner: vs.screen?.owner
                    ))
                }
            }
        } else {
            for t in dir.targets ?? [] {
                if !seen.insert(t.id).inserted { continue }
                next.append(GridScreenItem(
                    id: t.id,
                    canonicalId: t.id,
                    name: t.name ?? t.id,
                    online: true,
                    selfControl: t.selfControl ?? hub.isSelfControlDesktopTarget(t.id),
                    powerState: t.powerState,
                    owner: t.screen?.owner
                ))
            }
        }
        screens = next
    }

    private func reconnectStream() {
        let ids = visibleScreens.map(\.id)
        guard !ids.isEmpty, let req = hub.makeDesktopGridWSRequest() else {
            client.disconnect()
            return
        }
        let maxDim = compact ? 480 : 640
        client.connect(request: req, targets: ids, maxDim: maxDim, maxFps: 2.0)
    }

    private func wakeScreen(_ target: String) async {
        waking.insert(target)
        defer { waking.remove(target) }
        try? await hub.wakeDesktopTarget(target)
        await refreshDirectory()
    }
}
