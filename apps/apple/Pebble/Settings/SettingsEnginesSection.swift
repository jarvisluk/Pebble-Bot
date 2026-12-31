import SwiftUI
private enum CustomAcpSheetMode: Identifiable {
    case add
    case edit(CustomHarnessConfig)
    var id: String {
        switch self {
        case .add: return "add"
        case .edit(let item): return "edit:\(item.id)"
        }
    }
}

struct DeviceHarnessesSection: View {
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.palette) private var p; let peers: [MeshPeerItem]; @Binding var selectedScope: String; @Binding var saved: String; @Binding var error: String; var showCustomAcp: Bool = false; var hideScopePicker: Bool = true; @State private var remoteHarnesses: [HarnessInfo]? = nil; @State private var loadingPeer = false; @State private var peerErr = ""; @State private var moreEnginesOpen = false; @State private var expandedInstall: Set<String> = []; @State private var installTasks: [String: SetupTaskStatus] = [:]; @State private var loginTasks: [String: SetupTaskStatus] = [:]; @State private var batchTasks: [String: BatchHarnessInstallStatus] = [:]; @State private var pollTasks: [String: Task<Void, Never>] = [:]; @State private var copiedKey = ""; @State private var rechecking = false; @State private var copyFeedbackSeq = 0; @ScaledMetric(relativeTo: .caption) private var engineDotSize: CGFloat = 7
    private var execPeers: [MeshPeerItem] { peers.filter { $0.scheduleMode != "client_only" } }; private var onlineExecPeers: [MeshPeerItem] { execPeers.filter { $0.online } }; private var manageableOnlinePeers: [MeshPeerItem] { execPeers.filter { $0.online && ($0.isSelf || $0.sourceKind == "host") } }; private var isMultiDevice: Bool { execPeers.count >= 2 }; private var effectiveScope: String { if hideScopePicker && !selectedScope.isEmpty && selectedScope != "all" { return selectedScope }; if !isMultiDevice { return execPeers.first?.id ?? "self" }; if selectedScope == "all" { return "all" }; if execPeers.contains(where: { $0.id == selectedScope }) { return selectedScope }; return "all" }; private var activePeer: MeshPeerItem? { effectiveScope == "all" ? nil : execPeers.first { $0.id == effectiveScope } }; private var isRemotePeer: Bool { guard let peer = activePeer else { return false }; return !peer.isSelf }; private var remoteUnsupported: Bool { isRemotePeer && activePeer?.sourceKind != "host" }; private var remoteOffline: Bool { isRemotePeer && activePeer?.online == false }
    private var canOpenPeerDesktop: Bool { guard isRemotePeer, let peer = activePeer, let target = peer.desktopTarget, !target.isEmpty else { return false }; return peer.online && (peer.allowPeerControl ?? false) }; private var baseHarnesses: [HarnessInfo] { settingsHarnessList(from: hub) }; private var activeSingleHarnesses: [HarnessInfo] { if !isRemotePeer { return baseHarnesses }; if let remoteHarnesses { return remoteHarnesses }; guard let peer = activePeer else { return [] }; let known = Set((peer.harnesses ?? []).map { $0.lowercased() }); return baseHarnesses.map { h in var copy = h; let isInst = known.contains(h.id.lowercased()); copy.installed = isInst; copy.authStatus = isInst ? "ready" : "unknown"; return copy } }; private var scopeOptions: [(String, String)] { var opts: [(String, String)] = [("all", hub.t("engineAllDevicesScope", ["n": onlineExecPeers.count]))]; for peer in execPeers { let label = peer.online ? peer.name : "\(peer.name) (\(hub.t("offline")))"; opts.append((peer.id, label)) }; return opts }
    private func taskMapKey(_ scope: String, _ id: String) -> String { "\(scope):\(id)" }; private func otherReadyPeerNames(for harnessId: String) -> [String] { guard let base = baseHarnesses.first(where: { $0.id == harnessId }) else { return [] }; return (base.meshReadyPeers ?? []).filter { peer in guard peer.online else { return false }; if !isRemotePeer && peer.isSelf == true { return false }; if let activePeer, peer.id.lowercased() == activePeer.id.lowercased() { return false }; return true }.map(\.name) }; private func batchStateLabel(_ state: String) -> String { switch state { case "running": return hub.t("engineInstalling"); case "done": return hub.t("engineStateDone"); case "already_installed": return hub.t("engineStateAlreadyInstalled"); case "offline": return hub.t("engineStateOffline"); case "unsupported": return hub.t("engineStateUnsupported"); case "error": return hub.t("failed"); default: return state } }
    @ViewBuilder private var recheckHeaderButton: some View {
        Button { recheckEnvironment() } label: {
            HubLoadingLabel(loading: rechecking) { Text(hub.t("enginesRecheck")).hubTouchTarget() }
        }.buttonStyle(.borderless).font(AppFont.font(.secondary)).textCase(nil).disabled(rechecking || remoteOffline)
    }
    var body: some View {
        Section {
            if isMultiDevice && !hideScopePicker { HubMenuPicker(title: hub.t("engineTargetDeviceLabel"), selection: Binding(get: { effectiveScope }, set: { selectedScope = $0 }), options: scopeOptions, fallbackLabel: hub.t("engineAllDevicesScope", ["n": onlineExecPeers.count])) }
            if remoteOffline { Text(hub.t("engineDeviceOfflineHint")).font(AppFont.font(.caption)).foregroundStyle(.secondary) } else if remoteUnsupported { Text(hub.t("engineDeviceUnsupportedHint")).font(AppFont.font(.caption)).foregroundStyle(.secondary) }
            if !peerErr.isEmpty { Text(peerErr).font(AppFont.font(.caption)).foregroundStyle(p.danger) }
            if loadingPeer {
                HStack(spacing: 8) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Text(hub.t("loading")).font(AppFont.font(.secondary)).foregroundStyle(.secondary)
                }
            } else if effectiveScope == "all" { allDevicesContent } else { singleDeviceContent }
        } header: {
            HStack {
                Text(hub.t("enginesTitle"))
                Spacer()
                recheckHeaderButton
            }
        } footer: { Text(hub.t("engineMeshOverviewIntro")) }
        .task(id: "\(hub.isConnected)|\(effectiveScope)|\(activePeer?.online ?? false)") {
            guard hub.isConnected else { return }
            if hub.settings == nil { _ = try? await hub.loadSettings() }
            peerErr = ""; guard isRemotePeer, let peer = activePeer, !remoteOffline, !remoteUnsupported else { remoteHarnesses = nil; return }; await loadRemoteHarnesses(peer.id, fresh: false)
        }.onDisappear { for (_, t) in pollTasks { t.cancel() }; pollTasks.removeAll() }.sensoryFeedback(.success, trigger: copyFeedbackSeq)
        if showCustomAcp {
            SettingsCustomAcpSection(saved: $saved, error: $error)
        }
    }
    @ViewBuilder private var allDevicesContent: some View {
        let installedAny = baseHarnesses.filter { !($0.meshInstalledPeers ?? []).isEmpty }; let uninstalledAll = baseHarnesses.filter { ($0.meshInstalledPeers ?? []).isEmpty }
        if installedAny.isEmpty { Text(hub.t("engineNoInstalled")).foregroundStyle(.secondary); ForEach(uninstalledAll) { h in allDevicesEngineRow(h) } } else {
            ForEach(installedAny) { h in allDevicesEngineRow(h) }
            if !uninstalledAll.isEmpty {
                DisclosureGroup(hub.t("enginesMoreAvailable", ["n": uninstalledAll.count]), isExpanded: $moreEnginesOpen) {
                    ForEach(Array(uninstalledAll.enumerated()), id: \.element.id) { idx, h in
                        if idx > 0 { Rectangle().fill(p.s2).frame(height: 0.5) }
                        allDevicesEngineRow(h)
                    }
                }
            }
        }
    }
    @ViewBuilder private var singleDeviceContent: some View {
        let installed = activeSingleHarnesses.filter { $0.installed == true }; let available = activeSingleHarnesses.filter { $0.installed != true }
        if installed.isEmpty { Text(hub.t("engineNoInstalled")).foregroundStyle(.secondary); ForEach(available) { h in singleUninstalledRow(h) } } else {
            ForEach(installed) { h in singleInstalledRow(h) }
            if !available.isEmpty {
                DisclosureGroup(hub.t("enginesMoreAvailable", ["n": available.count]), isExpanded: $moreEnginesOpen) {
                    ForEach(Array(available.enumerated()), id: \.element.id) { idx, h in
                        if idx > 0 { Rectangle().fill(p.s2).frame(height: 0.5) }
                        singleUninstalledRow(h)
                    }
                }
            }
        }
    }
    @ViewBuilder private func allDevicesEngineRow(_ h: HarnessInfo) -> some View {
        let installedPeers = h.meshInstalledPeers ?? []; let readyPeers = (h.meshReadyPeers ?? []).filter { $0.online }; let installedIds = Set(installedPeers.map { $0.id.lowercased() }); let missingOnline = manageableOnlinePeers.filter { !installedIds.contains($0.id.lowercased()) }; let batch = batchTasks[h.id]; let running = batch?.results.contains(where: { $0.state == "running" }) == true; let isExpanded = expandedInstall.contains(h.id)
        let coverageText: String = {
            if !installedPeers.isEmpty { let countStr = hub.t("engineCoverageCount", ["installed": installedPeers.count, "total": execPeers.count]); let names = readyPeers.map(\.name).joined(separator: ", "); return names.isEmpty ? countStr : "\(countStr) · \(names)" }
            return (h.summary?.isEmpty == false ? h.summary! : hub.t("notInstalled"))
        }()
        let btnTitle: String = {
            if running { return hub.t("engineInstallAllRunning") }
            if !installedPeers.isEmpty && missingOnline.count < manageableOnlinePeers.count { return hub.t("engineInstallRemainingBtn", ["n": missingOnline.count]) }
            return hub.t("engineInstallAllBtn")
        }()
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 10) {
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Circle().fill(!readyPeers.isEmpty ? p.sageInk : !installedPeers.isEmpty ? p.danger : p.mute.opacity(0.45)).frame(width: engineDotSize, height: engineDotSize).accessibilityHidden(true)
                        Text(h.title).font(AppFont.font(.body, weight: .semibold)).lineLimit(1)
                        if h.custom == true { Tag(text: hub.t("customAcpBadge"), bg: p.s2, fg: p.text2) }
                    }
                    Text(coverageText).font(AppFont.font(.caption)).foregroundStyle(.secondary).lineLimit(2)
                }
                Spacer(minLength: 8)
                if h.canAutoInstall == true && !missingOnline.isEmpty {
                    Button { startBatchInstall(h.id) } label: {
                        HubLoadingLabel(loading: running) { Text(btnTitle) }
                    }
                    .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground(disabled: running).controlSize(platformControlSize).disabled(running)
                } else if h.canAutoInstall != true && !missingOnline.isEmpty {
                    Button(isExpanded ? hub.t("collapse") : hub.t("engineManualInstall")) { toggleExpand(h.id) }
                    .buttonStyle(.bordered).controlSize(platformControlSize)
                }
            }
            if let batch, !batch.results.isEmpty {
                VStack(alignment: .leading, spacing: 4) {
                    ForEach(batch.results) { item in
                        HStack(spacing: 8) {
                            Text(item.peerName).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.text)
                            Spacer(minLength: 6)
                            let stateStr = (item.error?.isEmpty == false)
                                ? "\(batchStateLabel(item.state)) · \(item.error!)"
                                : batchStateLabel(item.state)
                            Text(stateStr).font(AppFont.font(.caption)).foregroundStyle(item.state == "done" || item.state == "already_installed" ? p.sageInk : item.state == "error" ? p.danger : .secondary).lineLimit(2).multilineTextAlignment(.trailing)
                        }
                    }
                }.padding(.top, 4)
            }
            if isExpanded { manualInstallBlock(h, errMsg: nil) }
        }.padding(.vertical, 2)
    }
    @ViewBuilder private func singleInstalledRow(_ h: HarnessInfo) -> some View {
        let mKey = taskMapKey(effectiveScope, h.id); let loginTask = loginTasks[mKey]; let loggingIn = loginTask?.state == "running"; let needsLogin = h.requiresLogin == true && h.authStatus != "ready"; let authReady = h.authStatus == "ready"; let otherPeers = otherReadyPeerNames(for: h.id); let baseSub = (h.summary?.isEmpty == false) ? h.summary! : (authReady ? hub.t("engineReady") : h.id)
        let subText = otherPeers.isEmpty
            ? baseSub
            : "\(baseSub) · \(hub.t("engineAlsoOnPeers", ["peers": otherPeers.joined(separator: ", ")]))"
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 10) {
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Circle().fill(authReady ? p.sageInk : needsLogin ? p.danger : p.mute.opacity(0.45)).frame(width: engineDotSize, height: engineDotSize).accessibilityHidden(true)
                        Text(h.title).font(AppFont.font(.body, weight: .semibold)).lineLimit(1)
                        if h.custom == true { Tag(text: hub.t("customAcpBadge"), bg: p.s2, fg: p.text2) }
                    }
                    Text(subText).font(AppFont.font(.caption)).foregroundStyle(.secondary).lineLimit(2)
                }
                Spacer(minLength: 8)
                if needsLogin && !remoteOffline && !remoteUnsupported {
                    if canOpenPeerDesktop, let target = activePeer?.desktopTarget {
                        Button(hub.t("engineLoginViaDesktop")) { router.openDesktop(target) }
                        .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground(disabled: false).controlSize(platformControlSize)
                    } else {
                        Button { startSingleLogin(h.id) } label: {
                            HubLoadingLabel(loading: loggingIn) { Text(hub.t(loggingIn ? "engineLoggingIn" : "engineLoginBtn")) }
                        }
                        .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground(disabled: loggingIn).controlSize(platformControlSize)
                        .disabled(loggingIn)
                    }
                }
            }
            if loggingIn {
                FlowLayout(spacing: 8) {
                    if let urlStr = loginTask?.loginUrl, let u = validatedExternalWebURL(urlStr) {
                        Button(hub.t("engineOpenLogin")) { openExternalURL(u) }
                            .buttonStyle(.bordered).controlSize(platformControlSize)
                    }
                    Button(hub.t("engineCheckLogin")) { pollSingleLoginNow(h.id) }
                        .buttonStyle(.bordered).controlSize(platformControlSize)
                }
            }
            if needsLogin || (loginTask?.state == "error" && !(loginTask?.authDetail ?? h.authDetail ?? "").isEmpty) {
                HStack(spacing: 6) {
                    if needsLogin { Tag(text: hub.t("engineNeedsLogin"), bg: p.pink, fg: p.pinkInk) }
                    if let detail = loginTask?.authDetail ?? h.authDetail, !detail.isEmpty { Text(detail).font(AppFont.font(.caption)).foregroundStyle(loginTask?.state == "error" ? p.danger : .secondary).lineLimit(2) }
                }
            }
            if let loginErr = loginTask?.error, !loginErr.isEmpty, loginTask?.state == "error" { Text(loginErr).font(AppFont.font(.caption)).foregroundStyle(p.danger) }
        }.padding(.vertical, 2)
    }
    @ViewBuilder private func singleUninstalledRow(_ h: HarnessInfo) -> some View {
        let mKey = taskMapKey(effectiveScope, h.id); let task = installTasks[mKey]; let installing = task?.state == "running"; let isExpanded = expandedInstall.contains(h.id); let readyOthers = otherReadyPeerNames(for: h.id); let baseSub = (h.summary?.isEmpty == false) ? h.summary! : hub.t("notInstalled")
        let subText = readyOthers.isEmpty
            ? baseSub
            : "\(baseSub) · \(hub.t("engineReadyOnPeers", ["peers": readyOthers.joined(separator: ", ")]))"
        let canInstallHere = h.canAutoInstall == true && !remoteOffline && !remoteUnsupported
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                VStack(alignment: .leading, spacing: 2) {
                    HStack(spacing: 6) {
                        Text(h.title).font(AppFont.font(.body, weight: .semibold))
                        if h.custom == true { Tag(text: hub.t("customAcpBadge"), bg: p.s2, fg: p.text2) }
                    }
                    Text(subText).font(AppFont.font(.caption)).foregroundStyle(.secondary).lineLimit(2)
                }
                Spacer()
                if canInstallHere {
                    Button { startSingleInstall(h.id) } label: {
                        HubLoadingLabel(loading: installing) { Text(hub.t(installing ? "engineInstalling" : "engineInstallBtn")) }
                    }
                    .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground(disabled: installing).controlSize(platformControlSize)
                    .disabled(installing)
                } else {
                    Button(isExpanded ? hub.t("collapse") : hub.t("engineManualInstall")) { toggleExpand(h.id) }
                    .buttonStyle(.bordered).controlSize(platformControlSize)
                }
            }
            if isExpanded || task?.state == "error" { manualInstallBlock(h, errMsg: task?.error) }
        }.padding(.vertical, 4)
    }
    @ViewBuilder private func manualInstallBlock(_ h: HarnessInfo, errMsg: String?) -> some View {
        let cmd = (h.install?.command ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let urlStr = (h.install?.url ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if let errMsg, !errMsg.isEmpty { Text(errMsg).font(AppFont.font(.caption)).foregroundStyle(p.danger) }
        let shownCmd = cmd.isEmpty ? hub.t("engineManualHint", ["name": h.title]) : cmd
        HStack(spacing: 8) {
            Text(shownCmd).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text2).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
            if !cmd.isEmpty {
                Button(copiedKey == "eng-inst-\(h.id)" ? hub.t("copied") : hub.t("copy")) {
                    copyToClipboard(cmd)
                    copyFeedbackSeq += 1; copiedKey = "eng-inst-\(h.id)"; Task { try? await Task.sleep(for: .milliseconds(1200)); if copiedKey == "eng-inst-\(h.id)" { copiedKey = "" } }
                }
                .buttonStyle(.bordered).controlSize(platformControlSize)
            }
        }
        if !urlStr.isEmpty, let u = validatedExternalWebURL(urlStr) { Button { openExternalURL(u) } label: { Text(hub.t("engineViewDocs")).font(AppFont.font(.secondary)).frame(minHeight: platformMinHitTarget, alignment: .leading).contentShape(Rectangle()) }.buttonStyle(.borderless) }
    }
    private func toggleExpand(_ id: String) { if expandedInstall.contains(id) { expandedInstall.remove(id) } else { expandedInstall.insert(id) } }; private func loadRemoteHarnesses(_ peerId: String, fresh: Bool) async { loadingPeer = true; peerErr = ""; defer { loadingPeer = false }; do { let resp = try await hub.loadPeerHarnesses(peerId: peerId, fresh: fresh); remoteHarnesses = resp.harnesses ?? [] } catch { peerErr = errText(error, hub.t("opFailed")); remoteHarnesses = nil } }; private func recheckEnvironment() { rechecking = true; error = ""; saved = ""; peerErr = ""; Task { defer { rechecking = false }; do { if isRemotePeer, let peer = activePeer, !remoteOffline, !remoteUnsupported { await loadRemoteHarnesses(peer.id, fresh: true) }; _ = try await hub.loadSettings(fresh: true); hub.resetModelsCache(); saved = hub.t("ubRecheckDone") } catch { self.error = errText(error, hub.t("opFailed")) } } }
    private func startBatchInstall(_ id: String) { error = ""; saved = ""; peerErr = ""; let key = "batch:\(id)"; pollTasks[key]?.cancel(); pollTasks[key] = Task { do { var st = try await hub.startHarnessInstallAll(id); batchTasks[id] = st; while !Task.isCancelled && st.results.contains(where: { $0.state == "running" }) { try await Task.sleep(for: .milliseconds(1500)); if Task.isCancelled { return }; st = try await hub.harnessInstallAllStatus(id); batchTasks[id] = st }; if Task.isCancelled { return }; hub.resetModelsCache(); _ = try? await hub.loadSettings(fresh: true); let label = baseHarnesses.first(where: { $0.id == id })?.title ?? id; saved = hub.t("engineInstallAllDone", ["label": label]) } catch { if !(error is CancellationError) { self.error = errText(error, hub.t("opFailed")) } } } }
    private func startSingleInstall(_ id: String) { error = ""; saved = ""; peerErr = ""; let peerId = isRemotePeer ? activePeer?.id : nil; let scope = effectiveScope; let mKey = taskMapKey(scope, id); let pollKey = "install:\(mKey)"; pollTasks[pollKey]?.cancel(); pollTasks[pollKey] = Task { do { var st = try await hub.startHarnessInstall(id, peerId: peerId); installTasks[mKey] = st; while !Task.isCancelled && st.state == "running" { try await Task.sleep(for: .milliseconds(1200)); if Task.isCancelled { return }; st = try await hub.harnessInstallStatus(id, peerId: peerId); installTasks[mKey] = st }; if Task.isCancelled { return }; if st.state == "done" { hub.resetModelsCache(); if let peerId { await loadRemoteHarnesses(peerId, fresh: true) }; let fresh = try await hub.loadSettings(fresh: true); let h = fresh.harnesses?.first(where: { $0.id == id }); saved = hub.t("engineInstallDone", ["label": h?.title ?? id]); if peerId == nil && h?.requiresLogin == true && h?.authStatus == "needs_login" { startSingleLogin(id) } } else if st.state == "error" { expandedInstall.insert(id) } } catch { expandedInstall.insert(id); if !(error is CancellationError) { self.error = errText(error, hub.t("opFailed")) } } } }
    private func startSingleLogin(_ id: String) { error = ""; saved = ""; peerErr = ""; let peerId = isRemotePeer ? activePeer?.id : nil; let scope = effectiveScope; let mKey = taskMapKey(scope, id); let pollKey = "login:\(mKey)"; pollTasks[pollKey]?.cancel(); pollTasks[pollKey] = Task { do { var st = try await hub.startHarnessLogin(id, peerId: peerId); loginTasks[mKey] = st; if peerId == nil, let urlStr = st.loginUrl, let u = validatedExternalWebURL(urlStr) { openExternalURL(u) }; while !Task.isCancelled && st.state == "running" && st.authStatus != "ready" { try await Task.sleep(for: .milliseconds(1400)); if Task.isCancelled { return }; st = try await hub.harnessLoginStatus(id, peerId: peerId); loginTasks[mKey] = st }; if Task.isCancelled { return }; if st.state == "done" || st.authStatus == "ready" { hub.resetModelsCache(); if let peerId { await loadRemoteHarnesses(peerId, fresh: true) }; _ = try? await hub.loadSettings(fresh: true); saved = hub.t("engineLoginConfirmed") } else if st.state == "error", let msg = st.error, !msg.isEmpty { error = msg } } catch { if !(error is CancellationError) { self.error = errText(error, hub.t("opFailed")) } } } }
    private func pollSingleLoginNow(_ id: String) { let peerId = isRemotePeer ? activePeer?.id : nil; let mKey = taskMapKey(effectiveScope, id); Task { if let st = try? await hub.harnessLoginStatus(id, peerId: peerId) { loginTasks[mKey] = st; if st.state == "done" || st.authStatus == "ready" { hub.resetModelsCache(); if let peerId { await loadRemoteHarnesses(peerId, fresh: true) }; _ = try? await hub.loadSettings(fresh: true); saved = hub.t("engineLoginConfirmed") } } } }
}

