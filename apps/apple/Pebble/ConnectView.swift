import SwiftUI

private let desktopDownloadURL = URL(string: "https://github.com/jarvisluk/pebble/releases/latest")!

struct ConnectView: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    var startScan: Bool
    var isGate = false

    @State private var scanning = false
    @State private var label = ""
    @State private var address = ""
    @State private var token = ""
    @State private var standbyAddress = ""
    @State private var standbyToken = ""
    @State private var err = ""
    @State private var infoHint = ""
    @State private var submitting = false
    @State private var showFormWhileConnecting = false
    @State private var confirm: ConfirmItem?
    @State private var tsAdvOpen = false
    @State private var tsAuthKey = ""
    @State private var tsControlUrl = ""
    @State private var manualOpen = false
    @State private var manualAdvOpen = false

    private let perms = PermissionsManager.shared

    private var isFreshOnboarding: Bool {
        isGate && hub.servers.isEmpty && hub.activeServer == nil
    }

    private var showFreshHero: Bool {
        isFreshOnboarding && !manualOpen
    }

    private var isConnectingGate: Bool {
        isGate && hub.activeServer != nil && hub.connState == .connecting && hub.bots.isEmpty && !showFormWhileConnecting && !submitting
    }

    var body: some View {
        ZStack {
            if isConnectingGate {
                connectingGateContent
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(p.page)
                    .transition(.opacity)
            } else if showFreshHero {
                freshHeroContent
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(p.page)
                    .transition(reduceMotion ? .opacity : .asymmetric(
                        insertion: .move(edge: .leading).combined(with: .opacity),
                        removal: .move(edge: .leading).combined(with: .opacity)
                    ))
            } else {
                let inner = formContent
                    .frame(maxWidth: isGate ? 560 : .infinity)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                    .background(p.page)
                if isGate {
                    HubSheetScaffold(
                        title: "Pebble",
                        closeTitle: hub.t("backBtn"),
                        onClose: (isFreshOnboarding && manualOpen) ? { withAnimation(reduceMotion ? nil : .easeOut(duration: 0.22)) { manualOpen = false } } : nil,
                        enableCancelShortcut: false,
                        actionTitle: hub.t("connect"),
                        loading: submitting,
                        onAction: { submit() }
                    ) {
                        inner
                    }
                    .transition(reduceMotion ? .opacity : .asymmetric(
                        insertion: .move(edge: .trailing).combined(with: .opacity),
                        removal: .move(edge: .trailing).combined(with: .opacity)
                    ))
                } else {
                    HubSheetScaffold(
                        title: hub.t("connectHost"),
                        onClose: { router.sheet = nil },
                        actionTitle: hub.t("connect"),
                        loading: submitting,
                        onAction: { submit() }
                    ) {
                        inner
                    }
                    .transition(reduceMotion ? .opacity : .asymmetric(
                        insertion: .move(edge: .trailing).combined(with: .opacity),
                        removal: .move(edge: .trailing).combined(with: .opacity)
                    ))
                }
            }
        }
        .animation(reduceMotion ? nil : .spring(response: 0.34, dampingFraction: 0.88), value: showFreshHero)
        .animation(reduceMotion ? nil : .easeOut(duration: 0.22), value: isConnectingGate)
        .confirmAlert($confirm)
        .task(id: isFreshOnboarding) {
            guard isFreshOnboarding, !perms.unboxDone else { return }
            try? await Task.sleep(for: .milliseconds(350))
            guard !Task.isCancelled else { return }
            await perms.requestMobileUnboxIfNeeded()
        }
        .onAppear {
            if let s = hub.activeServer, hub.connState == .unauthorized || hub.connState == .error {
                if label.isEmpty { label = s.label }
                if address.isEmpty { address = s.address }
            }
            if tsControlUrl.isEmpty { tsControlUrl = hub.tsControlUrl }
            if hub.tsBound && hub.mobileTailscale == nil {
                Task { await hub.refreshMobileTailscale(includePeers: true) }
            }
            if platformSupportsQRScanner && startScan { scanning = true }
        }
        .onChange(of: hub.connState) { _, st in
            if st == .connected {
                submitting = false
                showFormWhileConnecting = false
                if !isGate { router.sheet = nil }
                return
            }
            guard submitting else { return }
            if st == .error || st == .unauthorized {
                submitting = false
                err = hub.connError.isEmpty ? hub.t("connFailed") : hub.connError
            }
        }
    }

    private var connectingGateContent: some View {
        GeometryReader { geo in
            ScrollView {
                VStack(spacing: 0) {
                    Spacer(minLength: 24)

                    VStack(spacing: 24) {
                        VStack(spacing: 14) {
                            BotAvatar(id: "assistant", size: 104, color: pebbleColor, busy: true, showBusyDot: false, interactive: true)
                            Text("Pebble")
                                .font(AppFont.font(.hero, weight: .bold))
                                .foregroundStyle(p.text)
                            Text(hub.t("onboardHeroSub"))
                                .font(AppFont.font(.body))
                                .foregroundStyle(p.text2)
                                .multilineTextAlignment(.center)
                        }

                        VStack(spacing: 10) {
                            ProgressView()
                            Text(hub.t("connectingHost"))
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.text2)
                                .multilineTextAlignment(.center)
                        }
                        .padding(.vertical, 12)
                    }

                    Spacer(minLength: 24)

                    Button(hub.t("switchHost")) { showFormWhileConnecting = true }
                        .buttonStyle(.bordered)
                        .controlSize(platformIsTouch ? .large : .regular)
                        .padding(.bottom, 24)
                }
                .padding(.horizontal, 24)
                .frame(maxWidth: 408)
                .frame(maxWidth: .infinity, minHeight: geo.size.height)
            }
        }
    }

    private var freshHeroContent: some View {
        GeometryReader { geo in
            let heroScannerHeight = min(max(geo.size.height - 260, 280), 560)
            ScrollView {
                VStack(spacing: 0) {
                    if !scanning {
                        Spacer(minLength: 24)

                        VStack(spacing: 16) {
                            BotAvatar(id: "assistant", size: 104, color: pebbleColor, busy: submitting, interactive: true)
                            Text("Pebble")
                                .font(AppFont.font(.hero, weight: .bold))
                                .foregroundStyle(p.text)
                            Text(hub.t("onboardHeroSub"))
                                .font(AppFont.font(.body))
                                .foregroundStyle(p.text2)
                                .multilineTextAlignment(.center)
                        }
                        .transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.92)))

                        Spacer(minLength: 24)
                    } else {
                        Spacer().frame(height: 12)
                    }

                    if platformSupportsQRScanner && scanning {
                        QRScannerBox(
                            onCode: { onScanned($0) },
                            onMessage: { err = $0 }
                        )
                        .frame(height: heroScannerHeight)
                        .clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
                        .padding(.bottom, 14)
                        .transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.96)))
                    }

                    VStack(spacing: 10) {
                        if platformSupportsQRScanner {
                            Button {
                                err = ""
                                withAnimation(reduceMotion ? nil : .spring(response: 0.32, dampingFraction: 0.86)) {
                                    scanning.toggle()
                                }
                            } label: {
                                HStack(spacing: 8) {
                                    Image(systemName: "qrcode.viewfinder")
                                        .font(AppFont.font(.cardTitle, weight: .semibold))
                                    Text(scanning ? hub.t("collapse") : hub.t("scanConnect"))
                                        .font(AppFont.font(.body, weight: .semibold))
                                }
                                .frame(maxWidth: .infinity)
                            }
                            .buttonStyle(.borderedProminent)
                            .buttonBorderShape(.roundedRectangle(radius: 14))
                            .controlSize(platformIsTouch ? .large : .regular)
                            .tint(p.accent)
                            .hubProminentForeground()
                        }

                        Button {
                            scanning = false
                            withAnimation(reduceMotion ? nil : .spring(response: 0.34, dampingFraction: 0.88)) {
                                manualOpen = true
                            }
                        } label: {
                            Text(hub.t("manualPairingBtn"))
                                .font(AppFont.font(.body, weight: .medium))
                                .frame(maxWidth: .infinity)
                        }
                        .buttonStyle(.bordered)
                        .buttonBorderShape(.roundedRectangle(radius: 14))
                        .controlSize(platformIsTouch ? .large : .regular)
                    }

                    if !err.isEmpty {
                        Text(err)
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.danger)
                            .multilineTextAlignment(.center)
                            .padding(.top, 12)
                    } else if !infoHint.isEmpty {
                        Text(infoHint)
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.sageInk)
                            .multilineTextAlignment(.center)
                            .padding(.top, 12)
                    }

                    VStack(spacing: 6) {
                        Text(hub.t("noDesktopYet"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                        ViewThatFits(in: .horizontal) {
                            HStack(spacing: 4) {
                                downloadDesktopButton
                                Text("·")
                                    .foregroundStyle(p.mute)
                                    .accessibilityHidden(true)
                                sendToComputerLink
                            }
                            VStack(spacing: 2) {
                                downloadDesktopButton
                                sendToComputerLink
                            }
                        }
                        .font(AppFont.font(.caption, weight: .medium))
                        .foregroundStyle(p.text2)
                        .buttonStyle(.plain)
                    }
                    .padding(.top, scanning ? 14 : 24)
                    .padding(.bottom, scanning ? 12 : 20)
                }
                .padding(.horizontal, scanning ? 16 : 24)
                .frame(maxWidth: scanning ? 512 : 408)
                .frame(maxWidth: .infinity, minHeight: geo.size.height)
            }
        }
    }

    private var formContent: some View {
        let norm = normalizeAddress(address)
        return Form {
            if isGate && hub.activeServer != nil && (hub.connState == .unauthorized || hub.connState == .error) {
                Section(hub.connState == .unauthorized ? hub.t("tokenRequired") : hub.t("cantConnectHost")) {
                    Text(hub.connState == .error && !hub.connError.isEmpty ? hub.connError : hub.t("onboardDesc"))
                        .foregroundStyle(p.text2)
                    Button(hub.t("retry")) {
                        err = ""
                        showFormWhileConnecting = false
                        Task { await hub.reconnect() }
                    }
                }
            }
            if platformSupportsQRScanner {
                Section {
                    Button {
                        err = ""
                        withAnimation(reduceMotion ? nil : .spring(response: 0.32, dampingFraction: 0.86)) {
                            scanning.toggle()
                        }
                    } label: {
                        Label(scanning ? hub.t("collapse") : hub.t("scanConnect"), systemImage: "qrcode.viewfinder")
                    }
                    if scanning {
                        QRScannerBox(
                            onCode: { onScanned($0) },
                            onMessage: { err = $0 }
                        )
                        .frame(height: platformIsTouch ? 340 : 420)
                        .hubFlushFormRow()
                    }
                } header: {
                    Text(hub.t("scanPairTitle"))
                } footer: {
                    Text(hub.t("scanPairDesc"))
                }
            }
            Section {
                TextField(hub.t("manualPairingBtn"), text: $address, prompt: Text(hub.t("pairingLinkPh")), axis: .vertical)
                    .monoInput()
                    .urlKeyboard()
                    .lineLimit(3...6)
                    .accessibilityLabel(hub.t("manualPairingBtn"))
                Button {
                    pastePairingLink()
                } label: {
                    Label(hub.t("pasteLinkBtn"), systemImage: "doc.on.clipboard")
                }
                DisclosureGroup(hub.t("moreOptions"), isExpanded: $manualAdvOpen) {
                    VStack(alignment: .leading, spacing: 10) {
                        HubFormField(label: hub.t("labelOptional")) {
                            TextField(hub.t("labelOptional"), text: $label, prompt: Text(hub.t("labelExamplePh")))
                        }
                        Rectangle().fill(p.s2).frame(height: 0.5)
                        HubFormField(label: hub.t("tokenOptionalLbl")) {
                            SecureField(hub.t("tokenOptionalLbl"), text: $token, prompt: Text(hub.t("tokenFillHint")))
                        }
                        Rectangle().fill(p.s2).frame(height: 0.5)
                        HubFormField(label: hub.t("standbyAddress")) {
                            TextField(hub.t("standbyAddress"), text: $standbyAddress, prompt: Text("tailcat://… / 192.168.x.x:3789"))
                                .monoInput()
                                .urlKeyboard()
                        }
                        Rectangle().fill(p.s2).frame(height: 0.5)
                        HubFormField(label: hub.t("standbyToken")) {
                            SecureField(hub.t("standbyToken"), text: $standbyToken, prompt: Text(hub.t("tokenFillHint")))
                        }
                    }
                    .padding(.top, 6)
                }
            } header: {
                Text(hub.t("manualPairingBtn"))
            } footer: {
                Text(!infoHint.isEmpty ? infoHint : !norm.token.isEmpty ? hub.t("tokenRecognized") : hub.t("pasteLinkHint"))
                    .foregroundStyle((!infoHint.isEmpty || !norm.token.isEmpty) ? p.sageInk : .secondary)
            }
            if !err.isEmpty { Section { StatusText(text: err) } }
            tailscaleSection
            if !hub.servers.isEmpty {
                Section(hub.t("savedHosts")) {
                    ForEach(hub.servers) { s in
                        HStack(spacing: 8) {
                            Button {
                                err = ""
                                submitting = true
                                Task { await hub.selectServer(s.id) }
                            } label: {
                                HStack {
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(s.label).foregroundStyle(.primary)
                                        Text(s.address).font(AppFont.font(.secondary, design: .monospaced)).foregroundStyle(.secondary)
                                            .lineLimit(1).truncationMode(.middle)
                                    }
                                    Spacer()
                                    if s.id == hub.activeServerId {
                                        Image(systemName: "checkmark").foregroundStyle(.tint)
                                            .accessibilityLabel(hub.t("current"))
                                    }
                                }
                            }
                            Button(role: .destructive) {
                                askRemove(s)
                            } label: {
                                Image(systemName: "trash")
                                    .foregroundStyle(p.danger)
                                    .hubTouchTarget()
                            }
                            .buttonStyle(.borderless)
                            .accessibilityLabel(hub.t("removeBtn"))
                            .help(hub.t("removeBtn"))
                        }
                        .contextMenu {
                            Button(hub.t("removeBtn"), systemImage: "trash", role: .destructive) { askRemove(s) }
                        }
                    }
                }
            }
        }
        .hubForm()
    }

    private func askRemove(_ s: ServerProfile) {
        confirm = ConfirmItem(title: hub.t("removeBtn"), message: s.label) { await hub.removeServer(s.id) }
    }

    private func onScanned(_ raw: String) {
        let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard isValidPairingQR(s) else {
            err = hub.t("invalidQr")
            return
        }
        triggerScanSuccessHaptic()
        scanning = false
        err = ""
        let norm = normalizeAddress(s)
        address = norm.cleanAddress
        if !norm.token.isEmpty { token = norm.token }
        connect(address: s, token: norm.token.isEmpty ? token : norm.token)
    }

    private func pastePairingLink() {
        err = ""
        let raw = readClipboardString()
            .trimmingCharacters(in: .whitespacesAndNewlines)
            .replacingOccurrences(of: "[\\r\\n]+", with: "", options: .regularExpression)
        guard !raw.isEmpty else {
            infoHint = hub.t("clipboardEmpty")
            return
        }
        infoHint = ""
        address = raw
    }

    private func submit() {
        err = ""
        guard !address.trimmingCharacters(in: .whitespaces).isEmpty else { err = hub.t("enterAddrOrScan"); return }
        connect(address: address, token: token)
    }

    private func connect(address: String, token: String) {
        submitting = true
        Task {
            do {
                try await hub.addAndConnectServer(
                    label: label,
                    address: address,
                    token: token,
                    standbyAddress: standbyAddress,
                    standbyToken: standbyToken
                )
            } catch {
                submitting = false
                err = errText(error, hub.t("connFailed"))
            }
        }
    }

    @ViewBuilder
    private var tailscaleSection: some View {
        let ts = hub.mobileTailscale
        let state = ts?.state ?? "disabled"
        Section(hub.t("tsNetwork")) {
            if state == "running" {
                VStack(alignment: .leading, spacing: 8) {
                    ViewThatFits(in: .horizontal) {
                        HStack {
                            tailscaleStatusSummary(ts)
                            Spacer()
                            tailscaleRunningButtons
                        }
                        VStack(alignment: .leading, spacing: 8) {
                            tailscaleStatusSummary(ts)
                            FlowLayout(spacing: 8) {
                                tailscaleRunningButtons
                            }
                        }
                    }
                }
                let peers = (ts?.peers ?? []).filter { $0.online }
                if peers.isEmpty {
                    Text(hub.t("tsNoPeers")).font(AppFont.font(.secondary)).foregroundStyle(.secondary)
                } else {
                    ForEach(peers) { peer in
                        Button {
                            selectPeer(peer)
                        } label: {
                            HStack {
                                VStack(alignment: .leading, spacing: 2) {
                                    HStack(spacing: 6) {
                                        Text(peer.hostname).foregroundStyle(.primary)
                                        if peer.isBotHub {
                                            Tag(text: hub.t("tsBotHubBadge"), bg: p.lilac, fg: p.lilacInk)
                                        }
                                    }
                                    Text(peer.dnsName ?? peer.ip ?? peer.address)
                                        .font(AppFont.font(.caption, design: .monospaced))
                                        .foregroundStyle(.secondary)
                                        .lineLimit(1).truncationMode(.middle)
                                }
                                Spacer()
                                Image(systemName: "arrow.up.right.circle")
                                    .foregroundStyle(.tint)
                                    .accessibilityHidden(true)
                            }
                        }
                    }
                }
            } else if state == "needs_login" {
                ViewThatFits(in: .horizontal) {
                    HStack {
                        Label(hub.t("tsNeedsLogin"), systemImage: "person.badge.key")
                            .foregroundStyle(p.accent)
                        Spacer()
                        tailscaleLoginButton(ts)
                    }
                    VStack(alignment: .leading, spacing: 8) {
                        Label(hub.t("tsNeedsLogin"), systemImage: "person.badge.key")
                            .foregroundStyle(p.accent)
                        tailscaleLoginButton(ts)
                    }
                }
            } else if state == "starting" || hub.tsBinding {
                HStack(spacing: 10) {
                    ProgressView()
                    Text(hub.t("tsBinding")).foregroundStyle(.secondary)
                }
            } else {
                if state == "error", let msg = ts?.error, !msg.isEmpty {
                    StatusText(text: msg)
                }
                Button {
                    Task {
                        await hub.bindTailscale(authKey: tsAuthKey, controlUrl: tsControlUrl)
                        tsAuthKey = ""
                    }
                } label: {
                    Label(hub.t("tsBindAccount"), systemImage: "network")
                }
                DisclosureGroup(hub.t("tsAdvanced"), isExpanded: $tsAdvOpen) {
                    VStack(alignment: .leading, spacing: 10) {
                        HubFormField(label: hub.t("tsAuthKeyLabel")) {
                            SecureField(hub.t("tsAuthKeyLabel"), text: $tsAuthKey, prompt: Text(hub.t("tsAuthKeyPh")))
                                .monoInput()
                        }
                        Rectangle().fill(p.s2).frame(height: 0.5)
                        HubFormField(label: hub.t("tsControlUrlLabel")) {
                            TextField(hub.t("tsControlUrlLabel"), text: $tsControlUrl, prompt: Text(hub.t("tsControlUrlPh")))
                                .monoInput()
                                .urlKeyboard()
                        }
                    }
                    .padding(.top, 6)
                }
            }
        }
    }

    private var downloadDesktopButton: some View {
        Button {
            openExternalURL(desktopDownloadURL)
        } label: {
            Text(hub.t("downloadDesktop"))
                .frame(minHeight: platformMinHitTarget)
                .padding(.horizontal, 8)
                .contentShape(Rectangle())
        }
    }

    private var sendToComputerLink: some View {
        ShareLink(item: desktopDownloadURL) {
            Text(hub.t("sendToComputer"))
                .frame(minHeight: platformMinHitTarget)
                .padding(.horizontal, 8)
                .contentShape(Rectangle())
        }
    }

    @ViewBuilder
    private func tailscaleStatusSummary(_ ts: MobileTailscaleStatus?) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(hub.t("tsBoundReady", ["tailnet": ts?.tailnet ?? "Tailscale"]))
                .font(AppFont.font(.body, weight: .semibold))
                .foregroundStyle(p.sageInk)
            if let ip = ts?.ip, !ip.isEmpty {
                Text(ip).font(AppFont.font(.secondary, design: .monospaced)).foregroundStyle(.secondary)
            }
        }
    }

    @ViewBuilder
    private var tailscaleRunningButtons: some View {
        Button(hub.t("tsRefreshPeers")) {
            Task { await hub.refreshMobileTailscale(includePeers: true) }
        }
        .buttonStyle(.bordered).controlSize(platformControlSize)
        Button(hub.t("tsUnlink"), role: .destructive) {
            confirm = ConfirmItem(title: hub.t("tsUnlinkTitle"), message: hub.t("tsUnlinkDesc")) {
                await hub.logoutTailscale()
            }
        }
        .buttonStyle(.bordered).controlSize(platformControlSize)
    }

    @ViewBuilder
    private func tailscaleLoginButton(_ ts: MobileTailscaleStatus?) -> some View {
        if let auth = ts?.authUrl, let url = validatedExternalWebURL(auth) {
            Button(hub.t("tsOpenLogin")) { openExternalURL(url) }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground()
                .controlSize(platformControlSize)
        }
    }

    private func selectPeer(_ peer: TailscalePeer) {
        err = ""
        infoHint = ""
        label = peer.hostname
        address = peer.address
        if let saved = hub.servers.first(where: { $0.address == peer.address && !$0.token.isEmpty }) {
            token = saved.token
            connect(address: peer.address, token: saved.token)
            return
        }
        if !token.trimmingCharacters(in: .whitespaces).isEmpty {
            connect(address: peer.address, token: token)
            return
        }
        manualAdvOpen = true
        infoHint = hub.t("tsPeerSelectedHint")
    }

}
