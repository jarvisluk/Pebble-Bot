import SwiftUI

struct SettingsNetworkTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p

    @Binding var error: String
    @Binding var saved: String
    @Binding var confirm: ConfirmItem?

    @State private var tcTokenIn = ""
    @State private var tcTokenVal = ""
    @State private var tcTokenShow = false

    @State private var tsAdvOpen = false
    @State private var tsHostnameIn = ""
    @State private var tsAuthKeyIn = ""
    @State private var tsControlUrlIn = ""
    @State private var busy = ""
    @State private var copyFeedbackSeq = 0
    @State private var selectionFeedbackSeq = 0
    @State private var meshPeers: [MeshPeerItem] = []
    @State private var harnessScope = "all"
    @State private var meshInvite: MeshInviteRecord?
    @State private var meshInviteQRData: Data?
    @State private var meshInviteBusy = false
    @State private var meshInviteNow = Date()
    @State private var meshInvitePairedName = ""
    @ScaledMetric(relativeTo: .caption) private var dotSize: CGFloat = 8

    private var hostColor: Color {
        switch hub.connState {
        case .connected: return hub.online ? p.sageInk : p.busyInk
        case .connecting: return p.busyInk
        case .unauthorized, .error: return p.danger
        case .idle: return p.mute
        }
    }

    private var hostText: String {
        if let managed = platformManagedHostLabel(hub: hub) {
            return managed
        }
        guard let s = hub.activeServer else { return hub.t("disconnected") }
        switch hub.connState {
        case .connecting: return "\(s.label) · \(hub.t("connectingShort"))"
        case .unauthorized: return "\(s.label) · \(hub.t("needsToken"))"
        case .error: return "\(s.label) · \(hub.t("connLost"))"
        case .connected: return hub.online ? s.label : "\(s.label) · \(hub.t("reconnecting"))"
        case .idle: return hub.t("disconnected")
        }
    }

    private var mobileTailscaleText: String {
        guard let t = hub.mobileTailscale else { return hub.t("tsNotBound") }
        switch t.state {
        case "running": return t.tailnet ?? hub.t("tailcatReady")
        case "starting": return hub.t("tsBinding")
        case "needs_login": return hub.t("tsNeedsLogin")
        case "disabled": return hub.t("tsNotBound")
        default: return (t.error ?? "").isEmpty ? hub.t("tailcatErr") : t.error!
        }
    }

    private var tailcatStatusView: (text: String, color: Color) {
        guard let t = hub.tailcat else { return (hub.t("tailcatUnknown"), .secondary) }
        switch t.state {
        case "ready": return (hub.t("tailcatReady"), p.sageInk)
        case "connecting": return (hub.t("tailcatConnecting"), p.busyInk)
        case "disabled": return (hub.t("tailcatDisabled"), .secondary)
        default: return ((t.error ?? "").isEmpty ? hub.t("tailcatErr") : t.error!, p.danger)
        }
    }

    private var hostTailscaleStatusView: (text: String, color: Color) {
        guard let t = hub.hostTailscale else { return (hub.t("tailcatUnknown"), .secondary) }
        switch t.state {
        case "running": return (t.tailnet ?? hub.t("tailcatReady"), p.sageInk)
        case "starting": return (hub.t("tsBinding"), p.busyInk)
        case "needs_login": return (hub.t("tsNeedsLogin"), p.busyInk)
        case "disabled": return (hub.t("tailcatDisabled"), .secondary)
        default: return ((t.error ?? "").isEmpty ? hub.t("tailcatErr") : t.error!, p.danger)
        }
    }

    private var tcFooterText: String {
        let st = hub.tailcat?.state ?? "disabled"
        let envRef = hub.tailcat?.tokenEnvRef ?? ""
        switch st {
        case "ready": return hub.t(envRef.isEmpty ? "remoteHelpReady" : "remoteHelpEnvReady")
        case "connecting": return hub.t("remoteHelpConnecting")
        case "error": return (hub.tailcat?.error ?? "").isEmpty ? hub.t("tailcatErr") : hub.tailcat!.error!
        default: return hub.t("remoteHelpOff")
        }
    }

    private var tsFooterText: String {
        let st = hub.hostTailscale?.state ?? "disabled"
        switch st {
        case "running": return hub.t("tsHelpReady", ["tailnet": hub.hostTailscale?.tailnet ?? "Tailscale"])
        case "needs_login": return hub.t("tsHelpLogin")
        case "starting": return hub.t("tsHelpStarting")
        case "error": return (hub.hostTailscale?.error ?? "").isEmpty ? hub.t("tailcatErr") : hub.hostTailscale!.error!
        default: return hub.t("tsHelpOff")
        }
    }

    var body: some View {
        DevicesMatrixCard(
            saved: $saved,
            error: $error,
            onPeersUpdated: { peers in
                meshPeers = peers
            },
            onManageHarnesses: { peerId in
                harnessScope = peerId
            }
        )
        DeviceHarnessesSection(
            peers: meshPeers,
            selectedScope: $harnessScope,
            saved: $saved,
            error: $error
        )
        SettingsIntranetSection(
            peers: meshPeers,
            saved: $saved,
            error: $error
        )
        connectionOrManagedSection
        meshInviteSection
        tailcatPairingSection
        hostTailscaleSection
            .task(id: "\(hub.activeServerId ?? "")|\(hub.authToken)") {
                tcTokenVal = ""
                tcTokenShow = false
                await loadAll()
            }
            .task(id: "\(hub.tailcat?.state ?? "")|\(hub.tailcat?.link ?? "")") {
                if hub.tailcat?.state == "ready",
                   let inv = meshInvite,
                   !inv.effectiveChannels.contains("tailcat"),
                   !meshInviteBusy {
                    await ensureMeshInvite(forceNew: true)
                }
            }
            .task(id: meshInvite?.id ?? "") {
                guard meshInvite != nil else { return }
                while !Task.isCancelled {
                    meshInviteNow = Date()
                    try? await Task.sleep(for: .seconds(1))
                }
            }
            .onChange(of: hub.lastMeshInviteUsed?.joinedAt ?? "") { _, _ in
                guard let ev = hub.lastMeshInviteUsed else { return }
                let displayName = ev.deviceName.trimmingCharacters(in: .whitespacesAndNewlines)
                meshInvitePairedName = displayName.isEmpty ? "Device" : displayName
                if var inv = meshInvite, inv.id == ev.inviteId {
                    if ev.exhausted || ev.remainingUses <= 0 {
                        Task { await ensureMeshInvite(forceNew: true) }
                    } else {
                        inv.usedCount = ev.usedCount
                        if ev.maxUses > 0 { inv.maxUses = ev.maxUses }
                        meshInvite = inv
                    }
                }
            }
            .task(id: "poll|\(hub.tailcat?.state ?? "")|\(hub.hostTailscale?.state ?? "")") {
                let tcBusy = hub.tailcat?.state == "connecting"
                let tsBusy = hub.hostTailscale?.state == "starting" || hub.hostTailscale?.state == "needs_login"
                guard tcBusy || tsBusy else { return }
                while !Task.isCancelled {
                    try? await Task.sleep(for: .milliseconds(1500))
                    if Task.isCancelled { break }
                    if tcBusy { _ = try? await hub.refreshTailcat() }
                    if tsBusy { _ = try? await hub.refreshHostTailscale() }
                }
            }
            .sensoryFeedback(.success, trigger: copyFeedbackSeq)
            .sensoryFeedback(.selection, trigger: selectionFeedbackSeq)
    }

    @ViewBuilder
    private var connectionOrManagedSection: some View {
        if hub.managedMode {
            PlatformDesktopHostModeSection()
        } else {
            Section(hub.t("currentMobileConn")) {
                if let s = hub.activeServer {
                    Button {
                        router.sheet = .connect(scan: false)
                    } label: {
                        HStack(spacing: 8) {
                            Circle().fill(hostColor).frame(width: dotSize, height: dotSize).accessibilityHidden(true)
                            Text(hostText).foregroundStyle(p.text).lineLimit(1)
                            Spacer()
                            Text(hub.t("switchHost")).foregroundStyle(p.mute)
                        }
                    }
                    LabeledContent(hub.t("connAddr")) {
                        Text(s.address)
                            .font(AppFont.font(.secondary, design: .monospaced))
                            .lineLimit(1)
                            .truncationMode(.middle)
                    }
                    HStack(spacing: 6) {
                        StatusIndicator(
                            text: hub.online ? hub.t("streamConnected") : hub.t("reconnecting"),
                            color: hub.online ? p.sageInk : p.mute
                        )
                        Text("·")
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                        Text(hub.isTailscale ? hub.t("tailscaleE2E") : hub.isTailcat ? hub.t("tailcatE2E") : hub.t("httpLan"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.text2)
                            .lineLimit(1)
                    }
                    if hub.isClientOutdated {
                        Text(hub.t(hub.isClientUpgradeRequired ? "clientUpgradeRequired" : "clientUpdateHint"))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(hub.isClientUpgradeRequired ? p.pinkInk : .secondary)
                    }
                } else {
                    Text(hub.t("notConnectedHost")).foregroundStyle(.secondary)
                    Button(hub.t("manageConn")) { router.sheet = .connect(scan: false) }
                }

                LabeledContent(hub.t("tsMobileStatus")) {
                    Text(mobileTailscaleText)
                        .foregroundStyle(hub.mobileTailscale?.state == "running" ? p.sageInk : .secondary)
                }

                if hub.activeServer != nil {
                    Button {
                        router.openDesktop(StageStateOps.resolveTakeoverTarget(takeover: hub.takeovers.first), botId: hub.takeovers.first?.botId)
                    } label: {
                        Label(
                            hub.takeovers.isEmpty ? hub.t("openHostDesktop") : "\(hub.t("openHostDesktop")) (\(hub.takeovers.count))",
                            systemImage: "display"
                        )
                    }
                }
            }
        }
    }

    @ViewBuilder
    private var meshInviteSection: some View {
        if hub.isConnected {
            let tcState = hub.tailcat?.state ?? "disabled"
            let inv = meshInvite
            let remainingSec: Int = {
                guard let exp = inv?.expiresAtDate else { return 0 }
                return max(0, Int(exp.timeIntervalSince(meshInviteNow).rounded(.down)))
            }()
            let isExpired = inv != nil && inv?.expiresAtDate != nil && remainingSec <= 0

            Section {
                if let inv {
                    qrCardView(meshInviteQRData)

                    FlowLayout(spacing: 6) {
                        ForEach(inv.effectiveChannels, id: \.self) { ch in
                            let (label, bg, fg): (String, Color, Color) = {
                                switch ch {
                                case "tailcat": return (hub.t("meshInviteChannelTailcat"), p.sage, p.sageInk)
                                case "relay": return (hub.t("meshInviteChannelRelay"), p.s2, p.text2)
                                default: return (hub.t("meshInviteChannelLan"), p.s2, p.text2)
                                }
                            }()
                            Tag(text: label, bg: bg, fg: fg)
                        }
                        if isExpired {
                            Tag(text: hub.t("meshInviteExpired"), bg: p.s2, fg: p.danger)
                        } else if inv.expiresAtDate != nil {
                            let mins = remainingSec / 60
                            let secs = remainingSec % 60
                            let timeStr = String(format: "%d:%02d", mins, secs)
                            Tag(
                                text: hub.t("meshInviteCountdown", ["time": timeStr, "left": "\(inv.remainingUses)"]),
                                bg: p.s2,
                                fg: p.text2
                            )
                        }
                    }

                    if !meshInvitePairedName.isEmpty {
                        HStack(spacing: 6) {
                            Image(systemName: "checkmark.circle.fill")
                                .foregroundStyle(p.sageInk)
                                .accessibilityHidden(true)
                            Text(hub.t("meshInviteJoinedBanner", ["name": meshInvitePairedName]))
                                .font(AppFont.font(.secondary, weight: .medium))
                                .foregroundStyle(p.sageInk)
                        }
                        .padding(.horizontal, 10)
                        .padding(.vertical, 6)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .background(p.sage, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    }

                    if !inv.effectiveChannels.contains("tailcat") && tcState != "ready" && tcState != "connecting" {
                        VStack(alignment: .leading, spacing: 6) {
                            Text(hub.t("meshInviteLanOnlyHint"))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(.secondary)
                            Button(hub.t("meshInviteEnableRemote")) {
                                selectionFeedbackSeq += 1
                                run("tc:toggle", "opFailed") {
                                    var body: [String: Any] = ["enabled": true]
                                    let tok = tcTokenIn.trimmingCharacters(in: .whitespacesAndNewlines)
                                    if !tok.isEmpty { body["apiToken"] = tok }
                                    let res = try await hub.setTailcat(body)
                                    tcTokenIn = ""
                                    if let issued = res.apiToken, !issued.isEmpty {
                                        tcTokenVal = issued
                                        tcTokenShow = true
                                    }
                                    return nil
                                }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(busy == "tc:toggle")
                        }
                    }

                    Text(inv.uri)
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(.secondary)
                        .lineLimit(2)
                        .truncationMode(.middle)
                    HStack(spacing: 10) {
                        Button(hub.t("meshInviteCopy")) {
                            copyToClipboard(inv.uri)
                            copyFeedbackSeq += 1
                            saved = hub.t("meshInviteCopied")
                        }
                        .buttonStyle(.borderedProminent)
                        .tint(p.accent)
                        .hubProminentForeground()
                        .controlSize(platformControlSize)
                        Button(hub.t("meshInviteRefresh")) {
                            Task { await ensureMeshInvite(forceNew: true) }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(meshInviteBusy)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                } else {
                    Button {
                        Task { await ensureMeshInvite(forceNew: false) }
                    } label: {
                        HStack(spacing: 8) {
                            if meshInviteBusy {
                                ProgressView().controlSize(platformInlineProgressControlSize)
                            }
                            Text(hub.t("meshInviteGenerate"))
                        }
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground(disabled: meshInviteBusy)
                    .controlSize(platformControlSize)
                    .disabled(meshInviteBusy)
                }
            } header: {
                Text(hub.t("meshInviteTitle"))
            } footer: {
                Text(hub.t("meshInviteSub"))
            }
        }
    }

    private func ensureMeshInvite(forceNew: Bool) async {
        meshInviteBusy = true
        error = ""
        defer { meshInviteBusy = false }
        do {
            let requireTailcat = hub.tailcat?.state == "ready"
            let inv: MeshInviteRecord
            if forceNew {
                inv = try await hub.createMeshInvite()
            } else {
                inv = try await hub.ensureActiveMeshInvite(requireTailcat: requireTailcat)
            }
            meshInvite = inv
            meshInviteNow = Date()
            meshInviteQRData = await hub.fetchMeshInviteQRData(inv)
        } catch {
            self.error = errText(error, hub.t("opFailed"))
        }
    }

    @ViewBuilder
    private func qrCardView(_ data: Data?) -> some View {
        HStack {
            Spacer()
            ZStack {
                if let data, let img = PlatformImage(data: data) {
                    Image(platform: img)
                        .interpolation(.none)
                        .resizable()
                        .scaledToFit()
                } else {
                    ProgressView()
                }
            }
            .frame(width: 164, height: 164)
            .padding(10)
            .background(Color.white, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            .overlay(
                RoundedRectangle(cornerRadius: 14, style: .continuous)
                    .stroke(p.s2, lineWidth: 1)
            )
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(hub.t("scanPairTitle"))
            Spacer()
        }
        .padding(.vertical, 4)
    }

    private func toggleTokenReveal() {
        if tcTokenShow {
            tcTokenShow = false
        } else if !tcTokenVal.isEmpty {
            tcTokenShow = true
        } else {
            run("tc:reveal", "opFailed") {
                let tok = try await hub.revealTailcatToken()
                tcTokenVal = tok
                tcTokenShow = !tok.isEmpty
                return nil
            }
        }
    }

    private func copyFullPairingLink(_ baseLink: String, busyKey: String) {
        run(busyKey, "opFailed") {
            let tok = tcTokenVal.isEmpty ? try await hub.revealTailcatToken() : tcTokenVal
            if !tok.isEmpty { tcTokenVal = tok }
            guard let full = buildPairingLink(baseLink, token: tok) else {
                throw HubError(message: hub.t("copyPairLinkNoToken"))
            }
            copyToClipboard(full)
            copyFeedbackSeq += 1
            return hub.t("pairLinkCopied")
        }
    }

    @ViewBuilder
    private func pairingLinkBlock(baseLink: String, hasToken: Bool, envRef: String, busyKey: String) -> some View {
        let canIncludeToken = hasToken && envRef.isEmpty
        let revealed = canIncludeToken && tcTokenShow ? buildPairingLink(baseLink, token: tcTokenVal) : nil
        VStack(alignment: .leading, spacing: 8) {
            FlowLayout(spacing: 8) {
                Text(hub.t(canIncludeToken ? "pairingLinkTitle" : "tunnelAddressTitle"))
                    .font(AppFont.font(.body, weight: .semibold))
                    .foregroundStyle(p.text)
                Tag(
                    text: hub.t(canIncludeToken ? "pairingLinkWithToken" : "pairingLinkNoToken"),
                    bg: canIncludeToken ? p.sage : p.s2,
                    fg: canIncludeToken ? p.sageInk : p.text2
                )
            }

            if canIncludeToken {
                if let full = revealed {
                    Text(full)
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.text2)
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading)
                } else {
                    Text(maskedPairingLink(baseLink))
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.text2)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }

                FlowLayout(spacing: 8) {
                    Button(tcTokenShow ? hub.t("hide") : hub.t("show")) {
                        selectionFeedbackSeq += 1
                        toggleTokenReveal()
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(busy == "tc:reveal")

                    Button(hub.t("copyPairLink")) {
                        copyFullPairingLink(baseLink, busyKey: busyKey)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground(disabled: busy == busyKey)
                    .controlSize(platformControlSize)
                    .disabled(busy == busyKey)
                }
            } else {
                Text(stripLinkFragment(baseLink))
                    .font(AppFont.font(.caption, design: .monospaced))
                    .foregroundStyle(p.text2)
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)

                Text(!envRef.isEmpty ? hub.t("pairingLinkEnvNote", ["ref": envRef]) : hub.t("pairingLinkNoTokenNote"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(.secondary)
            }
        }
    }

    private var tailcatPairingSection: some View {
        let tc = tailcatStatusView
        let state = hub.tailcat?.state ?? "disabled"
        let isOn = state == "ready" || state == "connecting"
        let isErr = state != "ready" && state != "connecting" && state != "disabled" && hub.tailcat != nil
        let hasTok = hub.tailcat?.hasToken == true
        let envRef = hub.tailcat?.tokenEnvRef ?? ""

        return Section {
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 8) {
                    Text(hub.t("tunnelState"))
                    if !isErr {
                        Text("·").foregroundStyle(.secondary)
                        Text(tc.text).foregroundStyle(tc.color).lineLimit(1)
                    }
                    Spacer()
                    if busy == "tc:toggle" {
                        ProgressView().controlSize(platformInlineProgressControlSize)
                    }
                    Toggle("", isOn: Binding(
                        get: { isOn },
                        set: { next in
                            selectionFeedbackSeq += 1
                            if next {
                                run("tc:toggle", "opFailed") {
                                    var body: [String: Any] = ["enabled": true]
                                    let tok = tcTokenIn.trimmingCharacters(in: .whitespacesAndNewlines)
                                    if !tok.isEmpty { body["apiToken"] = tok }
                                    let res = try await hub.setTailcat(body)
                                    tcTokenIn = ""
                                    if let issued = res.apiToken, !issued.isEmpty {
                                        tcTokenVal = issued
                                        tcTokenShow = true
                                    }
                                    return nil
                                }
                            } else {
                                confirm = ConfirmItem(title: hub.t("remoteDisableTitle"), message: hub.t("remoteDisableDesc")) {
                                    run("tc:toggle", "opFailed") {
                                        _ = try await hub.setTailcat(["enabled": false])
                                        return nil
                                    }
                                }
                            }
                        }
                    ))
                    .labelsHidden()
                    .toggleStyle(.switch)
                    .tint(p.sageInk)
                    .controlSize(platformSwitchControlSize)
                    .disabled(busy == "tc:toggle")
                    .accessibilityLabel(hub.t("hostRemoteAccess"))
                }
                if isErr {
                    Text(tc.text)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(tc.color)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }

            if state == "ready" {
                if let link = hub.tailcat?.link, !link.isEmpty {
                    pairingLinkBlock(baseLink: link, hasToken: hasTok, envRef: envRef, busyKey: "tc:copyLink")
                }
            }

            if !isOn && !hasTok {
                SecureField(hub.t("accessTokenOptional"), text: $tcTokenIn, prompt: Text(hub.t("accessTokenPh")))
                    .monoInput()
                    .frame(minHeight: platformMinHitTarget)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 6)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            }

            if hasTok {
                VStack(alignment: .leading, spacing: 8) {
                    Text(envRef.isEmpty ? hub.t("accessTokenReusable") : hub.t("accessTokenEnv"))

                    if !envRef.isEmpty {
                        Text(hub.t("accessTokenEnvHint", ["ref": envRef]))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(.secondary)
                    } else {
                        Text(tcTokenShow && !tcTokenVal.isEmpty ? tcTokenVal : String(repeating: "•", count: 24))
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.text2)
                            .textSelection(.enabled)
                        Text(hub.t("accessTokenStandaloneHint"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(.secondary)

                        FlowLayout(spacing: 8) {
                            Button(tcTokenShow ? hub.t("hide") : hub.t("show")) {
                                selectionFeedbackSeq += 1
                                toggleTokenReveal()
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(busy == "tc:reveal")

                            Button(hub.t("copy")) {
                                run("tc:copy", "opFailed") {
                                    let tok = tcTokenVal.isEmpty ? try await hub.revealTailcatToken() : tcTokenVal
                                    tcTokenVal = tok
                                    if !tok.isEmpty {
                                        copyToClipboard(tok)
                                        copyFeedbackSeq += 1
                                        return hub.t("tokenCopied")
                                    }
                                    return nil
                                }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(busy == "tc:copy")

                            Button(hub.t("resetToken"), role: .destructive) {
                                confirm = ConfirmItem(title: hub.t("resetTokenTitle"), message: hub.t("resetTokenDesc")) {
                                    run("tc:reset", "opFailed") {
                                        let res = try await hub.setTailcat(["resetToken": true])
                                        if let issued = res.apiToken, !issued.isEmpty {
                                            tcTokenVal = issued
                                            tcTokenShow = true
                                        } else {
                                            tcTokenVal = ""
                                            tcTokenShow = false
                                        }
                                        return hub.t("tokenResetToast")
                                    }
                                }
                            }
                            .buttonStyle(.bordered)
                            .controlSize(platformControlSize)
                            .disabled(busy == "tc:reset")
                        }
                    }
                }
            }
        } header: {
            Text(hub.t("hostRemoteAccess"))
        } footer: {
            Text(tcFooterText)
        }
    }

    private var hostTailscaleSection: some View {
        let ts = hostTailscaleStatusView
        let state = hub.hostTailscale?.state ?? "disabled"
        let isOn = state == "running" || state == "starting" || state == "needs_login"
        let isErr = !isOn && state != "disabled" && hub.hostTailscale != nil
        let authEnv = hub.hostTailscale?.authKeyEnvRef ?? ""

        return Section {
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 8) {
                    Text(hub.t("tsNetwork"))
                    if !isErr {
                        Text("·").foregroundStyle(.secondary)
                        Text(ts.text).foregroundStyle(ts.color).lineLimit(1)
                    }
                    Spacer()
                    if busy == "ts:toggle" {
                        ProgressView().controlSize(platformInlineProgressControlSize)
                    }
                    Toggle("", isOn: Binding(
                        get: { isOn },
                        set: { next in
                            selectionFeedbackSeq += 1
                            if next {
                                run("ts:toggle", "opFailed") {
                                    var body: [String: Any] = ["enabled": true]
                                    let hn = tsHostnameIn.trimmingCharacters(in: .whitespacesAndNewlines)
                                    let cu = tsControlUrlIn.trimmingCharacters(in: .whitespacesAndNewlines)
                                    let ak = tsAuthKeyIn.trimmingCharacters(in: .whitespacesAndNewlines)
                                    let tok = tcTokenIn.trimmingCharacters(in: .whitespacesAndNewlines)
                                    if !hn.isEmpty { body["hostname"] = hn }
                                    if !cu.isEmpty { body["controlUrl"] = cu }
                                    if !ak.isEmpty { body["authKey"] = ak }
                                    if !tok.isEmpty { body["apiToken"] = tok }
                                    let res = try await hub.setHostTailscale(body)
                                    tsAuthKeyIn = ""
                                    if let issued = res.apiToken, !issued.isEmpty {
                                        tcTokenVal = issued
                                        tcTokenShow = true
                                    }
                                    return nil
                                }
                            } else {
                                run("ts:toggle", "opFailed") {
                                    _ = try await hub.setHostTailscale(["enabled": false])
                                    return nil
                                }
                            }
                        }
                    ))
                    .labelsHidden()
                    .toggleStyle(.switch)
                    .tint(p.sageInk)
                    .controlSize(platformSwitchControlSize)
                    .disabled(busy == "ts:toggle")
                    .accessibilityLabel(hub.t("tsHostStatus"))
                }
                if isErr {
                    Text(ts.text)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(ts.color)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }

            if state == "needs_login", let auth = hub.hostTailscale?.authUrl, !auth.isEmpty {
                FlowLayout(spacing: 8) {
                    if let url = validatedExternalWebURL(auth) {
                        Button(hub.t("tsOpenLogin")) { openExternalURL(url) }
                            .buttonStyle(.borderedProminent)
                            .tint(p.accent)
                            .hubProminentForeground()
                            .controlSize(platformControlSize)
                    }
                    Button(hub.t("tsCopyLoginUrl")) {
                        copyToClipboard(auth)
                        copyFeedbackSeq += 1
                        saved = hub.t("tsLoginUrlCopied")
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                }
            }

            if state == "running" {
                let hostDesc = hub.hostTailscale?.dnsName?.isEmpty == false ? hub.hostTailscale?.dnsName : hub.hostTailscale?.ip
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 8) {
                        if let hostDesc, !hostDesc.isEmpty {
                            let suffix = (hub.hostTailscale?.dnsName?.isEmpty == false && !(hub.hostTailscale?.ip ?? "").isEmpty) ? " (\(hub.hostTailscale!.ip!))" : ""
                            Text(hostDesc + suffix)
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(.secondary)
                                .textSelection(.enabled)
                        }
                        Spacer()
                        Button(hub.t("tsLogout"), role: .destructive) {
                            confirm = ConfirmItem(title: hub.t("tsLogoutTitle"), message: hub.t("tsLogoutDesc")) {
                                run("ts:logout", "opFailed") {
                                    _ = try await hub.setHostTailscale(["logout": true])
                                    return nil
                                }
                            }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(busy == "ts:logout")
                    }
                    VStack(alignment: .leading, spacing: 8) {
                        if let hostDesc, !hostDesc.isEmpty {
                            let suffix = (hub.hostTailscale?.dnsName?.isEmpty == false && !(hub.hostTailscale?.ip ?? "").isEmpty) ? " (\(hub.hostTailscale!.ip!))" : ""
                            Text(hostDesc + suffix)
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(.secondary)
                                .textSelection(.enabled)
                        }
                        Button(hub.t("tsLogout"), role: .destructive) {
                            confirm = ConfirmItem(title: hub.t("tsLogoutTitle"), message: hub.t("tsLogoutDesc")) {
                                run("ts:logout", "opFailed") {
                                    _ = try await hub.setHostTailscale(["logout": true])
                                    return nil
                                }
                            }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(busy == "ts:logout")
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }
                if let link = hub.hostTailscale?.link, !link.isEmpty {
                    pairingLinkBlock(
                        baseLink: link,
                        hasToken: (hub.hostTailscale?.hasToken ?? hub.tailcat?.hasToken) == true,
                        envRef: hub.hostTailscale?.tokenEnvRef ?? hub.tailcat?.tokenEnvRef ?? "",
                        busyKey: "ts:copyLink"
                    )
                }
            }

            DisclosureGroup(hub.t("tsAdvanced"), isExpanded: $tsAdvOpen) {
                VStack(alignment: .leading, spacing: 10) {
                    HubFormField(label: hub.t("tsHostname")) {
                        TextField(hub.t("tsHostname"), text: $tsHostnameIn, prompt: Text(hub.t("tsHostnamePh")))
                            .monoInput()
                            .frame(minHeight: platformMinHitTarget)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 6)
                            .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    }
                    HubFormField(label: hub.t("tsAuthKeyLabel")) {
                        SecureField(hub.t("tsAuthKeyLabel"), text: $tsAuthKeyIn, prompt: Text(hub.t("tsAuthKeyPh")))
                            .monoInput()
                            .frame(minHeight: platformMinHitTarget)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 6)
                            .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                            .disabled(!authEnv.isEmpty)
                    }
                    HubFormField(label: hub.t("tsControlUrlLabel")) {
                        TextField(hub.t("tsControlUrlLabel"), text: $tsControlUrlIn, prompt: Text(hub.t("tsControlUrlPh")))
                            .monoInput()
                            .urlKeyboard()
                            .frame(minHeight: platformMinHitTarget)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 6)
                            .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    }
                }
                .padding(.top, 8)
            }
        } header: {
            Text(hub.t("tsHostStatus"))
        } footer: {
            Text(tsFooterText)
        }
    }

    private func loadAll() async {
        await hub.refreshMobileTailscale(includePeers: false)
        guard hub.isConnected else { return }
        async let s: SettingsData? = try? hub.loadSettings()
        async let m: MeshStatus? = try? hub.refreshMeshStatus()
        async let tc: Void? = try? hub.refreshTailcat()
        async let ht: Void? = try? hub.refreshHostTailscale()
        _ = await (s, m, tc, ht)
        if tsHostnameIn.isEmpty, let hn = hub.hostTailscale?.hostname, !hn.isEmpty { tsHostnameIn = hn }
        if tsControlUrlIn.isEmpty, let cu = hub.hostTailscale?.controlUrl, !cu.isEmpty { tsControlUrlIn = cu }
        if meshInvite == nil && !meshInviteBusy {
            await ensureMeshInvite(forceNew: false)
        }
    }

    private func run(_ key: String, _ fail: String, _ op: @escaping () async throws -> String?) {
        error = ""
        saved = ""
        busy = key
        Task {
            do {
                if let msg = try await op() { saved = msg }
            } catch {
                self.error = errText(error, hub.t(fail))
            }
            busy = ""
        }
    }
}
