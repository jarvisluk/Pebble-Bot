import SwiftUI
struct SettingsDesktopTab: View {
    @Environment(HubStore.self) private var hub; @Environment(Router.self) private var router; @Environment(\.palette) private var p; @Binding var error: String; @Binding var saved: String; @State private var permTarget = ""; @State private var deskPerms: [DesktopPermissionItem] = []; @State private var deskPermsLoading = false; @State private var permBusyId = ""; @State private var attemptedPermIds: Set<String> = []; @State private var permPollTask: Task<Void, Never>? = nil; @State private var selectedIsSelf = true; @State private var allowPeerView = true; @State private var allowPeerControl = true; @State private var optimisticPeerView: Bool? = nil; @State private var optimisticPeerControl: Bool? = nil; @State private var sharingBusy = false; @State private var permBannerMsg = ""; @State private var deskHarness = ""; @State private var deskModel = ""; @State private var deskTouched = false; @State private var deskSaving = false; @State private var saveFeedbackSeq = 0; private var nonVirtualTargets: [DesktopTarget] { hub.desktopTargets.filter { $0.virtual != true } }
    private func targetDisplayLabel(_ tr: DesktopTarget) -> String { hub.desktopTargetDisplayName(tr) }; private var selectedTargetObj: DesktopTarget? { nonVirtualTargets.first { $0.id == permTarget } }; private var targetOptions: [(String, String)] { if !nonVirtualTargets.isEmpty { return nonVirtualTargets.map { tr in (tr.id, targetDisplayLabel(tr)) } }; let fallbackId = hub.defaultDesktopTargetId; let fallbackName = hub.selfDeviceDisplayName; return fallbackName.isEmpty ? [] : [(fallbackId, fallbackName)] }; private var localEngineText: String { if let target = hub.desktopTargets.first(where: { $0.id == permTarget }) ?? hub.desktopTargets.first(where: { $0.isSelf == true || $0.local == true }) ?? hub.desktopTargets.first { if let bk = target.backend, !bk.isEmpty { return bk }; if target.supported == false { return hub.t("unavailable") } }; return hub.isConnected ? "QUIC / H.265·H.264" : hub.t("checking") }; private var deskDirty: Bool { guard let s = hub.settings else { return false }; return deskTouched && (deskHarness != (s.desktopHarness ?? "") || deskModel.trimmingCharacters(in: .whitespaces) != (s.desktopModel ?? "").trimmingCharacters(in: .whitespaces)) }
    var body: some View {
        desktopPermissionsSection
        desktopSharingSection
        desktopWorkerSection
            .task(id: hub.isConnected) {
                guard hub.isConnected else { return }; if permTarget.isEmpty { permTarget = targetOptions.first?.0 ?? hub.defaultDesktopTargetId }; let initialTarget = permTarget
                async let settingsTask: SettingsData? = try? await hub.loadSettings()
                async let targetsTask: [DesktopTarget]? = try? await hub.refreshDesktopTargets()
                async let detailsTask: Void = loadTargetDetails(for: initialTarget)
                _ = await (settingsTask, targetsTask, detailsTask)
                if !targetOptions.contains(where: { $0.0 == permTarget }) { permTarget = targetOptions.first?.0 ?? hub.defaultDesktopTargetId }
                syncWorker()
                if permTarget != initialTarget { await loadTargetDetails(for: permTarget) }
            }
            .onAppear {
                syncWorker()
                registerHandlers()
            }
            .onDisappear {
                permPollTask?.cancel()
                permPollTask = nil
                router.clearSettingsHandlers(for: .desktop)
            }.onReceive(NotificationCenter.default.publisher(for: platformAppDidBecomeActiveNotification)) { _ in guard hub.isConnected else { return }; Task { await refreshPermissionsOnly(for: permTarget, silent: true) } }.onChange(of: hub.settings?.desktopHarness) { _, _ in syncWorker() }.onChange(of: hub.settings?.desktopModel) { _, _ in syncWorker() }.onChange(of: deskDirty) { _, dirty in if dirty { registerHandlers() } else { router.updateSettingsDirty(for: .desktop, dirty: false) } }.sensoryFeedback(.success, trigger: saveFeedbackSeq)
    }
    private var desktopPermissionsSection: some View {
        let opts = targetOptions
        return Section {
            if opts.count > 1 { HubMenuPicker(title: hub.t("deskPermTarget"), selection: Binding(get: { permTarget }, set: { next in guard next != permTarget else { return }; permTarget = next; Task { await loadTargetDetails(for: next) } }), options: opts) } else if let sole = opts.first { LabeledContent(hub.t("deskPermTarget"), value: sole.1) }; if !permBannerMsg.isEmpty { Text(permBannerMsg).font(AppFont.font(.secondary)).foregroundStyle(p.danger) }
            if selectedIsSelf && PermissionsManager.shared.signatureChangedDetected && deskPerms.contains(where: { $0.id != "full_disk_access" && $0.status != "granted" && $0.status != "not_required" && $0.status != "unsupported" }) {
                VStack(alignment: .leading, spacing: 6) {
                    Text(hub.t("permSignChangedTitle")).font(AppFont.font(.body, weight: .semibold)).foregroundStyle(p.busyInk)
                    Text(hub.t("permSignChangedDesc")).font(AppFont.font(.secondary)).foregroundStyle(.secondary)
                    Button(hub.t("permSignResetAllBtn")) { reqPerm("all", openSettings: false, reset: true) }
                        .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground(disabled: !permBusyId.isEmpty)
                        .controlSize(platformControlSize)
                        .disabled(!permBusyId.isEmpty)
                }.padding(.vertical, 4)
            }
            if deskPerms.isEmpty { if deskPermsLoading { ProgressView() } else { Text(hub.t("deskPermsDesc")).foregroundStyle(.secondary) } } else {
                ForEach(deskPerms) { item in
                    let isNotReq = item.status == "not_required" || item.status == "unsupported"
                    let stLabel = item.status == "granted" ? hub.t("deskPermGranted")
                        : item.status == "denied" ? hub.t("deskPermDenied")
                        : isNotReq ? hub.t("deskPermNotRequired")
                        : hub.t("deskPermNotDetermined")
                    let fg: Color = item.status == "granted" ? p.sageInk : item.status == "denied" ? p.pinkInk : .secondary; let rowBusy = permBusyId == item.id || permBusyId == "reload" || permBusyId == "all"; let canReset = item.status != "granted" && !isNotReq && item.id != "full_disk_access" && (attemptedPermIds.contains(item.id) || item.status == "denied" || (selectedIsSelf && PermissionsManager.shared.signatureChangedDetected))
                    VStack(alignment: .leading, spacing: 6) {
                        HStack(spacing: 8) { Text(permText("deskPermName_\(item.id)", item.name)).font(AppFont.font(.body, weight: .semibold)); Spacer(); StatusIndicator(text: stLabel, color: fg) }; if item.status != "granted" && !isNotReq { Text(permText("deskPermDesc_\(item.id)", item.description)).font(AppFont.font(.secondary)).foregroundStyle(.secondary); if canReset { Text(hub.t("deskPermResetHint")).font(AppFont.font(.caption)).foregroundStyle(.secondary) } }
                        if !isNotReq && ((item.canPrompt == true && item.status != "granted") || item.canOpenSettings == true || item.needsRestart == true) {
                            FlowLayout(spacing: 8) {
                                if item.canPrompt == true && item.status != "granted" {
                                    Button(hub.t("deskPermRequest")) { reqPerm(item.id, openSettings: false) }.buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground(disabled: rowBusy)
                                        .controlSize(platformControlSize)
                                        .disabled(rowBusy)
                                }
                                if item.canOpenSettings == true {
                                    Button(hub.t("deskPermOpenSettings")) { reqPerm(item.id, openSettings: true) }.buttonStyle(.bordered)
                                        .controlSize(platformControlSize)
                                        .disabled(rowBusy)
                                }
                                if canReset {
                                    Button(hub.t("deskPermResetRetry")) { reqPerm(item.id, openSettings: false, reset: true) }.buttonStyle(.bordered)
                                        .controlSize(platformControlSize)
                                        .disabled(rowBusy)
                                }
                                if item.needsRestart == true && platformCanHotReloadLocalDesktopDaemon(hub: hub, target: permTarget) {
                                    Button(hub.t("deskPermApplyNow")) { reloadLocalDaemon() }.buttonStyle(.bordered)
                                        .controlSize(platformControlSize)
                                        .disabled(rowBusy)
                                }
                            }
                        }
                    }.padding(.vertical, 2)
                }
            }
            Button { router.openDesktop(permTarget) } label: { Label(hub.t("openDesktop"), systemImage: "display") }
        } header: { HStack { Text(hub.t("deskPermsTitle")); Spacer(); Button { Task { await loadTargetDetails(for: permTarget) } } label: { Image(systemName: "arrow.clockwise").hubTouchTarget() }.buttonStyle(.borderless).accessibilityLabel(hub.t("refresh")).help(hub.t("refresh")).disabled(deskPermsLoading) } }
    }
    private var desktopSharingSection: some View {
        let isSelf = selectedTargetObj?.isSelf ?? (hub.isLocalDesktopTarget(permTarget) && selectedIsSelf)
        let curView = isSelf
            ? (optimisticPeerView ?? hub.settings?.desktop?.allowPeerView ?? allowPeerView)
            : (selectedTargetObj?.allowPeerView ?? allowPeerView)
        let curControl = isSelf
            ? (optimisticPeerControl ?? hub.settings?.desktop?.allowPeerControl ?? allowPeerControl)
            : (selectedTargetObj?.allowPeerControl ?? allowPeerControl)
        return Section { if isSelf { Toggle(hub.t("desktopAllowPeerView"), isOn: Binding(get: { curView }, set: { next in Task { await updateSharing(allowPeerView: next, allowPeerControl: next ? nil : false) } })).tint(p.sageInk).disabled(sharingBusy); Toggle(hub.t("desktopAllowPeerControl"), isOn: Binding(get: { curControl }, set: { next in Task { await updateSharing(allowPeerView: next ? true : nil, allowPeerControl: next) } })).tint(p.sageInk).disabled(sharingBusy) } else { LabeledContent(hub.t("desktopAllowPeerView")) { StatusIndicator(text: curView ? hub.t("desktopSharingAllowed") : hub.t("desktopSharingBlocked"), color: curView ? p.sageInk : p.mute) }; LabeledContent(hub.t("desktopAllowPeerControl")) { StatusIndicator(text: curControl ? hub.t("desktopSharingAllowed") : hub.t("desktopSharingBlocked"), color: curControl ? p.sageInk : p.mute) } } } header: { Text(hub.t("desktopSharingTitle")) } footer: { if !isSelf { Text(hub.t("desktopSharingReadOnlyHint")) } }
    }
    private var desktopWorkerSection: some View {
        Section {
            LabeledContent(hub.t("localDesktopEngine")) { Text(localEngineText).foregroundStyle(.secondary) }
            HubFormField(label: hub.t("deskWorkerModelLabel")) {
                HarnessModelFieldRow(
                    title: hub.t("deskWorkerModelLabel"),
                    harness: $deskHarness,
                    model: $deskModel,
                    placeholder: hub.t("deskWorkerModelPh"),
                    allowFollowParent: true,
                    followParentLabel: hub.t("deskWorkerFollowBot"),
                    onChanged: { _, _ in
                        deskTouched = true
                        saved = ""
                    },
                    onError: { error = $0 }
                )
            }
            HStack {
                Spacer()
                Button { Task { _ = await saveWorker() } } label: { HubLoadingLabel(loading: deskSaving) { Text(hub.t("save")) } }.buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground(disabled: !deskDirty || deskSaving)
                .controlSize(platformControlSize)
                .disabled(!deskDirty || deskSaving)
            }
        } header: { Text(hub.t("deskWorkerTitle")) }
    }
    private func permText(_ key: String, _ fallback: String) -> String { let val = hub.t(key); return val == key ? fallback : val }; private func syncWorker() { guard !deskTouched, let s = hub.settings else { return }; deskHarness = s.desktopHarness ?? ""; deskModel = s.desktopModel ?? "" }; private func registerHandlers() { router.registerSettingsHandlers(for: .desktop, dirty: deskDirty, save: { await saveWorker() }, discard: { deskTouched = false; deskHarness = hub.settings?.desktopHarness ?? ""; deskModel = hub.settings?.desktopModel ?? "" }) }
    private func saveWorker() async -> Bool { hubDismissKeyboard(); error = ""; saved = ""; deskSaving = true; defer { deskSaving = false }; do { try await hub.setDesktopWorker(harness: deskHarness, model: deskModel); deskTouched = false; deskHarness = hub.settings?.desktopHarness ?? ""; deskModel = hub.settings?.desktopModel ?? ""; router.updateSettingsDirty(for: .desktop, dirty: false); saved = hub.t("deskWorkerSaved"); saveFeedbackSeq += 1; return true } catch { self.error = errText(error, hub.t("saveFailed")); return false } }; private func loadTargetDetails(for target: String) async { deskPermsLoading = true; permBannerMsg = ""; defer { deskPermsLoading = false }; do { let st = try await hub.fetchDesktopState(target); selectedIsSelf = st.isSelf ?? hub.isLocalDesktopTarget(target); allowPeerView = st.allowPeerView ?? true; allowPeerControl = st.allowPeerControl ?? allowPeerView } catch let hubErr as HubError { if hubErr.code == "peer_view_disabled" { selectedIsSelf = false; allowPeerView = false; allowPeerControl = false } } catch {}; do { let resp = try await hub.fetchDesktopPermissions(target); deskPerms = resp.items ?? [] } catch let hubErr as HubError { deskPerms = []; if hubErr.code == "peer_view_disabled" { permBannerMsg = hub.t("desktopPeerViewDisabled") } else if hubErr.code == "peer_timeout" { permBannerMsg = hub.t("peer_timeout") } else { permBannerMsg = hubErr.message } } catch { guard !isCancellationError(error) else { return }; deskPerms = []; permBannerMsg = errText(error, hub.t("opFailed")) } }
    private func updateSharing(allowPeerView nextView: Bool?, allowPeerControl nextControl: Bool?) async { guard !sharingBusy else { return }; sharingBusy = true; if let nextView { optimisticPeerView = nextView }; if let nextControl { optimisticPeerControl = nextControl }; defer { sharingBusy = false; optimisticPeerView = nil; optimisticPeerControl = nil }; error = ""; saved = ""; do { let updated = try await hub.updateDesktopSharing(allowPeerView: nextView, allowPeerControl: nextControl); if let d = updated.desktop { allowPeerView = d.allowPeerView; allowPeerControl = d.allowPeerControl }; saveFeedbackSeq += 1; saved = hub.t("desktopSharingSaved") } catch { self.error = errText(error, hub.t("saveFailed")) } }; private func refreshPermissionsOnly(for target: String, silent: Bool) async { if !silent { deskPermsLoading = true }; defer { if !silent { deskPermsLoading = false } }; if let resp = try? await hub.fetchDesktopPermissions(target) { let nextItems = resp.items ?? []; let hadNewGrant = nextItems.contains { item in item.status == "granted" && deskPerms.first(where: { $0.id == item.id })?.status != "granted" }; deskPerms = nextItems; if hadNewGrant { saveFeedbackSeq += 1 } } }
    private func startFollowUpPolling(for target: String) { permPollTask?.cancel(); permPollTask = Task { for _ in 0..<40 { try? await Task.sleep(for: .milliseconds(1000)); guard !Task.isCancelled else { return }; await refreshPermissionsOnly(for: target, silent: true); let pending = deskPerms.contains { $0.id != "full_disk_access" && $0.status != "not_required" && $0.status != "unsupported" && $0.status != "granted" }; if !pending { break } } } }; private func reloadLocalDaemon() { error = ""; saved = ""; permBusyId = "reload"; Task { defer { permBusyId = "" }; if await platformHotReloadLocalDesktopDaemon() { try? await Task.sleep(for: .milliseconds(350)); await refreshPermissionsOnly(for: permTarget, silent: true); saveFeedbackSeq += 1; saved = hub.t("deskPermApplied") } } }; private func reqPerm(_ id: String, openSettings: Bool, reset: Bool = false) {
        error = ""; saved = ""; permBusyId = id; attemptedPermIds.insert(id)
        let activeTarget = permTarget; let isLocalTarget = selectedIsSelf || hub.isLocalDesktopTarget(activeTarget)
        Task {
            defer { permBusyId = "" }
            do {
                let res = try await hub.requestDesktopPermission(target: activeTarget, permission: id, openSettings: openSettings, reset: reset)
                if let items = res.items { deskPerms = items }
                if reset { saved = hub.t("deskPermResetDone") }
                else if res.openedSettings == true { saved = hub.t("deskPermOpened") }
                else if res.prompted == true { saved = hub.t("deskPermPrompted") }
                if isLocalTarget {
                    let guideId = id == "all"
                        ? (deskPerms.first(where: { $0.status != "granted" && $0.status != "not_required" && $0.status != "unsupported" && PebblePermissionDragGuidePanel.supports($0.id) })?.id ?? "")
                        : id
                    if !guideId.isEmpty && PebblePermissionDragGuidePanel.supports(guideId) {
                        PermissionsManager.shared.fallbackHub = hub
                        await PermissionsManager.shared.refresh(silent: true)
                        PermissionsManager.shared.startLiveMonitor()
                        PermissionsManager.shared.showDragGuide(for: guideId)
                    }
                }
                startFollowUpPolling(for: activeTarget)
            } catch { self.error = errText(error, hub.t("opFailed")) }
        }
    }
}
