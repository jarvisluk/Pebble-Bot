import SwiftUI

struct StageBrowserView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var tab: StageTab
    var isActive: Bool
    var onSwitchService: (String, Int, String?, String?, String) -> Void

    @State private var controller = IntranetBrowserController()
    @State private var sessionState: IntranetCreateSessionResponse?
    @State private var services: [IntranetServiceItem] = []
    @State private var forwards: [IntranetForwardView] = []
    @State private var loading = true
    @State private var errCode = ""
    @State private var pathInput = "/"
    @State private var activePath = "/"
    @State private var proxyEndpoint: IntranetLoopbackProxy.EndpointHandle?

    @State private var showForwardSheet = false
    @State private var forwardLocalPort = ""
    @State private var forwardName = ""
    @State private var forwardSaving = false
    @State private var forwardErr = ""

    private var parsedPortAndPath: (port: Int, path: String) {
        StageStateOps.parseBrowserPortAndPath(tab)
    }

    private var port: Int { parsedPortAndPath.port }
    private var target: String {
        let t = (tab.target ?? "local").trimmingCharacters(in: .whitespacesAndNewlines)
        return t.isEmpty ? "local" : t
    }

    private var deviceName: String {
        if let dn = sessionState?.deviceName, !dn.isEmpty { return dn }
        if let svc = services.first(where: { $0.target == target }), !svc.deviceName.isEmpty {
            return svc.deviceName
        }
        if target == "local" { return hub.t("localDesktopName") }
        return target.hasPrefix("host:") ? String(target.dropFirst(5)) : target
    }

    private var isSelf: Bool {
        sessionState?.isSelf ?? (target == "local")
    }

    private var reachable: Bool {
        sessionState?.reachable == true && resolvedLoadURL != nil
    }

    private var activeForward: IntranetForwardView? {
        let normTarget = sessionState?.target ?? target
        return forwards.first { fwd in
            fwd.enabled
                && fwd.status == "listening"
                && fwd.remotePort == port
                && (fwd.target == normTarget || fwd.target == target)
        }
    }

    private var suggestedAlternatives: [IntranetSuggestedPort] {
        (sessionState?.suggestedPorts ?? []).filter { $0.port > 0 && $0.port != port }
    }

    private var resolvedLoadURL: String? {
        guard sessionState?.reachable == true else { return nil }
        let cleanPath = StageStateOps.normalizeBrowserPath(activePath)
        if hub.effectiveClientSameHost == true, let baseSessionUrl = sessionState?.session.url {
            return Self.replaceProxyURLPath(baseSessionUrl, nextPath: cleanPath)
        }
        if let ep = proxyEndpoint {
            return ep.urlString(path: cleanPath)
        }
        if let baseSessionUrl = sessionState?.session.url {
            return Self.replaceProxyURLPath(baseSessionUrl, nextPath: cleanPath)
        }
        return nil
    }

    private var externalBrowserURL: URL? {
        let cleanPath = StageStateOps.normalizeBrowserPath(controller.currentPath.isEmpty ? activePath : controller.currentPath)
        let scheme = "http" + "://"
        if hub.effectiveClientSameHost == true {
            if isSelf && port > 0 {
                return URL(string: "\(scheme)localhost:\(port)\(cleanPath)")
            }
            if let lp = activeForward?.localPort, lp > 0 {
                return URL(string: "\(scheme)127.0.0.1:\(lp)\(cleanPath)")
            }
            if let baseSessionUrl = sessionState?.session.url {
                return URL(string: Self.replaceProxyURLPath(baseSessionUrl, nextPath: cleanPath))
            }
        }
        return nil
    }

    private static func replaceProxyURLPath(_ baseProxyUrl: String, nextPath: String) -> String {
        let cleanPath = StageStateOps.normalizeBrowserPath(nextPath)
        guard let base = URL(string: baseProxyUrl),
              let baseComps = URLComponents(url: base, resolvingAgainstBaseURL: false) else {
            return baseProxyUrl
        }
        let ticket = baseComps.queryItems?.first(where: { $0.name == "__pebble_ticket" })?.value
        var originComps = URLComponents()
        originComps.scheme = baseComps.scheme
        originComps.host = baseComps.host
        originComps.port = baseComps.port
        guard let origin = originComps.url,
              let merged = URL(string: cleanPath, relativeTo: origin)?.absoluteURL,
              var outComps = URLComponents(url: merged, resolvingAgainstBaseURL: false) else {
            return baseProxyUrl
        }
        if let ticket, !ticket.isEmpty {
            var q = outComps.queryItems ?? []
            if !q.contains(where: { $0.name == "__pebble_ticket" }) {
                q.append(URLQueryItem(name: "__pebble_ticket", value: ticket))
            }
            outComps.queryItems = q
        }
        return outComps.url?.absoluteString ?? baseProxyUrl
    }

    var body: some View {
        VStack(spacing: 0) {
            toolbarRow
            Rectangle().fill(p.s2).frame(height: 0.5)

            ZStack {
                IntranetBrowserSurfaceView(controller: controller, isActive: isActive && reachable)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .opacity(reachable ? 1 : 0)
                    .allowsHitTesting(reachable)

                if !reachable {
                    waitingOrDisabledState
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .background(p.card)
                }
            }
        }
        .background(p.page)
        .hubIgnoreUndockedKeyboard()
        .sheet(isPresented: $showForwardSheet) {
            forwardSetupSheet
                .hubSheetFrame(width: 440, height: 340)
        }
        .onAppear {
            let initial = parsedPortAndPath.path
            pathInput = initial
            activePath = initial
            controller.setActive(isActive)
            Task {
                await ensureSession(silent: false)
                await loadDiscovery(force: false)
            }
        }
        .onChange(of: "\(target):\(port):\(tab.url ?? "")") { _, _ in
            let next = parsedPortAndPath.path
            pathInput = next
            activePath = next
            Task {
                await ensureSession(silent: false)
                await loadDiscovery(force: false)
            }
        }
        .onChange(of: controller.currentPath) { _, nextPath in
            if !nextPath.isEmpty && nextPath != pathInput {
                pathInput = nextPath
            }
        }
        .onChange(of: isActive) { _, nowActive in
            controller.setActive(nowActive)
            if !nowActive {
                controller.blur()
                hubDismissKeyboard()
            }
        }
        .task(id: "poll|\(isActive)|\(reachable)|\(errCode)|\(target)|\(port)") {
            guard isActive, !reachable else { return }
            guard errCode != "intranet_disabled" && errCode != "port_blocked" else { return }
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(2500))
                if Task.isCancelled { break }
                await ensureSession(silent: true)
            }
        }
        .onDisappear {
            controller.setActive(false)
            controller.blur()
        }
    }

    private var toolbarRow: some View {
        HStack(spacing: 6) {
            Button {
                controller.goBack()
            } label: {
                Image(systemName: "chevron.backward")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .foregroundStyle(controller.canGoBack ? p.text : p.mute.opacity(0.45))
            .disabled(!controller.canGoBack)
            .accessibilityLabel(hub.t("stageBrowserBack"))
            .help(hub.t("stageBrowserBack"))

            Button {
                controller.goForward()
            } label: {
                Image(systemName: "chevron.forward")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .foregroundStyle(controller.canGoForward ? p.text : p.mute.opacity(0.45))
            .disabled(!controller.canGoForward)
            .accessibilityLabel(hub.t("stageBrowserForward"))
            .help(hub.t("stageBrowserForward"))

            Button {
                handleReload()
            } label: {
                Image(systemName: "arrow.clockwise")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .foregroundStyle(p.text2)
            .accessibilityLabel(hub.t("stageBrowserReload"))
            .help(hub.t("stageBrowserReload"))

            serviceSwitcherMenu

            TextField(hub.t("stagePathInputPh"), text: $pathInput)
                .font(AppFont.font(.caption, design: .monospaced))
                .textFieldStyle(.plain)
                .padding(.horizontal, 8)
                .padding(.vertical, 5)
                .background(p.s1, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                .onSubmit {
                    let norm = StageStateOps.normalizeBrowserPath(pathInput)
                    pathInput = norm
                    activePath = norm
                    if let urlStr = resolvedLoadURL {
                        controller.forceLoad(urlString: urlStr)
                    }
                }

            if platformCanHostLocalDesktop && hub.effectiveClientSameHost == true && !isSelf {
                Button(activeForward != nil ? "127.0.0.1:\(activeForward!.localPort)" : hub.t("stageBrowserSetupForward")) {
                    openForwardSheet()
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
            }

            if let extURL = externalBrowserURL {
                Button {
                    openExternalURL(extURL)
                } label: {
                    Image(systemName: "safari")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .foregroundStyle(p.text2)
                .accessibilityLabel(hub.t("stageBrowserOpenExternal"))
                .help(hub.t("stageBrowserOpenExternal"))
            }
        }
        .padding(.horizontal, 10)
        .padding(.vertical, 4)
        .background(p.card)
    }

    private var serviceSwitcherMenu: some View {
        Menu {
            Section(hub.t("stageOnlineWebServices")) {
                if services.isEmpty {
                    Text(hub.t("intranetNoServices"))
                } else {
                    ForEach(services) { svc in
                        let isCurrent = svc.port == port && (svc.target == target || svc.target == sessionState?.target)
                        Button {
                            onSwitchService(svc.target, svc.port, svc.deviceName, svc.title, "/")
                        } label: {
                            let labelTitle = (svc.title?.isEmpty == false) ? svc.title! : "localhost:\(svc.port)"
                            Label(
                                "\(svc.deviceName) :\(svc.port) · \(labelTitle)",
                                systemImage: isCurrent ? "checkmark" : "globe"
                            )
                        }
                    }
                }
            }
            Button {
                Task { await loadDiscovery(force: true) }
            } label: {
                Label(hub.t("refresh"), systemImage: "arrow.clockwise")
            }
        } label: {
            HStack(spacing: 5) {
                Circle()
                    .fill(reachable ? p.sageInk : p.busyInk)
                    .frame(width: 6, height: 6)
                    .accessibilityHidden(true)
                Text(deviceName)
                    .font(AppFont.font(.caption, weight: .semibold))
                    .lineLimit(1)
                Text(":\(port)")
                    .font(AppFont.font(.caption, design: .monospaced))
                    .foregroundStyle(p.text2)
            }
        }
        .buttonStyle(.bordered)
        .controlSize(platformControlSize)
    }

    @ViewBuilder
    private var waitingOrDisabledState: some View {
        VStack(spacing: 14) {
            Image(systemName: "globe")
                .font(.system(size: 32))
                .foregroundStyle(p.mute)
                .accessibilityHidden(true)

            if errCode == "intranet_disabled" {
                Text(hub.t("stageBrowserDisabledTitle", ["device": deviceName]))
                    .font(AppFont.font(.cardTitle, weight: .bold))
                    .foregroundStyle(p.text)
                    .multilineTextAlignment(.center)
                Text(hub.t("stageBrowserDisabledDesc", ["device": deviceName]))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                    .multilineTextAlignment(.center)
            } else if errCode == "peer_offline" {
                Text(hub.t("stageBrowserOfflineTitle", ["device": deviceName]))
                    .font(AppFont.font(.cardTitle, weight: .bold))
                    .foregroundStyle(p.text)
                    .multilineTextAlignment(.center)
                Text(hub.t("stageBrowserWaitingDesc"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                    .multilineTextAlignment(.center)
            } else {
                HStack(spacing: 8) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Text(loading ? hub.t("loading") : hub.t("stageBrowserWaitingTitle", ["device": deviceName, "port": "\(port)"]))
                        .font(AppFont.font(.cardTitle, weight: .bold))
                        .foregroundStyle(p.text)
                        .multilineTextAlignment(.center)
                }
                Text(hub.t("stageBrowserWaitingDesc"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                    .multilineTextAlignment(.center)

                if let firstAlt = suggestedAlternatives.first {
                    VStack(spacing: 8) {
                        Text(hub.t("stageBrowserPortMovedHint", ["port": "\(firstAlt.port)", "device": deviceName]))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.text2)
                            .multilineTextAlignment(.center)

                        FlowLayout(spacing: 8) {
                            ForEach(suggestedAlternatives.prefix(4), id: \.port) { alt in
                                Button {
                                    onSwitchService(
                                        sessionState?.target ?? target,
                                        alt.port,
                                        deviceName,
                                        alt.title,
                                        "/"
                                    )
                                } label: {
                                    let suffix = (alt.title?.isEmpty == false) ? " · \(alt.title!)" : ""
                                    Text(hub.t("stageBrowserSwitchPort", ["port": "\(alt.port)"]) + suffix)
                                }
                                .buttonStyle(.borderedProminent)
                                .tint(p.accent)
                                .hubProminentForeground()
                                .controlSize(platformControlSize)
                            }
                        }
                    }
                    .padding(12)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                }
            }

            Button(hub.t("stageBrowserReload")) {
                handleReload()
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
        }
        .frame(maxWidth: 420)
        .padding(24)
    }

    private var forwardSetupSheet: some View {
        HubSheetScaffold(
            title: hub.t("intranetForwardsTitle"),
            onClose: { showForwardSheet = false },
            actionTitle: hub.t("save"),
            actionDisabled: Int(forwardLocalPort) == nil,
            loading: forwardSaving,
            onAction: { Task { await saveForward() } }
        ) {
            Form {
                Section {
                    LabeledContent(hub.t("intranetForwardRemoteDevice"), value: "\(deviceName) (:\(port))")
                    LabeledContent(hub.t("intranetForwardLocalPort")) {
                        TextField(hub.t("stagePortInputPh"), text: $forwardLocalPort)
                            .monoInput()
                            .multilineTextAlignment(.trailing)
                    }
                    TextField(hub.t("intranetForwardNamePh"), text: $forwardName)
                } footer: {
                    VStack(alignment: .leading, spacing: 6) {
                        Text(hub.t("intranetForwardsDesc"))
                        if !forwardErr.isEmpty {
                            Text(forwardErr).foregroundStyle(p.danger)
                        }
                    }
                }
            }
            .hubForm()
        }
    }

    private func loadDiscovery(force: Bool) async {
        if let res = try? await hub.fetchIntranetServices(force: force) {
            services = res.services ?? []
            forwards = res.forwards ?? []
        }
    }

    private func ensureSession(silent: Bool) async {
        guard port > 0 else { return }
        if !silent { loading = true }
        defer {
            if !silent { loading = false }
        }
        do {
            let res = try await hub.createIntranetSession(target: target, port: port, path: activePath)
            let wasReachable = sessionState?.reachable == true
            sessionState = res
            errCode = res.reachable ? "" : (res.code ?? "port_unreachable")

            if res.reachable {
                if hub.effectiveClientSameHost != true {
                    let hubRef = hub
                    let normTarget = res.target
                    let pNum = port
                    let ep = try IntranetLoopbackProxy.shared.acquireEndpoint(
                        scope: hub.baseURL,
                        target: normTarget,
                        remotePort: pNum
                    ) {
                        try APIClient(base: hubRef.baseURL, token: hubRef.authToken)
                            .intranetConnectWSRequest(target: normTarget, port: pNum)
                    }
                    proxyEndpoint = ep
                    if !wasReachable {
                        controller.forceLoad(urlString: ep.urlString(path: activePath))
                    } else {
                        controller.load(urlString: ep.urlString(path: activePath))
                    }
                } else {
                    let loadStr = Self.replaceProxyURLPath(res.session.url, nextPath: activePath)
                    if !wasReachable {
                        controller.forceLoad(urlString: loadStr)
                    } else {
                        controller.load(urlString: loadStr)
                    }
                }
            }
        } catch let e as HubError {
            errCode = e.code.isEmpty ? "error" : e.code
        } catch {
            errCode = "error"
        }
    }

    private func handleReload() {
        Task {
            await ensureSession(silent: false)
            await loadDiscovery(force: true)
            if reachable {
                controller.reload()
            }
        }
    }

    private func openForwardSheet() {
        let normTarget = sessionState?.target ?? target
        let existing = forwards.first {
            $0.remotePort == port && ($0.target == normTarget || $0.target == target)
        }
        forwardLocalPort = "\(existing?.localPort ?? port)"
        forwardName = existing?.name ?? tab.title
        forwardErr = ""
        showForwardSheet = true
    }

    private func saveForward() async {
        guard let lp = Int(forwardLocalPort), (1...65535).contains(lp) else { return }
        forwardSaving = true
        forwardErr = ""
        defer { forwardSaving = false }
        do {
            let normTarget = sessionState?.target ?? target
            let existing = forwards.first {
                $0.remotePort == port && ($0.target == normTarget || $0.target == target)
            }
            let res = try await hub.upsertIntranetForward(
                id: existing?.id,
                name: forwardName.trimmingCharacters(in: .whitespacesAndNewlines),
                target: normTarget,
                remotePort: port,
                localPort: lp,
                enabled: true
            )
            forwards = res.forwards ?? []
            if res.forward?.status == "port_in_use" {
                forwardErr = hub.t("intranetForwardStatusPortInUse", ["port": "\(lp)"])
                return
            }
            if res.forward?.status == "error" {
                forwardErr = res.forward?.error ?? hub.t("intranetForwardStatusError")
                return
            }
            showForwardSheet = false
            hub.showToast(hub.t("intranetForwardSaved"))
        } catch {
            forwardErr = errText(error, hub.t("intranetForwardStatusError"))
        }
    }
}
