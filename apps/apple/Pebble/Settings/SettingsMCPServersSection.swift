import SwiftUI

struct MCPServerSummaryItem: Codable, Identifiable, Equatable {
    let id: String
    let endpointKey: String?
    let canonicalEndpoint: String?
    let perHostCredential: Bool?
    let nodeId: String
    let sourceNode: String
    let serverId: String
    let serverName: String
    let sourceHarness: String?
    let identityId: String?
    let identityLabel: String?
    let toolCount: Int
    let status: String
    let allowed: Bool
    let denied: Bool
    let availableNodes: [String]?
    let remoteBlocked: Bool?
}

struct MCPServersResponse: Codable {
    let servers: [MCPServerSummaryItem]?
}

struct SettingsMCPServersSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @State private var servers: [MCPServerSummaryItem] = []
    @State private var loading = false
    @State private var busyID: String?

    var body: some View {
        Section {
            if servers.isEmpty {
                Text(hub.t("mcpServersEmpty"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.mute)
            } else {
                ForEach(servers) { srv in
                    HStack(alignment: .center, spacing: 10) {
                        VStack(alignment: .leading, spacing: 3) {
                            HStack(spacing: 6) {
                                Text(srv.serverName.isEmpty ? srv.serverId : srv.serverName)
                                    .font(AppFont.font(.body, weight: .semibold))
                                    .foregroundStyle(p.text)
                                if srv.remoteBlocked == true {
                                    Text(hub.t("mcpServersRemoteBlocked"))
                                        .font(AppFont.font(.caption, weight: .medium))
                                        .foregroundStyle(p.text2)
                                        .padding(.horizontal, 6)
                                        .padding(.vertical, 2)
                                        .background(p.s2, in: Capsule())
                                }
                                if srv.toolCount > 0 {
                                    Text(hub.t("mcpServersToolsCount", ["count": "\(srv.toolCount)"]))
                                        .font(AppFont.font(.caption))
                                        .foregroundStyle(p.mute)
                                }
                            }
                            let srcParts = [srv.sourceNode.isEmpty ? srv.nodeId : srv.sourceNode, srv.sourceHarness ?? ""]
                                .filter { !$0.isEmpty }
                                .joined(separator: " · ")
                            let idLabel = (srv.identityLabel?.isEmpty == false ? srv.identityLabel! : (srv.identityId ?? "default"))
                            let meta = [
                                hub.t("mcpServersSourceLbl", ["source": srcParts]),
                                hub.t("mcpServersIdentityLbl", ["identity": idLabel]),
                            ] + ((srv.availableNodes?.count ?? 0) > 1
                                ? [hub.t("mcpServersNodesLbl", ["nodes": (srv.availableNodes ?? []).joined(separator: ", ")])]
                                : [])
                            Text(meta.joined(separator: " · "))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.text2)
                                .lineLimit(2)
                        }
                        Spacer(minLength: 8)
                        Toggle(
                            "",
                            isOn: Binding(
                                get: { srv.allowed && !srv.denied },
                                set: { next in Task { await toggle(srv, enabled: next) } }
                            )
                        )
                        .labelsHidden()
                        .controlSize(platformSwitchControlSize)
                        .disabled(busyID == srv.id)
                    }
                    .frame(minHeight: platformMinHitTarget)
                }
            }
        } header: {
            HStack {
                Text(hub.t("mcpServersTitle"))
                Spacer()
                Button(hub.t("mcpServersRefreshBtn")) {
                    Task { await reload() }
                }
                .font(AppFont.font(.caption, weight: .semibold))
                .disabled(loading)
            }
        } footer: {
            Text("\(hub.t("mcpServersDesc"))\n\(hub.t("scopeHintGlobal"))")
        }
        .task {
            await reload()
        }
    }

    private func reload() async {
        guard hub.isConnected else { return }
        loading = true
        defer { loading = false }
        if let resp: MCPServersResponse = try? await hub.callAPI("/api/mcp/servers") {
            servers = resp.servers ?? []
        }
    }

    private func toggle(_ srv: MCPServerSummaryItem, enabled: Bool) async {
        busyID = srv.id
        defer { busyID = nil }
        do {
            let name = srv.serverName.isEmpty ? srv.serverId : srv.serverName
            var body: [String: Any] = ["serverName": name, "serverId": srv.serverId, "enabled": enabled]
            if let ep = srv.endpointKey, !ep.isEmpty {
                body["endpointKey"] = ep
            }
            let resp: MCPServersResponse = try await hub.callAPI(
                "/api/mcp/servers",
                method: "PATCH",
                body: body
            )
            servers = resp.servers ?? []
            hub.showToast(hub.t(enabled ? "mcpServerEnabledToast" : "mcpServerDisabledToast", ["name": name]))
        } catch {
            hub.showToast(hub.t("mcpServersUpdateFailed"))
        }
    }
}
