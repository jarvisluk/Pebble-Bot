import SwiftUI

struct SettingsDesktopTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p

    @Binding var error: String
    @Binding var saved: String

    @State private var permTarget = "local"
    @State private var deskPerms: [DesktopPermissionItem] = []
    @State private var deskPermsLoading = false
    @State private var permBusyId = ""
    @State private var selectedIsSelf = true
    @State private var allowPeerView = true
    @State private var allowPeerControl = true
    @State private var sharingBusy = false
    @State private var permBannerMsg = ""

    @State private var deskHarness = ""
    @State private var deskModel = ""
    @State private var deskTouched = false
    @State private var deskSaving = false
    @State private var saveFeedbackSeq = 0

    private var nonVirtualTargets: [DesktopTarget] {
        hub.desktopTargets.filter { $0.virtual != true }
    }

    private func targetDisplayLabel(_ tr: DesktopTarget) -> String {
        if tr.isSelf == true || tr.id == "local" {
            let n = (tr.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if n.isEmpty || n == hub.t("localDesktopName") || n == "This Device" {
                return hub.t("localDesktopName")
            }
            return hub.t("desktopDeviceThisDevice", ["name": n])
        }
        let n = (tr.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return n.isEmpty ? tr.id : n
    }

    private var selectedTargetObj: DesktopTarget? {
        nonVirtualTargets.first { $0.id == permTarget }
    }

    private var targetOptions: [(String, String)] {
        if nonVirtualTargets.isEmpty {
            return [("local", hub.t("localDesktopName"))]
        }
        return nonVirtualTargets.map { tr in
            (tr.id, targetDisplayLabel(tr))
        }
    }

    private var localEngineText: String {
        if let local = hub.desktopTargets.first(where: { $0.id == "local" }) {
            if let bk = local.backend, !bk.isEmpty { return bk }
            if local.supported == false { return hub.t("unavailable") }
        }
        return hub.isConnected ? "QUIC / H.265·H.264" : hub.t("checking")
    }

    private var deskDirty: Bool {
        guard let s = hub.settings else { return false }
        return deskTouched
            && (deskHarness != (s.desktopHarness ?? "")
                || deskModel.trimmingCharacters(in: .whitespaces) != (s.desktopModel ?? "").trimmingCharacters(in: .whitespaces))
    }

    var body: some View {
        desktopPermissionsSection
        desktopSharingSection
        desktopWorkerSection
            .task(id: hub.isConnected) {
                guard hub.isConnected else { return }
                let initialTarget = permTarget
                async let settingsTask: SettingsData? = try? await hub.loadSettings()
                async let targetsTask: [DesktopTarget]? = try? await hub.refreshDesktopTargets()
                async let detailsTask: Void = loadTargetDetails(for: initialTarget)
                _ = await (settingsTask, targetsTask, detailsTask)
                if !targetOptions.contains(where: { $0.0 == permTarget }) {
                    permTarget = targetOptions.first?.0 ?? "local"
                }
                syncWorker()
                if permTarget != initialTarget {
                    await loadTargetDetails(for: permTarget)
                }
            }
            .onAppear {
                syncWorker()
                registerHandlers()
            }
            .onDisappear {
                router.clearSettingsHandlers(for: .desktop)
            }
            .onChange(of: hub.settings?.desktopHarness) { _, _ in syncWorker() }
            .onChange(of: hub.settings?.desktopModel) { _, _ in syncWorker() }
            .onChange(of: deskDirty) { _, dirty in
                if dirty {
                    registerHandlers()
                } else {
                    router.updateSettingsDirty(for: .desktop, dirty: false)
                }
            }
            .sensoryFeedback(.success, trigger: saveFeedbackSeq)
    }

    private var desktopPermissionsSection: some View {
        Section {
            if targetOptions.count > 1 {
                HubMenuPicker(
                    title: hub.t("deskPermTarget"),
                    selection: Binding(
                        get: { permTarget },
                        set: { next in
                            guard next != permTarget else { return }
                            permTarget = next
                            Task { await loadTargetDetails(for: next) }
                        }
                    ),
                    options: targetOptions
                )
            } else if let sole = targetOptions.first {
                LabeledContent(hub.t("deskPermTarget"), value: sole.1)
            }

            if !permBannerMsg.isEmpty {
                Text(permBannerMsg)
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.danger)
            }

            if deskPerms.isEmpty {
                if deskPermsLoading {
                    ProgressView()
                } else {
                    Text(hub.t("deskPermsDesc")).foregroundStyle(.secondary)
                }
            } else {
                ForEach(deskPerms) { item in
                    let stLabel = item.status == "granted" ? hub.t("deskPermGranted")
                        : item.status == "denied" ? hub.t("deskPermDenied")
                        : item.status == "unsupported" ? hub.t("deskPermUnsupported")
                        : hub.t("deskPermNotDetermined")
                    let bg = item.status == "granted" ? p.sage : item.status == "denied" ? p.pink : p.s1
                    let fg: Color = item.status == "granted" ? p.sageInk : item.status == "denied" ? p.pinkInk : .secondary
                    VStack(alignment: .leading, spacing: 6) {
                        HStack(spacing: 8) {
                            Text(permText("deskPermName_\(item.id)", item.name))
                                .font(AppFont.font(.body, weight: .semibold))
                            Spacer()
                            Tag(text: stLabel, bg: bg, fg: fg)
                        }
                        Text(permText("deskPermDesc_\(item.id)", item.description))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(.secondary)
                        if (item.canPrompt == true && item.status != "granted") || item.canOpenSettings == true {
                            FlowLayout(spacing: 8) {
                                if item.canPrompt == true && item.status != "granted" {
                                    Button(hub.t("deskPermRequest")) { reqPerm(item.id, openSettings: false) }
                                        .buttonStyle(.borderedProminent)
                                        .tint(p.accent)
                                        .hubProminentForeground(disabled: permBusyId == item.id)
                                        .controlSize(platformControlSize)
                                        .disabled(permBusyId == item.id)
                                }
                                if item.canOpenSettings == true {
                                    Button(hub.t("deskPermOpenSettings")) { reqPerm(item.id, openSettings: true) }
                                        .buttonStyle(.bordered)
                                        .controlSize(platformControlSize)
                                        .disabled(permBusyId == item.id)
                                }
                            }
                        }
                    }
                    .padding(.vertical, 2)
                }
            }

            Button { router.openDesktop(permTarget) } label: {
                Label(hub.t("openDesktop"), systemImage: "display")
            }
        } header: {
            HStack {
                Text(hub.t("deskPermsTitle"))
                Spacer()
                Button { Task { await loadTargetDetails(for: permTarget) } } label: {
                    Image(systemName: "arrow.clockwise")
                        .hubTouchTarget()
                }
                .buttonStyle(.borderless)
                .accessibilityLabel(hub.t("refresh"))
                .help(hub.t("refresh"))
                .disabled(deskPermsLoading)
            }
        } footer: {
            Text(hub.t("deskPermsDesc"))
        }
    }

    private var desktopSharingSection: some View {
        let isSelf = selectedTargetObj?.isSelf ?? (permTarget == "local" && selectedIsSelf)
        let curView = isSelf
            ? (hub.settings?.desktop?.allowPeerView ?? allowPeerView)
            : (selectedTargetObj?.allowPeerView ?? allowPeerView)
        let curControl = isSelf
            ? (hub.settings?.desktop?.allowPeerControl ?? allowPeerControl)
            : (selectedTargetObj?.allowPeerControl ?? allowPeerControl)

        return Section {
            if isSelf {
                Toggle(
                    hub.t("desktopAllowPeerView"),
                    isOn: Binding(
                        get: { curView },
                        set: { next in
                            Task { await updateSharing(allowPeerView: next, allowPeerControl: next ? nil : false) }
                        }
                    )
                )
                .disabled(sharingBusy)

                Toggle(
                    hub.t("desktopAllowPeerControl"),
                    isOn: Binding(
                        get: { curControl },
                        set: { next in
                            Task { await updateSharing(allowPeerView: next ? true : nil, allowPeerControl: next) }
                        }
                    )
                )
                .disabled(sharingBusy)
            } else {
                LabeledContent(hub.t("desktopAllowPeerView")) {
                    Tag(
                        text: curView ? hub.t("desktopSharingAllowed") : hub.t("desktopSharingBlocked"),
                        bg: curView ? p.sage : p.s1,
                        fg: curView ? p.sageInk : p.mute
                    )
                }
                LabeledContent(hub.t("desktopAllowPeerControl")) {
                    Tag(
                        text: curControl ? hub.t("desktopSharingAllowed") : hub.t("desktopSharingBlocked"),
                        bg: curControl ? p.sage : p.s1,
                        fg: curControl ? p.sageInk : p.mute
                    )
                }
            }
        } header: {
            Text(hub.t("desktopSharingTitle"))
        } footer: {
            if !isSelf {
                Text(hub.t("desktopSharingReadOnlyHint"))
            }
        }
    }

    private var desktopWorkerSection: some View {
        let harnesses = installedHarnessList(from: hub)
        let defHarness = hub.settings?.defaultHarness ?? harnesses.first?.id ?? ""
        return Section {
            LabeledContent(hub.t("localDesktopEngine")) {
                Text(localEngineText).foregroundStyle(.secondary)
            }
            HubMenuPicker(
                title: hub.t("deskWorkerHarnessLabel"),
                selection: Binding(
                    get: { deskHarness },
                    set: { next in
                        guard next != deskHarness else { return }
                        deskHarness = next
                        deskTouched = true
                        saved = ""
                    }
                ),
                options: [("", hub.t("deskWorkerFollowBot"))] + harnesses.map { ($0.id, $0.title) },
                fallbackLabel: deskHarness.isEmpty ? hub.t("deskWorkerFollowBot") : harnessLabelForSelection(deskHarness, from: hub)
            )
            HubFormField(label: hub.t("deskWorkerModelLabel")) {
                if deskHarness.isEmpty {
                    GlobalModelFieldRow(
                        title: hub.t("deskWorkerModelLabel"),
                        defaultHarness: defHarness,
                        harnesses: harnesses,
                        text: Binding(
                            get: { deskModel },
                            set: { next in
                                guard next != deskModel else { return }
                                deskModel = next
                                deskTouched = true
                                saved = ""
                            }
                        ),
                        placeholder: hub.t("deskWorkerModelPh"),
                        onError: { error = $0 }
                    )
                } else {
                    ModelFieldRow(
                        title: hub.t("deskWorkerModelLabel"),
                        harness: deskHarness,
                        text: Binding(
                            get: { deskModel },
                            set: { next in
                                guard next != deskModel else { return }
                                deskModel = next
                                deskTouched = true
                                saved = ""
                            }
                        ),
                        placeholder: hub.t("deskWorkerModelPh"),
                        onError: { error = $0 }
                    )
                }
            }
            HStack {
                Spacer()
                Button {
                    Task { _ = await saveWorker() }
                } label: {
                    HubLoadingLabel(loading: deskSaving) { Text(hub.t("save")) }
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground(disabled: !deskDirty || deskSaving)
                .controlSize(platformControlSize)
                .disabled(!deskDirty || deskSaving)
            }
        } header: {
            Text(hub.t("deskWorkerTitle"))
        }
    }

    private func permText(_ key: String, _ fallback: String) -> String {
        let val = hub.t(key)
        return val == key ? fallback : val
    }

    private func syncWorker() {
        guard !deskTouched, let s = hub.settings else { return }
        deskHarness = s.desktopHarness ?? ""
        deskModel = s.desktopModel ?? ""
    }

    private func registerHandlers() {
        router.registerSettingsHandlers(
            for: .desktop,
            dirty: deskDirty,
            save: { await saveWorker() },
            discard: {
                deskTouched = false
                deskHarness = hub.settings?.desktopHarness ?? ""
                deskModel = hub.settings?.desktopModel ?? ""
            }
        )
    }

    private func saveWorker() async -> Bool {
        hubDismissKeyboard()
        error = ""
        saved = ""
        deskSaving = true
        defer { deskSaving = false }
        do {
            try await hub.setDesktopWorker(harness: deskHarness, model: deskModel)
            deskTouched = false
            deskHarness = hub.settings?.desktopHarness ?? ""
            deskModel = hub.settings?.desktopModel ?? ""
            router.updateSettingsDirty(for: .desktop, dirty: false)
            saved = hub.t("deskWorkerSaved")
            saveFeedbackSeq += 1
            return true
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
            return false
        }
    }

    private func loadTargetDetails(for target: String) async {
        deskPermsLoading = true
        permBannerMsg = ""
        defer { deskPermsLoading = false }

        do {
            let st = try await hub.fetchDesktopState(target)
            selectedIsSelf = st.isSelf ?? (target == "local")
            allowPeerView = st.allowPeerView ?? true
            allowPeerControl = st.allowPeerControl ?? allowPeerView
        } catch let hubErr as HubError {
            if hubErr.code == "peer_view_disabled" {
                selectedIsSelf = false
                allowPeerView = false
                allowPeerControl = false
            }
        } catch {}

        do {
            let resp = try await hub.fetchDesktopPermissions(target)
            deskPerms = resp.items ?? []
        } catch let hubErr as HubError {
            deskPerms = []
            if hubErr.code == "peer_view_disabled" {
                permBannerMsg = hub.t("desktopPeerViewDisabled")
            } else {
                permBannerMsg = hubErr.message
            }
        } catch {
            deskPerms = []
            permBannerMsg = errText(error, hub.t("opFailed"))
        }
    }

    private func updateSharing(allowPeerView nextView: Bool?, allowPeerControl nextControl: Bool?) async {
        guard !sharingBusy else { return }
        sharingBusy = true
        defer { sharingBusy = false }
        error = ""
        saved = ""
        do {
            let updated = try await hub.updateDesktopSharing(allowPeerView: nextView, allowPeerControl: nextControl)
            if let d = updated.desktop {
                allowPeerView = d.allowPeerView
                allowPeerControl = d.allowPeerControl
            }
            saveFeedbackSeq += 1
            saved = hub.t("desktopSharingSaved")
        } catch {
            self.error = errText(error, hub.t("saveFailed"))
        }
    }

    private func reqPerm(_ id: String, openSettings: Bool) {
        error = ""
        saved = ""
        permBusyId = id
        Task {
            defer { permBusyId = "" }
            do {
                let res = try await hub.requestDesktopPermission(target: permTarget, permission: id, openSettings: openSettings)
                if let items = res.items { deskPerms = items }
                if res.openedSettings == true {
                    saved = hub.t("deskPermOpened")
                } else if res.prompted == true {
                    saved = hub.t("deskPermPrompted")
                }
            } catch {
                self.error = errText(error, hub.t("opFailed"))
            }
        }
    }
}