struct SettingsCustomAcpSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Binding var saved: String
    @Binding var error: String

    @State private var customSheetTarget: CustomAcpSheetMode? = nil
    @State private var pendingDeleteCustom: CustomHarnessConfig? = nil
    @State private var customBusy = false

    var body: some View {
        let customList = hub.settings?.customHarnesses ?? []
        Section {
            if customList.isEmpty {
                Text(hub.t("customAcpEmpty"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(.secondary)
            } else {
                ForEach(customList) { item in
                    customHarnessRow(item)
                }
            }
            Button {
                customSheetTarget = .add
            } label: {
                Label(hub.t("customAcpAdd"), systemImage: "plus")
            }
            .disabled(customBusy)
        } header: {
            Text(hub.t("customAcpTitle"))
        } footer: {
            Text(hub.t("customAcpHint"))
        }
        .sheet(item: $customSheetTarget) { mode in
            CustomAcpFormSheet(
                existing: {
                    if case .edit(let item) = mode { return item }
                    return nil
                }(),
                onSaved: {
                    saved = hub.t("customAcpSaved")
                    error = ""
                    customSheetTarget = nil
                },
                onClose: {
                    customSheetTarget = nil
                }
            )
            .hubSheetFrame(width: 480, height: 560)
        }
        .alert(
            hub.t("customAcpDeleteConfirm", ["label": pendingDeleteCustom?.displayTitle ?? ""]),
            isPresented: Binding(
                get: { pendingDeleteCustom != nil },
                set: { if !$0 { pendingDeleteCustom = nil } }
            )
        ) {
            Button(hub.t("cancel"), role: .cancel) { pendingDeleteCustom = nil }
            Button(hub.t("delete"), role: .destructive) {
                if let target = pendingDeleteCustom {
                    pendingDeleteCustom = nil
                    deleteCustomHarness(target)
                }
            }
        }
    }

    @ViewBuilder
    private func customHarnessRow(_ item: CustomHarnessConfig) -> some View {
        let cmdLine = ([item.command] + (item.args ?? [])).joined(separator: " ")
        let subLine = item.displayTitle == item.id ? cmdLine : "\(item.id) · \(cmdLine)"
        HStack(spacing: 10) {
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text(item.displayTitle).font(AppFont.font(.body, weight: .semibold)).lineLimit(1)
                    Tag(text: hub.t("customAcpBadge"), bg: p.s2, fg: p.text2)
                }
                Text(subLine)
                    .font(AppFont.font(.caption, design: .monospaced))
                    .foregroundStyle(.secondary)
                    .lineLimit(2)
            }
            Spacer(minLength: 8)
            Button(hub.t("edit")) {
                customSheetTarget = .edit(item)
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .disabled(customBusy)
            Button(hub.t("delete"), role: .destructive) {
                pendingDeleteCustom = item
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .disabled(customBusy)
        }
        .padding(.vertical, 2)
    }

    private func deleteCustomHarness(_ target: CustomHarnessConfig) {
        let current = hub.settings?.customHarnesses ?? []
        let next = current.filter { $0.id != target.id }
        customBusy = true
        error = ""
        saved = ""
        Task {
            defer { customBusy = false }
            do {
                _ = try await hub.saveCustomHarnesses(next)
                saved = hub.t("customAcpDeleted")
            } catch {
                self.error = errText(error, hub.t("opFailed"))
            }
        }
    }
}

struct CustomAcpFormSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let existing: CustomHarnessConfig?
    let onSaved: () -> Void
    let onClose: () -> Void

    @State private var idText: String
    @State private var labelText: String
    @State private var commandText: String
    @State private var argsText: String
    @State private var envText: String
    @State private var configDirFlagText: String
    @State private var configDirText: String
    @State private var submitting = false
    @State private var formError = ""

    private var isEditing: Bool { existing != nil }

    init(existing: CustomHarnessConfig?, onSaved: @escaping () -> Void, onClose: @escaping () -> Void) {
        self.existing = existing
        self.onSaved = onSaved
        self.onClose = onClose
        _idText = State(initialValue: existing?.id ?? "")
        _labelText = State(initialValue: existing?.label ?? "")
        _commandText = State(initialValue: existing?.command ?? "")
        _argsText = State(initialValue: (existing?.args ?? []).joined(separator: " "))
        let formattedEnv = (existing?.env ?? [:])
            .sorted { $0.key < $1.key }
            .map { "\($0.key)=\($0.value)" }
            .joined(separator: "\n")
        _envText = State(initialValue: formattedEnv)
        _configDirFlagText = State(initialValue: existing?.configDirFlag ?? "")
        _configDirText = State(initialValue: existing?.configDir ?? "")
    }

    var body: some View {
        HubSheetScaffold(
            title: hub.t(isEditing ? "customAcpEdit" : "customAcpAdd"),
            closeTitle: hub.t("cancel"),
            onClose: onClose,
            actionTitle: hub.t("save"),
            actionDisabled: submitting,
            loading: submitting,
            onAction: { Task { await submit() } }
        ) {
            Form {
                if !formError.isEmpty {
                    Section { StatusText(text: formError, error: true) }
                }
                Section {
                    if isEditing {
                        LabeledContent(hub.t("customAcpIdLabel")) {
                            Text(idText)
                                .font(AppFont.font(.secondary, design: .monospaced))
                                .foregroundStyle(p.mute)
                        }
                    } else {
                        HubFormField(label: hub.t("customAcpIdLabel")) {
                            TextField(hub.t("customAcpIdPlaceholder"), text: $idText).monoInput()
                        }
                    }
                    HubFormField(label: hub.t("customAcpLabelLabel")) {
                        TextField(hub.t("customAcpLabelPlaceholder"), text: $labelText)
                    }
                    HubFormField(label: hub.t("customAcpCommandLabel")) {
                        TextField(hub.t("customAcpCommandPlaceholder"), text: $commandText).monoInput()
                    }
                    HubFormField(label: hub.t("customAcpArgsLabel")) {
                        TextField(hub.t("customAcpArgsPlaceholder"), text: $argsText).monoInput()
                    }
                }
                Section {
                    HubFormField(label: hub.t("customAcpEnvLabel")) {
                        HubMultilineTextEditor(
                            text: $envText,
                            placeholder: hub.t("customAcpEnvPlaceholder"),
                            accessibilityLabel: hub.t("customAcpEnvLabel"),
                            monospaced: true,
                            minHeight: 96,
                            maxHeight: 180
                        )
                    }
                }
                Section {
                    HubFormField(label: hub.t("customAcpConfigDirFlagLabel")) {
                        TextField(hub.t("customAcpConfigDirFlagPlaceholder"), text: $configDirFlagText).monoInput()
                    }
                    HubFormField(label: hub.t("customAcpConfigDirLabel")) {
                        TextField(hub.t("customAcpConfigDirPlaceholder"), text: $configDirText).monoInput()
                    }
                }
            }
            .hubForm()
        }
    }

    private func submit() async {
        formError = ""
        let trimmedId = idText.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedCmd = commandText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedId.isEmpty, !trimmedCmd.isEmpty else {
            formError = hub.t("customAcpValidationRequired")
            return
        }
        let trimmedLabel = labelText.trimmingCharacters(in: .whitespacesAndNewlines)
        let parsedArgs = argsText
            .split(whereSeparator: { $0.isWhitespace })
            .map(String.init)
        var parsedEnv: [String: String] = [:]
        for rawLine in fastSplitLines(envText) {
            let line = rawLine.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !line.isEmpty, !line.hasPrefix("#"), let eqIdx = line.firstIndex(of: "=") else { continue }
            let key = String(line[..<eqIdx]).trimmingCharacters(in: .whitespacesAndNewlines)
            let val = String(line[line.index(after: eqIdx)...]).trimmingCharacters(in: .whitespacesAndNewlines)
            if !key.isEmpty { parsedEnv[key] = val }
        }
        let trimmedFlag = configDirFlagText.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedDir = configDirText.trimmingCharacters(in: .whitespacesAndNewlines)
        let item = CustomHarnessConfig(
            id: trimmedId,
            label: trimmedLabel.isEmpty ? nil : trimmedLabel,
            command: trimmedCmd,
            args: parsedArgs.isEmpty ? nil : parsedArgs,
            env: parsedEnv.isEmpty ? nil : parsedEnv,
            configDirFlag: trimmedFlag.isEmpty ? nil : trimmedFlag,
            configDir: trimmedDir.isEmpty ? nil : trimmedDir,
            defaultModels: existing?.defaultModels,
            summary: existing?.summary
        )
        var nextList = hub.settings?.customHarnesses ?? []
        if let idx = nextList.firstIndex(where: { $0.id == trimmedId }) {
            nextList[idx] = item
        } else {
            nextList.append(item)
        }
        submitting = true
        defer { submitting = false }
        do {
            _ = try await hub.saveCustomHarnesses(nextList)
            onSaved()
        } catch {
            formError = errText(error, hub.t("saveFailed"))
        }
    }
}
