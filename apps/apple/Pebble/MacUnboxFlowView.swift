import SwiftUI

struct MacUnboxFlowView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var onDone: () -> Void

    private enum Step: String, CaseIterable {
        case device
        case permissions
        case invite
    }

    @State private var step: Step = .device
    @State private var deviceName = ""
    @State private var priorityTier = "standard"
    @State private var selectedHarness = ""
    @State private var invite: MeshInviteRecord?
    @State private var inviteQRData: Data?
    @State private var inviteBusy = false
    @State private var saving = false
    @State private var err = ""

    private var isJoinedPeerLocalSetup: Bool {
        (hub.settings?.onboarding?.meshInitialized ?? false) && (hub.settings?.onboarding?.needsLocalSetup ?? false)
    }

    private var steps: [Step] {
        isJoinedPeerLocalSetup ? [.device, .permissions] : [.device, .permissions, .invite]
    }

    private var stepIndex: Int {
        steps.firstIndex(of: step) ?? 0
    }

    var body: some View {
        VStack(spacing: 0) {
            if step == .permissions {
                UnboxPermissionsView(
                    onBack: stepIndex > 0 ? { step = steps[stepIndex - 1] } : nil,
                    onSkip: { Task { await finish() } },
                    continueTitleKey: stepIndex + 1 < steps.count ? "ubNext" : "ubFinish",
                    footerInWizard: true,
                    onDone: {
                        if stepIndex + 1 < steps.count {
                            step = steps[stepIndex + 1]
                        } else {
                            Task { await finish() }
                        }
                    }
                )
            } else {
                ScrollView {
                    VStack(spacing: 20) {
                        VStack(spacing: 8) {
                            BotAvatar(id: "assistant", size: 64, color: pebbleColor, busy: saving || inviteBusy, interactive: true)
                            Text(step == .device ? hub.t("ubDeviceTitle") : hub.t("meshInviteTitle"))
                                .font(AppFont.font(.hero, weight: .bold))
                                .foregroundStyle(p.text)
                            Text(step == .device ? hub.t("ubDeviceSub") : hub.t("meshInviteSub"))
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.text2)
                                .multilineTextAlignment(.center)
                        }
                        .padding(.top, 20)

                        if step == .device {
                            deviceStepContent
                        } else {
                            inviteStepContent
                        }

                        if !err.isEmpty {
                            StatusText(text: err)
                        }
                    }
                    .frame(maxWidth: 560)
                    .padding(.horizontal, 24)
                    .padding(.vertical, 12)
                    .frame(maxWidth: .infinity)
                }

                Rectangle().fill(p.s2).frame(height: 0.5)

                HStack(spacing: 12) {
                    if stepIndex > 0 {
                        Button(hub.t("ubPrev")) {
                            step = steps[stepIndex - 1]
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(saving)
                    } else {
                        Button(hub.t("ubSkip")) {
                            Task { await finish() }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .disabled(saving)
                    }
                    Spacer()
                    Button(stepIndex == steps.count - 1 ? hub.t("ubFinish") : hub.t("ubNext")) {
                        Task { await advance() }
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground(disabled: saving)
                    .controlSize(platformControlSize)
                    .disabled(saving)
                }
                .frame(maxWidth: 560)
                .padding(.horizontal, 24)
                .padding(.vertical, 14)
                .frame(maxWidth: .infinity)
                .background(p.page)
            }
        }
        .background(p.page)
        .task {
            if let ob = hub.settings?.onboarding {
                if deviceName.isEmpty {
                    deviceName = ob.deviceName ?? hub.settings?.node?.name ?? ""
                }
                priorityTier = ob.priorityTier ?? ob.recommendedTier ?? hub.settings?.node?.priorityTier ?? "standard"
            }
            if selectedHarness.isEmpty {
                let harnesses = hub.settings?.harnesses ?? []
                selectedHarness = harnesses.first(where: { $0.installed == true && $0.authStatus != "needs_login" })?.id
                    ?? harnesses.first(where: { $0.installed == true })?.id
                    ?? hub.settings?.defaultHarness
                    ?? ""
            }
        }
        .task(id: step) {
            if step == .invite && invite == nil {
                await generateInvite()
            }
        }
    }

    private var deviceStepContent: some View {
        VStack(alignment: .leading, spacing: 14) {
            let meshReady = (hub.settings?.onboarding?.meshReadyHarnesses ?? []).filter { item in
                (item.peers ?? []).contains { !($0.isSelf ?? false) }
            }
            if !meshReady.isEmpty {
                VStack(alignment: .leading, spacing: 8) {
                    Text(hub.t("ubMeshHarnessesReadyTitle"))
                        .font(AppFont.font(.cardTitle, weight: .semibold))
                        .foregroundStyle(p.text)
                    Text(hub.t("ubMeshHarnessesReadyDesc"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.text2)
                    FlowLayout(spacing: 6) {
                        ForEach(meshReady) { item in
                            let peersText = (item.peers ?? [])
                                .filter { !($0.isSelf ?? false) }
                                .map { $0.name.isEmpty ? $0.id : $0.name }
                                .joined(separator: ", ")
                            Tag(text: peersText.isEmpty ? item.label : "\(item.label) · \(peersText)", bg: p.sage, fg: p.sageInk)
                        }
                    }
                }
                .padding(16)
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(p.card, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
            }

            VStack(alignment: .leading, spacing: 10) {
                Text(hub.t("ubDeviceNameLbl"))
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.text2)
                TextField("MacBook Pro", text: $deviceName)
                    .frame(minHeight: platformMinHitTarget)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 6)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            }
            .padding(16)
            .background(p.card, in: RoundedRectangle(cornerRadius: 18, style: .continuous))

            VStack(alignment: .leading, spacing: 10) {
                Text(hub.t("ubDeviceTierLbl"))
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.text2)
                Picker(hub.t("ubDeviceTierLbl"), selection: $priorityTier) {
                    Text(hub.t("nodePriorityPrimary")).tag("primary")
                    Text(hub.t("nodePriorityStandard")).tag("standard")
                    Text(hub.t("nodePriorityOnDemand")).tag("on_demand")
                }
                .labelsHidden()
                .pickerStyle(.segmented)
                Text(tierDesc(priorityTier))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
            }
            .padding(16)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(p.card, in: RoundedRectangle(cornerRadius: 18, style: .continuous))

            if !isJoinedPeerLocalSetup {
                let installed = (hub.settings?.harnesses ?? []).filter { $0.installed == true }
                if !installed.isEmpty {
                    VStack(alignment: .leading, spacing: 10) {
                        Text(hub.t("ubInstalledGroup"))
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(p.text2)
                        FlowLayout(spacing: 8) {
                            ForEach(installed, id: \.id) { h in
                                let sel = selectedHarness == h.id
                                let label = (h.label ?? "").isEmpty ? h.id : (h.label ?? h.id)
                                if sel {
                                    Button(label) { selectedHarness = h.id }
                                        .buttonStyle(.borderedProminent)
                                        .tint(p.accent)
                                        .hubProminentForeground()
                                        .controlSize(platformControlSize)
                                } else {
                                    Button(label) { selectedHarness = h.id }
                                        .buttonStyle(.bordered)
                                        .controlSize(platformControlSize)
                                }
                            }
                        }
                    }
                    .padding(16)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(p.card, in: RoundedRectangle(cornerRadius: 18, style: .continuous))
                }
            }
        }
    }

    private var inviteStepContent: some View {
        VStack(spacing: 14) {
            if let data = inviteQRData, let img = PlatformImage(data: data) {
                Image(platform: img)
                    .interpolation(.none)
                    .resizable()
                    .scaledToFit()
                    .frame(width: 196, height: 196)
                    .padding(12)
                    .background(Color.white, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
            } else if inviteBusy {
                ProgressView()
                    .padding(.vertical, 32)
            }
            if let inv = invite {
                Text(hub.t("meshInviteExpires"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.sageInk)
                Text(inv.uri)
                    .font(AppFont.font(.caption, design: .monospaced))
                    .foregroundStyle(p.text2)
                    .lineLimit(2)
                    .truncationMode(.middle)
                    .padding(10)
                    .frame(maxWidth: .infinity)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                HStack(spacing: 10) {
                    Button(hub.t("meshInviteRefresh")) {
                        Task { await generateInvite() }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    Button(hub.t("meshInviteCopy")) {
                        copyToClipboard(inv.uri)
                        hub.showToast(hub.t("meshInviteCopied"))
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground()
                    .controlSize(platformControlSize)
                }
            }
        }
        .padding(18)
        .frame(maxWidth: .infinity)
        .background(p.card, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
    }

    private func tierDesc(_ tier: String) -> String {
        switch tier {
        case "primary": return hub.t("ubDeviceTierPrimaryDesc")
        case "on_demand": return hub.t("ubDeviceTierOnDemandDesc")
        default: return hub.t("ubDeviceTierStandardDesc")
        }
    }

    private func generateInvite() async {
        inviteBusy = true
        err = ""
        defer { inviteBusy = false }
        do {
            let inv = try await hub.createMeshInvite()
            invite = inv
            inviteQRData = await hub.fetchMeshInviteQRData(inv)
        } catch {
            err = errText(error, hub.t("opFailed"))
        }
    }

    private func advance() async {
        err = ""
        if stepIndex + 1 < steps.count {
            step = steps[stepIndex + 1]
            return
        }
        await finish()
    }

    private func finish() async {
        saving = true
        err = ""
        defer { saving = false }
        do {
            try await hub.completeLocalOnboarding(
                deviceName: deviceName,
                priorityTier: priorityTier,
                defaultHarness: isJoinedPeerLocalSetup ? nil : (selectedHarness.isEmpty ? nil : selectedHarness)
            )
            PermissionsManager.shared.markUnboxDone()
            onDone()
        } catch {
            err = errText(error, hub.t("opFailed"))
        }
    }
}
