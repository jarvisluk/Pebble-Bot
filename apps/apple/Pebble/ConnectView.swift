import SwiftUI; private let desktopDownloadURL = URL(string: "https://github.com/jarvisluk/Pebble-Bot/releases/latest")!
struct ConnectView: View {
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.palette) private var p; @Environment(\.accessibilityReduceMotion) private var reduceMotion; var startScan: Bool; var isGate = false; @State private var scanning = false; @State private var label = ""; @State private var address = ""; @State private var token = ""; @State private var err = ""; @State private var infoHint = ""; @State private var submitting = false; @State private var showFormWhileConnecting = false
    @State private var confirm: ConfirmItem?
    @State private var showTailscaleShortcutSheet = false
    @State private var showSlowConnectShortcut = false
    @Environment(\.hubCompact) private var compact
    @State private var pairingFromScan = false; @State private var pairingTask: Task<Void, Never>? = nil; @State private var invitePending: LANJoinPending? = nil; @State private var pendingChoice: (raw: String, parsed: MeshInviteParsed, localSize: Int)? = nil
    @State private var manualOpen = false; @State private var manualAdvOpen = false; @State private var lanBrowser = LANDiscoveryBrowser(cacheDefaultsKey: RegressionLaunchConfig.fromProcessEnvironment() == nil ? LANDiscoveryBrowser.defaultCacheDefaultsKey : nil); @State private var lanShowAll = false; @State private var lanPending: (pending: LANJoinPending, nonce: String, tunnelUrl: String, matchedLink: String, groupLinks: [String])? = nil; @State private var lanPollTask: Task<Void, Never>? = nil; private let perms = PermissionsManager.shared; private var suppressLANDiscovery: Bool { hub.ephemeralPrefs || RegressionLaunchConfig.fromProcessEnvironment() != nil }; private var isFreshOnboarding: Bool { isGate && hub.servers.isEmpty && hub.activeServer == nil }; private var showFreshHero: Bool { isFreshOnboarding && !manualOpen }; private var isConnectingGate: Bool { isGate && hub.activeServer != nil && hub.connState == .connecting && hub.bots.isEmpty && !showFormWhileConnecting && !submitting }
    var body: some View {
        ZStack {
            if isConnectingGate { connectingGateContent.frame(maxWidth: .infinity, maxHeight: .infinity).background(p.page).transition(.opacity) } else if showFreshHero { freshHeroContent.frame(maxWidth: .infinity, maxHeight: .infinity).background(p.page).transition(reduceMotion ? .opacity : .asymmetric(insertion: .move(edge: .leading).combined(with: .opacity), removal: .move(edge: .leading).combined(with: .opacity))) } else {
                let inner = formContent
                    .frame(maxWidth: isGate ? 560 : .infinity).frame(maxWidth: .infinity, maxHeight: .infinity).background(p.page)
                if isGate { HubSheetScaffold(title: "Pebble", closeTitle: hub.t("backBtn"), onClose: (isFreshOnboarding && manualOpen) ? { withAnimation(reduceMotion ? nil : .easeOut(duration: 0.22)) { manualOpen = false } } : nil, enableCancelShortcut: false, actionTitle: hub.t("connect"), loading: submitting, onAction: { submit() }) { inner }.transition(reduceMotion ? .opacity : .asymmetric(insertion: .move(edge: .trailing).combined(with: .opacity), removal: .move(edge: .trailing).combined(with: .opacity))) } else {
                    HubSheetScaffold(
                        title: hub.t("connectHost"),
                        onClose: { router.sheet = nil },
                        actionTitle: hub.t("connect"),
                        loading: submitting,
                        onAction: { submit() }
                    ) { inner }.transition(reduceMotion ? .opacity : .asymmetric(insertion: .move(edge: .trailing).combined(with: .opacity), removal: .move(edge: .trailing).combined(with: .opacity)))
                }
            }
        }.animation(reduceMotion ? nil : .spring(response: 0.34, dampingFraction: 0.88), value: showFreshHero).animation(reduceMotion ? nil : .easeOut(duration: 0.22), value: isConnectingGate).confirmAlert($confirm)
        .sheet(isPresented: $showTailscaleShortcutSheet) {
            HubSheetScaffold(title: hub.t("localNetworkSection"), onClose: { showTailscaleShortcutSheet = false }) {
                Form {
                    SettingsMobileTailscaleSection(confirm: $confirm)
                }
                .hubForm()
                .background(p.page)
            }
            .hubSheetFrame(width: 480, height: 340)
            .confirmAlert($confirm)
        }
        .confirmationDialog(
            hub.t("meshPairChooseTitle"),
            isPresented: Binding(get: { pendingChoice != nil }, set: { if !$0 { pendingChoice = nil } }),
            titleVisibility: .visible
        ) {
            if let choice = pendingChoice {
                let targetName = choice.parsed.name.isEmpty ? "Pebble" : choice.parsed.name
                Button(hub.t("meshPairJoinTarget", ["target": targetName, "n": choice.parsed.meshSize])) {
                    pendingChoice = nil
                    connect(address: choice.raw, token: token, fromScan: true)
                }
                if choice.parsed.pebbleLinked != false {
                    Button(hub.t("meshPairPullTarget", ["target": targetName, "m": choice.localSize])) {
                        pendingChoice = nil
                        startPullHost(parsed: choice.parsed, fromScan: true, allowReplaceNonEmptyMesh: true)
                    }
                }
                Button(hub.t("cancel"), role: .cancel) {
                    pendingChoice = nil
                }
            }
        } message: {
            Text(hub.t("meshPairChooseDesc"))
        }
        .onAppear {
            if let s = hub.activeServer, hub.connState == .unauthorized || hub.connState == .error { if label.isEmpty { label = s.label }; if address.isEmpty { address = s.address } }
            if hub.connState == .connected {
                Task {
                    if hub.clusterStatus == nil { _ = try? await hub.fetchClusterStatus() }
                    if hub.settings == nil { try? await hub.loadSettings() }
                }
            }
            if platformSupportsQRScanner {
                if startScan {
                    prewarmQRScannerCamera()
                    scanning = true
                } else {
                    Task { @MainActor in
                        try? await Task.sleep(for: .milliseconds(200))
                        prewarmQRScannerCamera()
                    }
                }
            }
            if suppressLANDiscovery {
                lanBrowser.stop()
                lanBrowser.peers = []
            } else {
                Task { @MainActor in
                    try? await Task.sleep(for: .milliseconds(200))
                    guard !suppressLANDiscovery, hub.connState != .connected, !Task.isCancelled else { return }
                    lanBrowser.start()
                }
            }
        }
        .onDisappear {
            cooldownQRScannerCamera()
            lanBrowser.stop()
            lanPollTask?.cancel()
            lanPollTask = nil
            pairingTask?.cancel()
            pairingTask = nil
        }.onChange(of: hub.connState) { _, st in
            if st == .connected {
                submitting = false; pairingFromScan = false; pairingTask = nil; invitePending = nil; showFormWhileConnecting = false
                cancelLANJoin()
                if !perms.unboxDone { perms.markUnboxDone(); Task { await PushManager.shared.requestPermissionAndRegister() } }
                if !isGate { router.sheet = nil }
                return
            }
            guard submitting else { return }
            if st == .error || st == .unauthorized { submitting = false; pairingFromScan = false; pairingTask = nil; invitePending = nil; err = hub.connError.isEmpty ? hub.t("connFailed") : hub.connError }
        }
    }
    private var showMobileTailscaleReconnectShortcut: Bool {
        platformSupportsEmbeddedTailscale && !hub.managedMode && !isFreshOnboarding && hub.activeServer != nil && !hub.tsBound && hub.mobileTailscale?.state != "running"
    }
    private func openTailscaleShortcut() {
        if isGate {
            showTailscaleShortcutSheet = true
        } else {
            router.sheet = nil
            router.openSettingsTab(.local, compact: compact)
        }
    }
    private var connectingGateContent: some View {
        GeometryReader { geo in
            ScrollView {
                VStack(spacing: 0) {
                    Spacer(minLength: 24); VStack(spacing: 24) { VStack(spacing: 14) { BotAvatar(id: "assistant", size: 104, color: pebbleColor, busy: true, showBusyDot: false, interactive: true, isFocused: true); Text("Pebble").font(AppFont.font(.hero, weight: .bold)).foregroundStyle(p.text); Text(hub.t("onboardHeroSub")).font(AppFont.font(.body)).foregroundStyle(p.text2).multilineTextAlignment(.center) }; VStack(spacing: 10) { ProgressView(); Text(hub.t("connectingHost")).font(AppFont.font(.secondary)).foregroundStyle(p.text2).multilineTextAlignment(.center) }.padding(.vertical, 12) }; Spacer(minLength: 24)
                    HStack(spacing: 10) {
                        Button(hub.t("switchHost")) { showFormWhileConnecting = true }.buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                        if showSlowConnectShortcut && showMobileTailscaleReconnectShortcut {
                            Button(hub.t("tsSlowShortcutBtn")) { openTailscaleShortcut() }.buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                        }
                    }
                    .padding(.bottom, 24)
                }.padding(.horizontal, 24).frame(maxWidth: 408).frame(maxWidth: .infinity, minHeight: geo.size.height)
            }
        }
        .task(id: isConnectingGate) {
            showSlowConnectShortcut = false
            guard isConnectingGate else { return }
            try? await Task.sleep(for: .milliseconds(2500))
            guard !Task.isCancelled, isConnectingGate else { return }
            showSlowConnectShortcut = true
        }
    }
    private var freshHeroHeader: some View {
        VStack(spacing: 16) {
            BotAvatar(id: "assistant", size: 104, color: pebbleColor, busy: submitting || lanPending != nil, interactive: true, isFocused: true)
            Text("Pebble").font(AppFont.font(.hero, weight: .bold)).foregroundStyle(p.text)
            Text(hub.t("onboardHeroSub")).font(AppFont.font(.body)).foregroundStyle(p.text2).multilineTextAlignment(.center)
        }
    }
    private var freshHeroContent: some View {
        GeometryReader { geo in
            ScrollView {
                VStack(spacing: 0) {
                    if let pending = lanPending {
                        Spacer(minLength: 24)
                        freshHeroHeader
                        Spacer(minLength: 20)
                        lanPendingCard(pending.pending, onCancel: cancelLANJoin).padding(.bottom, 16)
                    } else if let pending = invitePending {
                        Spacer(minLength: 24)
                        freshHeroHeader
                        Spacer(minLength: 20)
                        lanPendingCard(pending, onCancel: cancelPairing).padding(.bottom, 16)
                    } else if submitting {
                        Spacer(minLength: 24)
                        freshHeroHeader
                        Spacer(minLength: 20)
                        pairingStatusCard.padding(.bottom, 16).transition(reduceMotion ? .opacity : .opacity.combined(with: .scale(scale: 0.96)))
                    } else {
                        ZStack {
                            if platformSupportsQRScanner && scanning {
                                QRScannerBox(onCode: { onScanned($0) }, onMessage: { err = $0 })
                                    .frame(maxWidth: .infinity, maxHeight: .infinity)
                                    .clipShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
                                    .padding(.top, 12)
                                    .padding(.bottom, 14)
                                    .transition(.opacity)
                            } else {
                                VStack(spacing: 0) {
                                    Spacer(minLength: 24)
                                    freshHeroHeader
                                    Spacer(minLength: 20)
                                    if !suppressLANDiscovery && !lanBrowser.groups.isEmpty {
                                        lanNearbyHeroCard.padding(.bottom, 14)
                                    }
                                }
                                .frame(maxWidth: .infinity, maxHeight: .infinity)
                                .transition(.opacity)
                            }
                        }
                        .frame(maxWidth: .infinity, minHeight: 280, maxHeight: .infinity)
                        VStack(spacing: 10) {
                            if platformSupportsQRScanner {
                                Button { err = ""; withAnimation(reduceMotion ? nil : .easeInOut(duration: 0.22)) { scanning.toggle() } } label: { HStack(spacing: 8) { Image(systemName: "qrcode.viewfinder").font(AppFont.font(.cardTitle, weight: .semibold)); Text(scanning ? hub.t("collapse") : hub.t("scanConnect")).font(AppFont.font(.body, weight: .semibold)) }.frame(maxWidth: .infinity) }.buttonStyle(.borderedProminent).buttonBorderShape(.roundedRectangle(radius: 14))
                                .controlSize(platformControlSize)
                                .tint(p.accent).hubProminentForeground()
                            }
                            Button { scanning = false; withAnimation(reduceMotion ? nil : .spring(response: 0.34, dampingFraction: 0.88)) { manualOpen = true } } label: { Text(hub.t("manualPairingBtn")).font(AppFont.font(.body, weight: .medium)).frame(maxWidth: .infinity) }.buttonStyle(.bordered).buttonBorderShape(.roundedRectangle(radius: 14))
                            .controlSize(platformControlSize)
                        }
                    }
                    if !err.isEmpty { Text(err).font(AppFont.font(.secondary)).foregroundStyle(p.danger).multilineTextAlignment(.center).padding(.top, 12) } else if !infoHint.isEmpty { Text(infoHint).font(AppFont.font(.secondary)).foregroundStyle(p.sageInk).multilineTextAlignment(.center).padding(.top, 12) }
                    VStack(spacing: 6) {
                        Text(hub.t("noDesktopYet")).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                        ViewThatFits(in: .horizontal) { HStack(spacing: 4) { downloadDesktopButton; Text("·").foregroundStyle(p.mute).accessibilityHidden(true); sendToComputerLink }; VStack(spacing: 2) { downloadDesktopButton; sendToComputerLink } }.font(AppFont.font(.caption, weight: .medium)).foregroundStyle(p.text2)
                        .buttonStyle(.plain)
                    }.padding(.top, 20).padding(.bottom, 20)
                }.padding(.horizontal, 24).frame(maxWidth: 408).frame(maxWidth: .infinity, minHeight: geo.size.height)
            }
        }
    }
    private var lanNearbyHeroCard: some View {
        let groups = lanBrowser.groups; let visibleGroups = lanShowAll ? groups : Array(groups.prefix(3))
        return VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 6) { Image(systemName: "wifi").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.sageInk); Text(hub.t("lanDiscoverTitle")).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.text2); Spacer() }
            ForEach(visibleGroups) { group in
                let peer = group.primaryPeer
                HStack(spacing: 10) {
                    VStack(alignment: .leading, spacing: 2) { Text(peer.displayName).font(AppFont.font(.body, weight: .semibold)).foregroundStyle(p.text).lineLimit(1); if group.peers.count > 1 { Text(hub.t("lanPeerCount", ["n": group.peers.count])).font(AppFont.font(.caption)).foregroundStyle(p.text2) } }; Spacer()
                    Button(hub.t("lanJoinBtn")) { startLANJoin(group) }.buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground(disabled: submitting)
                    .controlSize(platformControlSize)
                    .disabled(submitting)
                }
            }
            if groups.count > 3 { Button(lanShowAll ? hub.t("lanDiscoverShowLess") : hub.t("lanDiscoverShowAll", ["n": groups.count])) { withAnimation(reduceMotion ? nil : .easeOut(duration: 0.18)) { lanShowAll.toggle() } }.buttonStyle(.borderless).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.text2).frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .center) }
        }.padding(14).frame(maxWidth: .infinity, alignment: .leading).background(p.card, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
    }
    private var pairingStatusCard: some View {
        VStack(spacing: 12) {
            ProgressView()
                .controlSize(platformInlineProgressControlSize)
            Text(hub.t("pairingInProgressTitle")).font(AppFont.font(.cardTitle, weight: .bold)).foregroundStyle(p.text)
            Text(hub.t(pairingFromScan ? "pairingInProgressDesc" : "pairingConnectingDesc")).font(AppFont.font(.secondary)).foregroundStyle(p.text2).multilineTextAlignment(.center)
            Button(hub.t("cancel")) { cancelPairing() }.buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .padding(.top, 2)
        }.padding(18).frame(maxWidth: .infinity).background(p.card, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
    }
    private func lanPendingCard(_ pending: LANJoinPending, onCancel: @escaping () -> Void) -> some View {
        VStack(spacing: 12) {
            Text(hub.t("lanJoinWaitTitle")).font(AppFont.font(.cardTitle, weight: .bold)).foregroundStyle(p.text); Text(hub.t("lanJoinWaitDesc", ["host": pending.inviterName?.isEmpty == false ? pending.inviterName! : "Pebble"])).font(AppFont.font(.secondary)).foregroundStyle(p.text2).multilineTextAlignment(.center); VStack(spacing: 4) { Text(hub.t("lanJoinCodeLabel")).font(AppFont.font(.caption)).foregroundStyle(p.text2); Text(formatSASCode(pending.sasCode)).font(AppFont.font(.hero, weight: .bold, design: .monospaced)).foregroundStyle(p.text).tracking(4) }.padding(.vertical, 12).padding(.horizontal, 20).frame(maxWidth: .infinity).background(p.s1, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            ProgressView()
                .controlSize(platformInlineProgressControlSize)
            Button(hub.t("lanJoinCancelBtn")) { onCancel() }.buttonStyle(.bordered)
            .controlSize(platformControlSize)
        }.padding(16).frame(maxWidth: .infinity).background(p.card, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
    }
    private var formContent: some View {
        let norm = normalizeAddress(address)
        return Form {
            if isGate && hub.activeServer != nil && (hub.connState == .unauthorized || hub.connState == .error) {
                Section(hub.connState == .unauthorized ? hub.t("tokenRequired") : hub.t("cantConnectHost")) {
                    Text(hub.connState == .error && !hub.connError.isEmpty ? hub.connError : hub.t("onboardDesc")).foregroundStyle(p.text2)
                    Button(hub.t("retry")) { err = ""; showFormWhileConnecting = false; Task { await hub.reconnect() } }
                    if hub.connState == .error && showMobileTailscaleReconnectShortcut {
                        Button(hub.t("tsSlowShortcutBtn")) { openTailscaleShortcut() }
                    }
                }
            }
            if let pending = invitePending { Section(hub.t("lanJoinWaitTitle")) { lanPendingCard(pending, onCancel: cancelPairing).listRowInsets(EdgeInsets()).listRowBackground(Color.clear) } } else if submitting { Section { pairingStatusCard.listRowInsets(EdgeInsets()).listRowBackground(Color.clear) } }
            if let pending = lanPending { Section(hub.t("lanJoinWaitTitle")) { lanPendingCard(pending.pending, onCancel: cancelLANJoin).listRowInsets(EdgeInsets()).listRowBackground(Color.clear) } } else if !suppressLANDiscovery && !lanBrowser.groups.isEmpty {
                Section(hub.t("lanDiscoverTitle")) {
                    ForEach(lanBrowser.groups) { group in
                        let peer = group.primaryPeer
                        HStack(spacing: 10) {
                            VStack(alignment: .leading, spacing: 2) { Text(peer.displayName).foregroundStyle(.primary).lineLimit(1); if group.peers.count > 1 { Text(hub.t("lanPeerCount", ["n": group.peers.count])).font(AppFont.font(.caption)).foregroundStyle(.secondary) } }; Spacer()
                            Button(hub.t("lanJoinBtn")) { startLANJoin(group) }.buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground(disabled: submitting)
                            .controlSize(platformControlSize)
                            .disabled(submitting)
                        }
                    }
                }
            }
            if platformSupportsQRScanner { Section { Button { err = ""; withAnimation(reduceMotion ? nil : .spring(response: 0.32, dampingFraction: 0.86)) { scanning.toggle() } } label: { Label(scanning ? hub.t("collapse") : hub.t("scanConnect"), systemImage: "qrcode.viewfinder") }.disabled(submitting); if scanning && !submitting { QRScannerBox(onCode: { onScanned($0) }, onMessage: { err = $0 }).frame(height: platformIsTouch ? 340 : 420).hubFlushFormRow() } } header: { Text(hub.t("scanPairTitle")) } footer: { Text(hub.t("scanPairDesc")) } }
            Section { HubMultilineTextEditor(text: $address, placeholder: hub.t("meshJoinInvitePh"), accessibilityLabel: hub.t("manualPairingBtn"), monospaced: true, minHeight: 88, maxHeight: 160, urlKeyboard: true); Button { pastePairingLink() } label: { Label(hub.t("pasteLinkBtn"), systemImage: "doc.on.clipboard") }; DisclosureGroup(hub.t("moreOptions"), isExpanded: $manualAdvOpen) { VStack(alignment: .leading, spacing: 10) { HubFormField(label: hub.t("labelOptional")) { TextField(hub.t("labelOptional"), text: $label, prompt: Text(hub.t("labelExamplePh"))) }; Rectangle().fill(p.s2).frame(height: 0.5); HubFormField(label: hub.t("tokenOptionalLbl")) { SecureField(hub.t("tokenOptionalLbl"), text: $token, prompt: Text(hub.t("tokenFillHint"))) } }.padding(.top, 6) } } header: { Text(hub.t("manualPairingBtn")) } footer: { Text(!infoHint.isEmpty ? infoHint : !norm.token.isEmpty ? hub.t("tokenRecognized") : hub.t("meshJoinInviteHint")).foregroundStyle((!infoHint.isEmpty || !norm.token.isEmpty) ? p.sageInk : .secondary) }; if !err.isEmpty { Section { StatusText(text: err) } }
            if !hub.servers.isEmpty {
                Section(hub.t("savedHosts")) {
                    ForEach(hub.servers) { s in
                        HStack(spacing: 8) { Button { err = ""; submitting = true; Task { await hub.selectServer(s.id) } } label: { HStack { VStack(alignment: .leading, spacing: 2) { HStack(spacing: 6) { Text(s.label).foregroundStyle(.primary); if s.id == hub.activeServerId && hub.connState == .connected && hub.isTailscale { Text("·").font(AppFont.font(.caption)).foregroundStyle(p.mute); Text(hub.t("tailscaleVia")).font(AppFont.font(.caption)).foregroundStyle(p.sageInk) } }; Text(s.address).font(AppFont.font(.secondary, design: .monospaced)).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle) }; Spacer(); if s.id == hub.activeServerId { Image(systemName: "checkmark").foregroundStyle(.tint).accessibilityLabel(hub.t("current")) } } }; Button(role: .destructive) { askRemove(s) } label: { Image(systemName: "trash").foregroundStyle(p.danger).hubTouchTarget() }.buttonStyle(.borderless).accessibilityLabel(hub.t("removeBtn")).help(hub.t("removeBtn")) }
                        .contextMenu { Button(hub.t("removeBtn"), systemImage: "trash", role: .destructive) { askRemove(s) } }
                    }
                }
            }
        }.hubForm()
    }
    private func askRemove(_ s: ServerProfile) { confirm = ConfirmItem(title: hub.t("removeBtn"), message: s.label) { await hub.removeServer(s.id) } }
    private func startLANJoin(_ group: LANMeshGroup) {
        let peer = group.primaryPeer
        err = ""; infoHint = ""; submitting = true; lanPollTask?.cancel()
        Task {
            do {
                let req = try await hub.requestMobileLANJoin(group: group)
                submitting = false
                lanPending = req
                lanPollTask = Task {
                    while !Task.isCancelled {
                        try? await Task.sleep(for: .milliseconds(350))
                        if Task.isCancelled { break }
                        do {
                            let status = try await hub.pollMobileLANJoin(pending: req.pending, nonce: req.nonce, tunnelUrl: req.tunnelUrl, matchedLink: req.matchedLink, extraFallbackLinks: req.groupLinks, label: label)
                            if status == "approved" { lanPending = nil; return }
                            if status == "rejected" || status == "expired" {
                                lanPending = nil
                                err = hub.t("lanRejectDone", ["name": peer.displayName.isEmpty ? "Pebble" : peer.displayName])
                                return
                            }
                        } catch {}
                    }
                }
            } catch {
                submitting = false
                err = errText(error, hub.t("connFailed"))
            }
        }
    }
    private func cancelLANJoin() { lanPollTask?.cancel(); lanPollTask = nil; lanPending = nil }
    private func onScanned(_ raw: String) {
        let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard isValidPairingQR(s) else { err = hub.t("invalidQr"); return }
        triggerScanSuccessHaptic(); err = ""; infoHint = ""
        let norm = normalizeAddress(s); address = norm.cleanAddress
        if !norm.token.isEmpty { token = norm.token }
        if let parsed = parseMeshInviteURI(s) {
            let localCtx = hub.currentMeshPairingNodeContext()
            let targetCtx = targetPairingNodeContext(from: parsed)
            let dir = resolvePairingDirection(local: localCtx, target: targetCtx)
            switch dir {
            case .sameMesh:
                withAnimation(reduceMotion ? nil : .easeOut(duration: 0.2)) { scanning = false }
                infoHint = hub.t("meshPairSameMesh")
                return
            case .joinTarget:
                withAnimation(reduceMotion ? nil : .easeOut(duration: 0.2)) { scanning = false; pairingFromScan = true; submitting = true }
                connect(address: s, token: norm.token.isEmpty ? token : norm.token, fromScan: true)
                return
            case .pullTarget:
                withAnimation(reduceMotion ? nil : .easeOut(duration: 0.2)) { scanning = false; pairingFromScan = true; submitting = true }
                startPullHost(parsed: parsed, fromScan: true)
                return
            case .choose:
                withAnimation(reduceMotion ? nil : .easeOut(duration: 0.2)) { scanning = false }
                pendingChoice = (raw: s, parsed: parsed, localSize: localCtx.effectiveMeshSize)
                return
            }
        }
        withAnimation(reduceMotion ? nil : .easeOut(duration: 0.2)) { scanning = false; pairingFromScan = true; submitting = true }
        connect(address: s, token: norm.token.isEmpty ? token : norm.token, fromScan: true)
    }
    private func startPullHost(parsed: MeshInviteParsed, fromScan: Bool = false, allowReplaceNonEmptyMesh: Bool = false) {
        pairingTask?.cancel(); invitePending = nil; pairingFromScan = fromScan; submitting = true; err = ""; infoHint = ""
        pairingTask = Task {
            do {
                try await hub.pullHostIntoCurrentMesh(parsed: parsed, allowReplaceNonEmptyMesh: allowReplaceNonEmptyMesh, onPending: { pending in
                    Task { @MainActor in invitePending = pending }
                })
                submitting = false; pairingFromScan = false; pairingTask = nil; invitePending = nil
                if !isGate { router.sheet = nil }
            } catch {
                if Task.isCancelled || isCancellationError(error) { return }
                submitting = false; pairingFromScan = false; pairingTask = nil; invitePending = nil
                err = errText(error, hub.t("connFailed"))
            }
        }
    }
    private func pastePairingLink() { err = ""; let raw = fastStripNewlines(fastTrimWhitespace(readClipboardString())); guard !raw.isEmpty else { infoHint = hub.t("clipboardEmpty"); return }; infoHint = ""; address = raw }; private func submit() { err = ""; guard !address.trimmingCharacters(in: .whitespaces).isEmpty else { err = hub.t("enterAddrOrScan"); return }; connect(address: address, token: token, fromScan: false) }
    private func cancelPairing() { pairingTask?.cancel(); pairingTask = nil; invitePending = nil; withAnimation(reduceMotion ? nil : .easeOut(duration: 0.18)) { submitting = false; pairingFromScan = false }; err = ""; Task { await Tunnel.stop() } }
    private func connect(address: String, token: String, fromScan: Bool = false) { pairingTask?.cancel(); invitePending = nil; pairingFromScan = fromScan; submitting = true; let norm = normalizeAddress(address); pairingTask = Task { do { if norm.isInvite { try await hub.joinMeshViaInvite(rawInvite: address, label: label, onPending: { pending in Task { @MainActor in invitePending = pending } }) } else { try await hub.addAndConnectServer(label: label, address: address, token: token, standbyAddress: "", standbyToken: "") } } catch { if Task.isCancelled || isCancellationError(error) { return }; submitting = false; pairingFromScan = false; pairingTask = nil; invitePending = nil; err = errText(error, hub.t("connFailed")) } } }; private var downloadDesktopButton: some View { Button { openExternalURL(desktopDownloadURL) } label: { Text(hub.t("downloadDesktop")).frame(minHeight: platformMinHitTarget).padding(.horizontal, 8).contentShape(Rectangle()) } }; private var sendToComputerLink: some View { ShareLink(item: desktopDownloadURL) { Text(hub.t("sendToComputer")).frame(minHeight: platformMinHitTarget).padding(.horizontal, 8).contentShape(Rectangle()) } }
}
