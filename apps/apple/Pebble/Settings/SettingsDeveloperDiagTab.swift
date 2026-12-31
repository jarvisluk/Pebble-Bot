import SwiftUI

struct SettingsDeveloperDiagTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Binding var error: String
    @Binding var saved: String
    @Binding var confirm: ConfirmItem?

    @State private var selectedHostId: String = ""
    @State private var showDebugLogs = false
    @State private var diagUploading = false
    @State private var diagUploadNotice = ""

    private struct HostOption: Identifiable, Equatable {
        let id: String
        let name: String
        let isSelf: Bool
        let offline: Bool
    }

    private var selfHostId: String {
        (hub.serverInfo?.hostId ?? hub.settings?.node?.id ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var hostOptions: [HostOption] {
        var out: [HostOption] = []
        var seen = Set<String>()
        let selfId = selfHostId
        let selfName = (hub.settings?.node?.name ?? hub.settings?.onboarding?.deviceName ?? selfId)
            .trimmingCharacters(in: .whitespacesAndNewlines)
        if !selfId.isEmpty {
            seen.insert(selfId)
            out.append(HostOption(
                id: selfId,
                name: selfName.isEmpty ? hub.t("devicesCurrentConnectedBadge") : selfName,
                isSelf: true,
                offline: false
            ))
        }
        for n in hub.nodes {
            let nid = n.id.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !nid.isEmpty, !seen.contains(nid) else { continue }
            seen.insert(nid)
            let label = (n.name ?? n.hostname ?? nid).trimmingCharacters(in: .whitespacesAndNewlines)
            out.append(HostOption(
                id: nid,
                name: label.isEmpty ? nid : label,
                isSelf: nid == selfId,
                offline: n.connected != true
            ))
        }
        return out
    }

    private var effectiveHost: HostOption {
        if !selectedHostId.isEmpty, let match = hostOptions.first(where: { $0.id == selectedHostId }) {
            return match
        }
        if let first = hostOptions.first { return first }
        return HostOption(id: selfHostId, name: hub.t("devicesCurrentConnectedBadge"), isSelf: true, offline: false)
    }

    private var peerIdParam: String? {
        effectiveHost.isSelf || effectiveHost.id.isEmpty ? nil : effectiveHost.id
    }

    var body: some View {
        Group {
            switch router.diagnosticsSubTab {
            case .logs:
                systemAndProtocolSection
                if hub.isConnected && hub.supports("debug.logs") {
                    diagnosticsLogsSection
                }
                if hub.isConnected {
                    SettingsConfigSnapshotsSection(peerId: peerIdParam, disabled: effectiveHost.offline)
                }
            case .cache:
                if hub.isConnected {
                    SettingsContextTab(mode: .diagnostics, error: $error, saved: $saved, confirm: $confirm)
                } else {
                    Section {
                        Text(hub.t("notConnectedHost")).foregroundStyle(p.mute)
                    }
                }
            case .eval:
                if hub.isConnected {
                    SettingsHarnessEvalSection()
                } else {
                    Section {
                        Text(hub.t("notConnectedHost")).foregroundStyle(p.mute)
                    }
                }
            }
        }
        .sheet(isPresented: $showDebugLogs) {
            SettingsDiagnosticsSheet(
                peerId: peerIdParam,
                hostName: effectiveHost.name,
                onClose: { showDebugLogs = false }
            )
            .hubSheetFrame(width: 640, height: 520)
        }
    }

    private var systemAndProtocolSection: some View {
        Section {
            if hostOptions.count > 1 {
                HubMenuPicker(
                    title: hub.t("diagTargetHostLabel"),
                    selection: Binding(
                        get: { effectiveHost.id },
                        set: { selectedHostId = $0 }
                    ),
                    options: hostOptions.map { h in
                        let suffix = h.isSelf ? " (\(hub.t("devicesCurrentConnectedBadge")))" : (h.offline ? " (\(hub.t("offline")))" : "")
                        return (h.id, "\(h.name)\(suffix)")
                    }
                )
            }
            LabeledContent(hub.t("appVersionLbl")) {
                Text(platformAppVersionString)
                    .foregroundStyle(p.text2)
                    .textSelection(.enabled)
            }
            LabeledContent(hub.t("clientVersionLbl")) {
                Text("v\(ClientProtocol.current)")
                    .foregroundStyle(p.text2)
                    .textSelection(.enabled)
            }
            LabeledContent(hub.t("serverVersionLbl")) {
                Text(formatVersionWithCommit(hub.serverInfo?.version, commit: hub.serverInfo?.commit))
                    .foregroundStyle(p.text2)
                    .textSelection(.enabled)
            }
        } header: {
            Text(hub.t("diagSystemInfoSection"))
        } footer: {
            Text(hub.t("diagScopeHint"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
        }
    }

    private var diagnosticsLogsSection: some View {
        let canSyncLogs = hub.isConnected && hub.supports("debug.logs") && !effectiveHost.offline
        return Section {
            FlowLayout(spacing: 8) {
                Button(hub.t("debugLogsOpenBtn")) { showDebugLogs = true }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground(disabled: effectiveHost.offline)
                    .controlSize(platformControlSize)
                    .disabled(effectiveHost.offline)
                Button(hub.t("debugLogsUploadBtn")) {
                    diagUploading = true
                    diagUploadNotice = ""
                    Task {
                        let n = await ClientDiagnosticsLogger.shared.flushNow(includeRecentIfEmpty: true)
                        diagUploadNotice = hub.t("debugLogsUploaded", ["n": n])
                        diagUploading = false
                    }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(diagUploading || !canSyncLogs)
            }
            if !diagUploadNotice.isEmpty {
                Text(diagUploadNotice)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.text2)
            }
        } header: {
            Text(hub.t("debugLogsSection"))
        } footer: {
            Text(hub.t("debugLogsDesc"))
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
        }
    }
}
