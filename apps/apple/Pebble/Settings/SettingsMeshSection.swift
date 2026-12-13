import SwiftUI

struct SettingsLocalPrioritySection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    @Binding var busy: String
    @Binding var error: String
    @Binding var saved: String

    private var priorityOptions: [(String, String)] {
        NodePriorityTiers.ordered.map { ($0, hub.t(NodePriorityTiers.labelKey($0))) }
    }

    var body: some View {
        if hub.isConnected {
            let currentTier = NodePriorityTiers.normalize(hub.settings?.node?.priorityTier)
            Section {
                VStack(alignment: .leading, spacing: 3) {
                    HubMenuPicker(
                        title: hub.t("nodePriorityLabel"),
                        selection: Binding(
                            get: { currentTier },
                            set: { next in
                                guard next != currentTier else { return }
                                savePriority(next)
                            }
                        ),
                        options: priorityOptions,
                        disabled: busy == "node:localPriority"
                    )
                    Text(hub.t(NodePriorityTiers.descKey(currentTier)))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)
                }
            } header: {
                Text(hub.t("nodePriorityLabel"))
            } footer: {
                Text(hub.t("nodePriorityHint"))
            }
        }
    }

    private func savePriority(_ tier: String) {
        error = ""
        saved = ""
        busy = "node:localPriority"
        Task {
            defer { busy = "" }
            do {
                _ = try await hub.saveLocalNodePriority(tier: tier)
            } catch {
                self.error = errText(error, hub.t("saveFailed"))
            }
        }
    }
}

struct SettingsPeerMeshSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    @Binding var saved: String
    @State private var refreshing = false

    private var mesh: MeshStatus? {
        hub.meshStatus ?? hub.settings?.mesh
    }

    var body: some View {
        if hub.isConnected, let mesh {
            Section {
                LabeledContent(hub.t("networkMeshPeerId")) {
                    HStack(spacing: 6) {
                        if !mesh.peerId.isEmpty {
                            Text(mesh.peerId)
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(p.text2)
                                .lineLimit(1)
                                .truncationMode(.middle)
                                .textSelection(.enabled)
                            Button {
                                copyToClipboard(mesh.peerId)
                                saved = hub.t("copied")
                            } label: {
                                Image(systemName: "doc.on.doc")
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.mute)
                                    .hubTouchTarget()
                            }
                            .buttonStyle(.borderless)
                            .accessibilityLabel(hub.t("copy"))
                            .help(hub.t("copy"))
                        } else {
                            Text("—")
                                .foregroundStyle(p.mute)
                        }
                    }
                }

                LabeledContent(hub.t("networkMeshConnectedPeers")) {
                    HStack(spacing: 6) {
                        Text("\(mesh.connectedPeers.count)")
                            .font(AppFont.font(.secondary, design: .monospaced))
                            .foregroundStyle(p.text2)
                        Tag(
                            text: mesh.enabled ? hub.t("online") : hub.t("tailcatDisabled"),
                            bg: mesh.enabled ? p.sage : p.s2,
                            fg: mesh.enabled ? p.sageInk : .secondary
                        )
                    }
                }

                LabeledContent(hub.t("networkMeshEventLogSync")) {
                    Text("\(mesh.eventLogCount)")
                        .font(AppFont.font(.secondary, design: .monospaced))
                        .foregroundStyle(p.text2)
                }

                if let meshErr = mesh.error?.trimmingCharacters(in: .whitespacesAndNewlines), !meshErr.isEmpty {
                    StatusText(text: meshErr, error: true)
                }
            } header: {
                HStack {
                    Text(hub.t("networkMeshTitle"))
                    Spacer()
                    Button {
                        Task { await refreshMesh() }
                    } label: {
                        Image(systemName: "arrow.clockwise")
                            .hubTouchTarget()
                    }
                    .buttonStyle(.borderless)
                    .disabled(refreshing)
                    .accessibilityLabel(hub.t("refresh"))
                    .help(hub.t("refresh"))
                }
            }
        }
    }

    private func refreshMesh() async {
        refreshing = true
        defer { refreshing = false }
        _ = try? await hub.refreshMeshStatus()
    }
}
