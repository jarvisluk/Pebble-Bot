import SwiftUI

struct SettingsIntranetSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p

    var peers: [MeshPeerItem]
    @Binding var saved: String
    @Binding var error: String

    @State private var allowPeerAccess = true
    @State private var services: [IntranetServiceItem] = []
    @State private var forwards: [IntranetForwardView] = []
    @State private var hiddenPorts: [Int] = []
    @State private var selfHostId = ""
    @State private var selfDeviceName = ""
    @State private var loading = false
    @State private var busyId = ""

    @State private var showAddSheet = false
    @State private var draftTarget = ""
    @State private var draftRemotePort = ""
    @State private var draftLocalPort = ""
    @State private var draftName = ""
    @State private var draftErr = ""
    @State private var savingDraft = false

    private var canManageLocalForwards: Bool {
        platformCanHostLocalDesktop && hub.effectiveClientSameHost == true
    }

    private struct RemoteDeviceChoice: Identifiable, Hashable {
        var target: String
        var name: String
        var id: String { target }
    }

    private var remoteDeviceChoices: [RemoteDeviceChoice] {
        var out: [RemoteDeviceChoice] = []
        var seen: Set<String> = []
        func add(_ target: String, _ name: String) {
            let t = target.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !t.isEmpty, seen.insert(t).inserted else { return }
            let n = name.trimmingCharacters(in: .whitespacesAndNewlines)
            out.append(RemoteDeviceChoice(target: t, name: n.isEmpty ? t : n))
        }
        for peer in peers where !peer.isSelf && peer.scheduleMode != "client_only" {
            let norm = hub.normalizeDeviceTargetForIntranet(peer.desktopTarget ?? peer.id)
            if !norm.isEmpty {
                add(norm, peer.name)
            }
        }
        for svc in services where svc.isSelf != true {
            add(svc.target, svc.deviceName)
        }
        return out
    }

    var body: some View {
        if hub.isConnected {
            Section {
                if hub.effectiveClientSameHost == true || hub.managedMode {
                    Toggle(
                        hub.t("intranetAllowPeerAccess"),
                        isOn: Binding(
                            get: { allowPeerAccess },
                            set: { next in
                                allowPeerAccess = next
                                Task { await saveAllowPeerAccess(next) }
                            }
                        )
                    )
                    .tint(p.sageInk)
                    .controlSize(platformSwitchControlSize)
                    .disabled(busyId == "policy")
                }

                if services.isEmpty {
                    Text(hub.t("intranetNoServices"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.mute)
                } else {
                    ForEach(services) { svc in
                        serviceRow(svc)
                    }
                }

                if !hiddenPorts.isEmpty {
                    FlowLayout(spacing: 6) {
                        ForEach(hiddenPorts, id: \.self) { port in
                            Button(":\(port) ×") {
                                Task {
                                    _ = try? await hub.setIntranetPortHidden(port: port, hidden: false)
                                    await reload(force: true)
                                }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                        }
                    }
                }
            } header: {
                HStack {
                    Text(hub.t("stageOnlineWebServices"))
                    Spacer()
                    if loading {
                        ProgressView().controlSize(platformInlineProgressControlSize)
                    }
                    Button {
                        Task { await reload(force: true) }
                    } label: {
                        Image(systemName: "arrow.clockwise")
                            .font(AppFont.font(.caption))
                            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .foregroundStyle(p.mute)
                    .accessibilityLabel(hub.t("refresh"))
                    .help(hub.t("refresh"))
                }
            }

            if canManageLocalForwards {
                Section {
                    ForEach(forwards) { fwd in
                        forwardRow(fwd)
                    }

                    Button {
                        openAddForwardSheet()
                    } label: {
                        Label(hub.t("intranetForwardAdd"), systemImage: "plus")
                    }
                    .disabled(remoteDeviceChoices.isEmpty)
                } header: {
                    Text(hub.t("intranetForwardsTitle"))
                } footer: {
                    Text(hub.t("intranetForwardsDesc"))
                }
                .sheet(isPresented: $showAddSheet) {
                    addForwardSheet
                        .hubSheetFrame(width: 460, height: 380)
                }
            }
        }
        Color.clear
            .frame(width: 0, height: 0)
            .listRowBackground(Color.clear)
            .listRowInsets(EdgeInsets())
            .accessibilityHidden(true)
            .task(id: "\(hub.isConnected)|\(hub.baseURL)|\(hub.authToken)") {
                await reload(force: false)
            }
    }

    private func serviceRow(_ svc: IntranetServiceItem) -> some View {
        let titleText = (svc.title?.isEmpty == false)
            ? svc.title!
            : ((svc.process?.isEmpty == false) ? svc.process! : "localhost:\(svc.port)")
        return HStack(spacing: 10) {
            VStack(alignment: .leading, spacing: 2) {
                Text(titleText)
                    .font(AppFont.font(.body, weight: .medium))
                    .foregroundStyle(p.text)
                    .lineLimit(1)
                Text("\(svc.deviceName) · :\(svc.port)")
                    .font(AppFont.font(.caption, design: .monospaced))
                    .foregroundStyle(p.mute)
                    .lineLimit(1)
            }
            Spacer(minLength: 8)

            Button(hub.t("stageOpenAction")) {
                openInStageBrowser(svc)
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)

            if canManageLocalForwards && svc.isSelf != true {
                Button(hub.t("stageBrowserSetupForward")) {
                    draftTarget = svc.target
                    draftRemotePort = "\(svc.port)"
                    draftLocalPort = "\(svc.port)"
                    draftName = svc.title ?? ""
                    draftErr = ""
                    showAddSheet = true
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
            }
        }
    }

    private func forwardRow(_ fwd: IntranetForwardView) -> some View {
        let devLabel = (fwd.deviceName?.isEmpty == false) ? fwd.deviceName! : fwd.target
        let statusVisual = forwardStatusVisual(fwd)
        let httpPrefix = "http" + "://"
        let localURL = URL(string: fwd.localUrl ?? "\(httpPrefix)127.0.0.1:\(fwd.localPort)/")

        return VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 8) {
                VStack(alignment: .leading, spacing: 2) {
                    if let n = fwd.name, !n.isEmpty {
                        Text(n)
                            .font(AppFont.font(.body, weight: .semibold))
                            .foregroundStyle(p.text)
                            .lineLimit(1)
                    }
                    Text("\(devLabel):\(fwd.remotePort) → 127.0.0.1:\(fwd.localPort)")
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.text2)
                        .lineLimit(1)
                }
                Spacer(minLength: 8)

                Toggle(
                    "",
                    isOn: Binding(
                        get: { fwd.enabled },
                        set: { next in
                            Task { await toggleForward(fwd, enabled: next) }
                        }
                    )
                )
                .labelsHidden()
                .toggleStyle(.switch)
                .tint(p.sageInk)
                .controlSize(platformSwitchControlSize)
                .disabled(busyId == fwd.id)
                .accessibilityLabel("\(devLabel) :\(fwd.localPort)")
            }

            HStack(spacing: 10) {
                StatusIndicator(text: statusVisual.text, color: statusVisual.color)
                Spacer(minLength: 8)

                if fwd.status == "listening", let localURL {
                    Button(hub.t("stageBrowserOpenExternal")) {
                        openExternalURL(localURL)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                }

                Button(hub.t("delete"), role: .destructive) {
                    Task { await removeForward(fwd.id) }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(busyId == fwd.id)
            }
        }
        .padding(.vertical, 2)
    }

    private func forwardStatusVisual(_ fwd: IntranetForwardView) -> (text: String, color: Color) {
        switch fwd.status {
        case "listening":
            return (hub.t("intranetForwardStatusListening"), p.sageInk)
        case "port_in_use":
            return (hub.t("intranetForwardStatusPortInUse", ["port": "\(fwd.localPort)"]), p.danger)
        case "disabled":
            return (hub.t("intranetForwardStatusDisabled"), p.mute)
        default:
            let msg = (fwd.error?.isEmpty == false) ? fwd.error! : hub.t("intranetForwardStatusError")
            return (msg, p.danger)
        }
    }

    private var addForwardSheet: some View {
        let validPorts = (Int(draftRemotePort) ?? 0) > 0 && (Int(draftLocalPort) ?? 0) > 0 && !draftTarget.isEmpty
        return HubSheetScaffold(
            title: hub.t("intranetForwardAdd"),
            onClose: { showAddSheet = false },
            actionTitle: hub.t("save"),
            actionDisabled: !validPorts,
            loading: savingDraft,
            onAction: { Task { await saveNewForward() } }
        ) {
            Form {
                Section {
                    Picker(hub.t("intranetForwardRemoteDevice"), selection: $draftTarget) {
                        ForEach(remoteDeviceChoices) { choice in
                            Text(choice.name).tag(choice.target)
                        }
                    }
                    LabeledContent(hub.t("intranetForwardRemotePort")) {
                        TextField(hub.t("stagePortInputPh"), text: $draftRemotePort)
                            .monoInput()
                            .multilineTextAlignment(.trailing)
                            .onChange(of: draftRemotePort) { oldVal, nextVal in
                                if draftLocalPort.isEmpty || draftLocalPort == oldVal {
                                    draftLocalPort = nextVal
                                }
                            }
                    }
                    LabeledContent(hub.t("intranetForwardLocalPort")) {
                        TextField(hub.t("stagePortInputPh"), text: $draftLocalPort)
                            .monoInput()
                            .multilineTextAlignment(.trailing)
                    }
                    TextField(hub.t("intranetForwardNamePh"), text: $draftName)
                } footer: {
                    if !draftErr.isEmpty {
                        Text(draftErr).foregroundStyle(p.danger)
                    }
                }
            }
            .hubForm()
        }
    }

    private func openInStageBrowser(_ svc: IntranetServiceItem) {
        let targetBotId = router.selected ?? hub.bots.first?.id ?? ""
        guard !targetBotId.isEmpty else { return }
        let tab = StageStateOps.browserTab(
            target: svc.target,
            port: svc.port,
            deviceName: svc.deviceName,
            title: svc.title,
            path: "/",
            botId: targetBotId,
            defaultTitle: hub.t("stageBrowserTab")
        )
        router.leaveSettings()
        router.openStage(botId: targetBotId, tab: tab, replaceNew: false)
    }

    private func openAddForwardSheet() {
        draftTarget = remoteDeviceChoices.first?.target ?? ""
        draftRemotePort = ""
        draftLocalPort = ""
        draftName = ""
        draftErr = ""
        showAddSheet = true
    }

    private func reload(force: Bool) async {
        guard hub.isConnected else { return }
        loading = true
        defer { loading = false }
        if let res = try? await hub.fetchIntranetServices(force: force) {
            allowPeerAccess = res.allowPeerAccess ?? hub.settings?.intranet?.allowPeerAccess ?? true
            services = res.services ?? []
            forwards = res.forwards ?? []
            hiddenPorts = res.hiddenPorts ?? []
            selfHostId = res.selfHostId ?? ""
            selfDeviceName = res.selfDeviceName ?? ""
        }
    }

    private func saveAllowPeerAccess(_ next: Bool) async {
        busyId = "policy"
        error = ""
        defer { busyId = "" }
        do {
            _ = try await hub.updateIntranetAllowPeerAccess(next)
            saved = hub.t("settingsSaved")
            await reload(force: false)
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
        }
    }

    private func toggleForward(_ fwd: IntranetForwardView, enabled: Bool) async {
        busyId = fwd.id
        error = ""
        defer { busyId = "" }
        do {
            let res = try await hub.upsertIntranetForward(
                id: fwd.id,
                name: fwd.name,
                target: fwd.target,
                remotePort: fwd.remotePort,
                localPort: fwd.localPort,
                enabled: enabled
            )
            forwards = res.forwards ?? []
            saved = hub.t("intranetForwardSaved")
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
        }
    }

    private func removeForward(_ id: String) async {
        busyId = id
        error = ""
        defer { busyId = "" }
        do {
            forwards = try await hub.deleteIntranetForward(id: id)
            saved = hub.t("intranetForwardDeleted")
        } catch {
            self.error = errText(error, hub.t("opFailed"))
        }
    }

    private func saveNewForward() async {
        guard let rp = Int(draftRemotePort), (1...65535).contains(rp),
              let lp = Int(draftLocalPort), (1...65535).contains(lp),
              !draftTarget.isEmpty else {
            return
        }
        savingDraft = true
        draftErr = ""
        defer { savingDraft = false }
        do {
            let res = try await hub.upsertIntranetForward(
                name: draftName.trimmingCharacters(in: .whitespacesAndNewlines),
                target: draftTarget,
                remotePort: rp,
                localPort: lp,
                enabled: true
            )
            forwards = res.forwards ?? []
            if res.forward?.status == "port_in_use" {
                draftErr = hub.t("intranetForwardStatusPortInUse", ["port": "\(lp)"])
                return
            }
            if res.forward?.status == "error" {
                draftErr = res.forward?.error ?? hub.t("intranetForwardStatusError")
                return
            }
            showAddSheet = false
            saved = hub.t("intranetForwardSaved")
        } catch {
            draftErr = errText(error, hub.t("saveFailed"))
        }
    }
}
