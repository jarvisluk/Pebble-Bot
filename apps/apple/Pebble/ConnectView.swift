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
    @State private var err = ""
    @State private var infoHint = ""
    @State private var submitting = false
    @State private var showFormWhileConnecting = false
    @State private var confirm: ConfirmItem?
    @State private var manualOpen = false
    @State private var manualAdvOpen = false
    @State private var lanBrowser = LANDiscoveryBrowser()
    @State private var lanShowAll = false
    @State private var lanPending: (pending: LANJoinPending, nonce: String, tunnelUrl: String)? = nil
    @State private var lanPollTask: Task<Void, Never>? = nil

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
        .onAppear {
            if let s = hub.activeServer, hub.connState == .unauthorized || hub.connState == .error {
                if label.isEmpty { label = s.label }
                if address.isEmpty { address = s.address }
            }
            if platformSupportsQRScanner && startScan { scanning = true }
            lanBrowser.start()
        }
        .onDisappear {
            lanBrowser.stop()
            lanPollTask?.cancel()
            lanPollTask = nil
        }
        .onChange(of: hub.connState) { _, st in
            if st == .connected {
                submitting = false
                showFormWhileConnecting = false
                cancelLANJoin()
                if !perms.unboxDone {
                    perms.markUnboxDone()
                    Task { await PushManager.shared.requestPermissionAndRegister() }
                }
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
                        .controlSize(platformControlSize)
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
                            BotAvatar(id: "assistant", size: 104, color: pebbleColor, busy: submitting || lanPending != nil, interactive: true)
                            Text("Pebble")
                                .font(AppFont.font(.hero, weight: .bold))
                                .foregroundStyle(p.text)
                            Text(hub.t("onboardHeroSub"))
                                .font(AppFont.font(.body))
                                .foregroundStyle(p.text2)
                                .multilineTextAlignment(.center)
                        }
                        .transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.92)))

                        Spacer(minLength: 20)
                    } else {
                        Spacer().frame(height: 12)
                    }

                    if let pending = lanPending {
                        lanPendingCard(pending.pending)
                            .padding(.bottom, 16)
                    } else {
                        if !scanning && !lanBrowser.groups.isEmpty {
                            lanNearbyHeroCard
                                .padding(.bottom, 14)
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
                                .controlSize(platformControlSize)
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
                            .controlSize(platformControlSize)
                        }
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

    private var lanNearbyHeroCard: some View {
        let groups = lanBrowser.groups
        let visibleGroups = lanShowAll ? groups : Array(groups.prefix(3))
        return VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 6) {
                Image(systemName: "wifi")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.sageInk)
                Text(hub.t("lanDiscoverTitle"))
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.text2)
                Spacer()
            }
            ForEach(visibleGroups) { group in
                let peer = group.primaryPeer
                HStack(spacing: 10) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(peer.name.isEmpty ? peer.peerId : peer.name)
                            .font(AppFont.font(.body, weight: .semibold))
                            .foregroundStyle(p.text)
                            .lineLimit(1)
                        if group.peers.count > 1 {
                            Text(hub.t("lanPeerCount", ["n": group.peers.count]))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.text2)
                        }
                    }
                    Spacer()
                    Button(hub.t("lanJoinBtn")) {
                        startLANJoin(peer)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground(disabled: submitting)
                    .controlSize(platformControlSize)
                    .disabled(submitting)
                }
            }
            if groups.count > 3 {
                Button(lanShowAll ? hub.t("lanDiscoverShowLess") : hub.t("lanDiscoverShowAll", ["n": groups.count])) {
                    withAnimation(reduceMotion ? nil : .easeOut(duration: 0.18)) {
                        lanShowAll.toggle()
                    }
                }
                .buttonStyle(.borderless)
                .font(AppFont.font(.caption, weight: .semibold))
                .foregroundStyle(p.text2)
                .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .center)
            }
        }
        .padding(14)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(p.card, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
    }

    private func lanPendingCard(_ pending: LANJoinPending) -> some View {
        VStack(spacing: 12) {
            Text(hub.t("lanJoinWaitTitle"))
                .font(AppFont.font(.cardTitle, weight: .bold))
                .foregroundStyle(p.text)
            Text(hub.t("lanJoinWaitDesc", ["host": pending.inviterName?.isEmpty == false ? pending.inviterName! : "Pebble"]))
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.text2)
                .multilineTextAlignment(.center)
            VStack(spacing: 4) {
                Text(hub.t("lanJoinCodeLabel"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.text2)
                Text(pending.sasCode)
                    .font(AppFont.font(.hero, weight: .bold, design: .monospaced))
                    .foregroundStyle(p.text)
                    .tracking(4)
            }
            .padding(.vertical, 12)
            .padding(.horizontal, 20)
            .frame(maxWidth: .infinity)
            .background(p.s1, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            ProgressView()
                .controlSize(platformInlineProgressControlSize)
            Button(hub.t("lanJoinCancelBtn")) {
                cancelLANJoin()
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
        }
        .padding(16)
        .frame(maxWidth: .infinity)
        .background(p.card, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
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
            if let pending = lanPending {
                Section(hub.t("lanJoinWaitTitle")) {
                    lanPendingCard(pending.pending)
                        .listRowInsets(EdgeInsets())
                        .listRowBackground(Color.clear)
                }
            } else if !lanBrowser.groups.isEmpty {
                Section(hub.t("lanDiscoverTitle")) {
                    ForEach(lanBrowser.groups) { group in
                        let peer = group.primaryPeer
                        HStack(spacing: 10) {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(peer.name.isEmpty ? peer.peerId : peer.name)
                                    .foregroundStyle(.primary)
                                Text(peer.addrs.first ?? peer.meshLink)
                                    .font(AppFont.font(.caption, design: .monospaced))
                                    .foregroundStyle(.secondary)
                                    .lineLimit(1)
                                    .truncationMode(.middle)
                            }
                            Spacer()
                            Button(hub.t("lanJoinBtn")) {
                                startLANJoin(peer)
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(p.accent)
                            .hubProminentForeground(disabled: submitting)
                            .controlSize(platformControlSize)
                            .disabled(submitting)
                        }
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
                TextField(hub.t("manualPairingBtn"), text: $address, prompt: Text(hub.t("meshJoinInvitePh")), axis: .vertical)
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
                    }
                    .padding(.top, 6)
                }
            } header: {
                Text(hub.t("manualPairingBtn"))
            } footer: {
                Text(!infoHint.isEmpty ? infoHint : !norm.token.isEmpty ? hub.t("tokenRecognized") : hub.t("meshJoinInviteHint"))
                    .foregroundStyle((!infoHint.isEmpty || !norm.token.isEmpty) ? p.sageInk : .secondary)
            }
            if !err.isEmpty { Section { StatusText(text: err) } }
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

    private func startLANJoin(_ peer: LANDiscoveredPeer) {
        err = ""
        infoHint = ""
        submitting = true
        lanPollTask?.cancel()
        Task {
            do {
                let req = try await hub.requestMobileLANJoin(peer: peer)
                submitting = false
                lanPending = req
                lanPollTask = Task {
                    while !Task.isCancelled {
                        try? await Task.sleep(for: .milliseconds(1200))
                        if Task.isCancelled { break }
                        do {
                            let status = try await hub.pollMobileLANJoin(
                                pending: req.pending,
                                nonce: req.nonce,
                                tunnelUrl: req.tunnelUrl,
                                label: label
                            )
                            if status == "approved" {
                                lanPending = nil
                                return
                            }
                            if status == "rejected" || status == "expired" {
                                lanPending = nil
                                err = hub.t("lanRejectDone", ["name": peer.name.isEmpty ? "Pebble" : peer.name])
                                return
                            }
                        } catch {
                        }
                    }
                }
            } catch {
                submitting = false
                err = errText(error, hub.t("connFailed"))
            }
        }
    }

    private func cancelLANJoin() {
        lanPollTask?.cancel()
        lanPollTask = nil
        lanPending = nil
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
        let norm = normalizeAddress(address)
        Task {
            do {
                if norm.isInvite {
                    try await hub.joinMeshViaInvite(rawInvite: address, label: label)
                } else {
                    try await hub.addAndConnectServer(
                        label: label,
                        address: address,
                        token: token,
                        standbyAddress: "",
                        standbyToken: ""
                    )
                }
            } catch {
                submitting = false
                err = errText(error, hub.t("connFailed"))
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
}
