#if os(macOS)
import SwiftUI

struct MacSetupView: View {
    @Environment(HubStore.self) private var hub
    @Environment(DesktopHostManager.self) private var host
    @Environment(\.palette) private var p

    @State private var joinExpanded = false
    @State private var inviteLink = ""
    @State private var localErr = ""

    private var snap: DesktopHostSnapshot { host.snapshot }

    private var isStarting: Bool {
        snap.statusState == "starting" || (!snap.status.isEmpty && snap.activeUrl.isEmpty)
    }

    private var errorMessage: String {
        if !localErr.isEmpty { return localErr }
        if !host.daemonError.isEmpty { return host.daemonError }
        if snap.statusState == "error", !snap.statusError.isEmpty { return snap.statusError }
        return ""
    }

    var body: some View {
        GeometryReader { geo in
            ScrollView {
                VStack(spacing: 24) {
                    Spacer(minLength: 16)

                    VStack(spacing: 12) {
                        BotAvatar(
                            id: "assistant",
                            size: 96,
                            color: pebbleColor,
                            busy: isStarting || snap.pendingLanJoin != nil,
                            interactive: true
                        )
                        Text("Pebble")
                            .font(AppFont.font(.hero, weight: .bold))
                            .foregroundStyle(p.text)
                        Text(hub.t("meshOnboardSub"))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.text2)
                            .multilineTextAlignment(.center)
                    }

                    if !host.ready && errorMessage.isEmpty {
                        VStack(spacing: 10) {
                            ProgressView()
                            Text(hub.t("macModeStarting"))
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.text2)
                        }
                        .padding(.vertical, 24)
                    } else if isStarting {
                        VStack(spacing: 10) {
                            ProgressView()
                            Text(snap.status.isEmpty ? hub.t("macModeStarting") : snap.status)
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.text2)
                        }
                        .padding(.vertical, 24)
                    } else if let pending = snap.pendingLanJoin {
                        pendingLanCard(pending)
                    } else {
                        VStack(spacing: 12) {
                            if let legacy = snap.legacyRemoteLink, !legacy.isEmpty {
                                legacyMigrateCard(legacy)
                            }
                            lanDiscoveryCard
                            createMeshCard
                            joinMeshCard
                        }
                    }

                    if !errorMessage.isEmpty {
                        VStack(spacing: 10) {
                            StatusText(text: errorMessage)
                            if !host.ready {
                                Button(hub.t("retry")) {
                                    localErr = ""
                                    host.startDaemonIfNeeded()
                                }
                                .buttonStyle(.borderedProminent)
                                .tint(p.accent)
                                .hubProminentForeground()
                                .controlSize(platformControlSize)
                            }
                        }
                        .padding(14)
                        .frame(maxWidth: .infinity)
                        .background(p.card, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                    }

                    Spacer(minLength: 16)
                }
                .frame(maxWidth: 480)
                .padding(.horizontal, 24)
                .padding(.vertical, 16)
                .frame(maxWidth: .infinity, minHeight: geo.size.height)
            }
        }
        .background(p.page)
        .navigationTitle("")
        .task(id: host.ready) {
            if host.ready {
                await host.discoverLANPeers()
            }
        }
    }

    private func legacyMigrateCard(_ legacyLink: String) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 10) {
                Image(systemName: "arrow.triangle.2.circlepath.circle")
                    .font(AppFont.font(.title, weight: .semibold))
                    .foregroundStyle(p.accent)
                VStack(alignment: .leading, spacing: 2) {
                    Text(hub.t("meshLegacyMigrateTitle"))
                        .font(AppFont.font(.cardTitle, weight: .semibold))
                        .foregroundStyle(p.text)
                    Text(hub.t("meshLegacyMigrateDesc"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.text2)
                }
                Spacer()
            }
            Text(legacyLink)
                .font(AppFont.font(.caption, design: .monospaced))
                .foregroundStyle(p.mute)
                .lineLimit(1)
                .truncationMode(.middle)
            Button {
                localErr = ""
                Task { await host.joinMesh(link: legacyLink) }
            } label: {
                Text(hub.t("meshLegacyMigrateBtn"))
                    .font(AppFont.font(.body, weight: .semibold))
                    .frame(maxWidth: .infinity)
            }
            .buttonStyle(.borderedProminent)
            .tint(p.accent)
            .hubProminentForeground(disabled: !host.ready)
            .controlSize(platformControlSize)
            .disabled(!host.ready)
        }
        .padding(16)
        .background(p.card, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
    }

    private func pendingLanCard(_ pending: LANJoinPending) -> some View {
        VStack(spacing: 14) {
            Text(hub.t("lanJoinWaitTitle"))
                .font(AppFont.font(.cardTitle, weight: .semibold))
                .foregroundStyle(p.text)
            Text(hub.t("lanJoinWaitDesc", ["host": pending.inviterName ?? "Pebble"]))
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.text2)
                .multilineTextAlignment(.center)
            VStack(spacing: 4) {
                Text(hub.t("lanJoinCodeLabel"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                Text(pending.sasCode)
                    .font(AppFont.font(.hero, weight: .bold, design: .monospaced))
                    .foregroundStyle(p.text)
            }
            .frame(maxWidth: .infinity)
            .padding(16)
            .background(p.s1, in: RoundedRectangle(cornerRadius: 14, style: .continuous))

            Button(hub.t("lanJoinCancelBtn")) {
                Task { await host.cancelLANJoin() }
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
        }
        .padding(18)
        .background(p.card, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
    }

    private var lanDiscoveryCard: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack(spacing: 8) {
                Image(systemName: "wifi")
                    .font(AppFont.font(.cardTitle, weight: .semibold))
                    .foregroundStyle(p.text)
                Text(hub.t("lanDiscoverTitle"))
                    .font(AppFont.font(.cardTitle, weight: .semibold))
                    .foregroundStyle(p.text)
                Spacer()
                Button(host.lanScanning ? hub.t("lanDiscoverScanning") : hub.t("lanDiscoverScan")) {
                    Task { await host.discoverLANPeers() }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(host.lanScanning || !host.ready)
            }

            if host.lanGroups.isEmpty {
                Text(host.lanScanning ? hub.t("lanDiscoverScanning") : hub.t("lanDiscoverEmpty"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
            } else {
                VStack(spacing: 8) {
                    ForEach(host.lanGroups) { group in
                        HStack(spacing: 10) {
                            VStack(alignment: .leading, spacing: 2) {
                                HStack(spacing: 6) {
                                    Text(group.primaryPeer.name)
                                        .font(AppFont.font(.body, weight: .semibold))
                                        .foregroundStyle(p.text)
                                    if group.peers.count > 1 {
                                        Tag(text: "\(group.peers.count)", bg: p.s1, fg: p.text2)
                                    }
                                }
                                Text(group.primaryPeer.addrs.first ?? group.primaryPeer.meshLink)
                                    .font(AppFont.font(.caption, design: .monospaced))
                                    .foregroundStyle(p.mute)
                                    .lineLimit(1)
                                    .truncationMode(.middle)
                            }
                            Spacer()
                            Button(hub.t("lanJoinBtn")) {
                                localErr = ""
                                Task { await host.startLANJoin(targetLink: group.primaryPeer.meshLink) }
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(p.accent)
                            .hubProminentForeground(disabled: !host.ready)
                            .controlSize(platformControlSize)
                            .disabled(!host.ready)
                        }
                        .padding(10)
                        .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                    }
                }
            }
        }
        .padding(16)
        .background(p.card, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
    }

    private var createMeshCard: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 10) {
                Image(systemName: "laptopcomputer")
                    .font(AppFont.font(.title, weight: .semibold))
                    .foregroundStyle(p.text)
                VStack(alignment: .leading, spacing: 2) {
                    Text(hub.t("meshCreateTitle"))
                        .font(AppFont.font(.cardTitle, weight: .semibold))
                        .foregroundStyle(p.text)
                    Text(hub.t("meshCreateDesc"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.text2)
                }
                Spacer()
            }
            Button {
                localErr = ""
                Task { await host.startLocal() }
            } label: {
                Text(hub.t("meshCreateBtn"))
                    .font(AppFont.font(.body, weight: .semibold))
                    .frame(maxWidth: .infinity)
            }
            .buttonStyle(.borderedProminent)
            .tint(p.accent)
            .hubProminentForeground(disabled: !host.ready)
            .controlSize(platformControlSize)
            .disabled(!host.ready)
            .keyboardShortcut(.defaultAction)
        }
        .padding(16)
        .background(p.card, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
    }

    private var joinMeshCard: some View {
        VStack(alignment: .leading, spacing: 12) {
            Button {
                withAnimation(.easeOut(duration: 0.2)) {
                    joinExpanded.toggle()
                }
            } label: {
                HStack(spacing: 10) {
                    Image(systemName: "network")
                        .font(AppFont.font(.title, weight: .semibold))
                        .foregroundStyle(p.text)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(hub.t("meshJoinTitle"))
                            .font(AppFont.font(.cardTitle, weight: .semibold))
                            .foregroundStyle(p.text)
                        Text(hub.t("meshJoinDesc"))
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(p.text2)
                    }
                    Spacer()
                    Image(systemName: joinExpanded ? "chevron.up" : "chevron.down")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                }
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityValue(joinExpanded ? hub.t("collapse") : hub.t("expand"))
            .accessibilityHint(hub.t("meshJoinDesc"))

            if joinExpanded {
                Rectangle().fill(p.s2).frame(height: 1)
                VStack(alignment: .leading, spacing: 10) {
                    HStack(spacing: 8) {
                        TextField(hub.t("meshJoinInvitePh"), text: $inviteLink)
                            .textFieldStyle(HubMacTextFieldStyle())
                            .monoInput()
                        Button(hub.t("pasteLinkBtn")) {
                            let clip = readClipboardString()
                                .trimmingCharacters(in: .whitespacesAndNewlines)
                                .replacingOccurrences(of: "[\\r\\n]+", with: "", options: .regularExpression)
                            if !clip.isEmpty { inviteLink = clip }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                    }

                    Text(hub.t("meshJoinInviteHint"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)

                    let canJoin = host.ready && !inviteLink.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    Button {
                        let trimmed = inviteLink.trimmingCharacters(in: .whitespacesAndNewlines)
                        guard !trimmed.isEmpty else {
                            localErr = hub.t("enterValidAddr")
                            return
                        }
                        localErr = ""
                        Task { await host.joinMesh(link: trimmed) }
                    } label: {
                        Text(hub.t("meshJoinBtn"))
                            .font(AppFont.font(.body, weight: .semibold))
                            .frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground(disabled: !canJoin)
                    .controlSize(platformControlSize)
                    .disabled(!canJoin)
                }
            }
        }
        .padding(16)
        .background(p.card, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
    }
}
#endif
