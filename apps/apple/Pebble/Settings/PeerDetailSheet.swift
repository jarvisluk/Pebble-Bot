import SwiftUI

struct PeerDetailSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    let peer: MeshPeerItem
    let autoIndex: Int
    let autoTotal: Int
    let selfVersion: String
    let selfCanUpdate: Bool
    let minPeerVersion: String?
    let minNodeVersion: String?
    let busy: Bool

    let onClose: () -> Void
    let onMoveAutoPeer: (String, Int) -> Void
    let onChangeScheduleMode: (String, String) -> Void
    let onOpenDesktopTarget: (String) -> Void
    let onManageHarnesses: ((String) -> Void)?
    let onPullUpdate: (MeshPeerItem) -> Void
    let onRemovePeer: (MeshPeerItem) -> Void

    private var compatText: String {
        if peer.compatStatus == "incompatible" {
            let min = peer.requiredVersion
                ?? ((peer.sourceKind == "node" ? minNodeVersion : minPeerVersion) ?? "")
            return peer.compatReason == "local_version_too_old"
                ? hub.t("devicesCompatIncompatibleLocal", ["min": min])
                : hub.t("devicesCompatIncompatiblePeer", ["min": min])
        }
        if peer.compatStatus == "outdated" {
            return hub.t("devicesCompatOutdated")
        }
        return ""
    }

    private var isActiveUpdateState: Bool {
        switch peer.updateState {
        case "downloading", "verifying", "waiting_idle", "draining", "restarting":
            return true
        default:
            return false
        }
    }

    private var versionSummary: String {
        let osArch = [peer.os ?? "", peer.arch ?? ""].filter { !$0.isEmpty }.joined(separator: "/")
        let ver = (peer.version?.isEmpty == false) ? "v\(peer.version!)" : ""
        let state = isActiveUpdateState ? hub.t("devicesUpdatingState") : compatText
        return [osArch, ver, state].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    private var canOpenDesktop: Bool {
        guard let target = peer.desktopTarget, !target.isEmpty else { return false }
        return peer.isSelf || (peer.online && peer.compatStatus != "incompatible")
    }

    var body: some View {
        HubSheetScaffold(title: peer.name, onClose: onClose) {
            Form {
                Section {
                    LabeledContent(hub.t("statusLabel")) {
                        HStack(spacing: 6) {
                            if hub.isThisDevicePeer(peer) {
                                Tag(text: hub.t("meshThisDeviceBadge"), bg: p.s2, fg: p.text)
                            }
                            Tag(
                                text: peer.online ? hub.t("online") : hub.t("offline"),
                                bg: peer.online ? p.sage : p.s1,
                                fg: peer.online ? p.sageInk : p.mute
                            )
                            if peer.onBattery == true {
                                Tag(text: hub.t("meshBatteryBadge"), bg: p.s1, fg: p.mute)
                            }
                        }
                    }
                    if !versionSummary.isEmpty {
                        LabeledContent(hub.t("devicesVersion"), value: versionSummary)
                    }
                    if let rtt = peer.rttMs, rtt > 0 {
                        LabeledContent("RTT", value: "\(rtt) ms")
                    }
                }

                Section {
                    if peer.scheduleMode == "client_only" {
                        LabeledContent(hub.t("meshScheduleSection")) {
                            Tag(text: hub.t("meshScheduleClientOnly"), bg: p.s1, fg: p.mute)
                        }
                        Text(hub.t("nodePriorityClientOnlyDesc"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                    } else {
                        Picker(
                            hub.t("meshScheduleSection"),
                            selection: Binding(
                                get: { peer.scheduleMode },
                                set: { next in
                                    guard next != peer.scheduleMode else { return }
                                    onChangeScheduleMode(peer.id, next)
                                }
                            )
                        ) {
                            Text(
                                peer.scheduleMode == "auto" && peer.scheduleRank > 0
                                    ? "\(hub.t("meshScheduleAuto")) · #\(peer.scheduleRank)"
                                    : hub.t("meshScheduleAuto")
                            ).tag("auto")
                            Text(hub.t("meshScheduleOnDemand")).tag("on_demand")
                        }
                        .pickerStyle(.segmented)
                        .disabled(busy)

                        if peer.scheduleMode == "auto" && autoTotal > 1 {
                            HStack(spacing: 10) {
                                Button {
                                    onMoveAutoPeer(peer.id, -1)
                                } label: {
                                    Label(hub.t("meshMoveUp"), systemImage: "arrow.up")
                                }
                                .buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                                .disabled(busy || autoIndex <= 0)

                                Button {
                                    onMoveAutoPeer(peer.id, 1)
                                } label: {
                                    Label(hub.t("meshMoveDown"), systemImage: "arrow.down")
                                }
                                .buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                                .disabled(busy || autoIndex < 0 || autoIndex >= autoTotal - 1)
                            }
                        } else if peer.scheduleMode == "on_demand" {
                            Text(hub.t("meshOnDemandHint"))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                        }
                    }
                } header: {
                    Text(hub.t("meshScheduleSection"))
                }

                Section {
                    let allowView = peer.allowPeerView ?? true
                    let allowCtrl = peer.allowPeerControl ?? allowView
                    let allowIntranet = peer.allowPeerIntranet ?? true
                    LabeledContent(hub.t("desktopAllowPeerView")) {
                        Tag(
                            text: allowView ? hub.t("desktopSharingAllowed") : hub.t("desktopSharingBlocked"),
                            bg: allowView ? p.sage : p.s1,
                            fg: allowView ? p.sageInk : p.mute
                        )
                    }
                    LabeledContent(hub.t("desktopAllowPeerControl")) {
                        Tag(
                            text: allowCtrl ? hub.t("desktopSharingAllowed") : hub.t("desktopSharingBlocked"),
                            bg: allowCtrl ? p.sage : p.s1,
                            fg: allowCtrl ? p.sageInk : p.mute
                        )
                    }
                    LabeledContent(hub.t("intranetAllowPeerAccessShort")) {
                        Tag(
                            text: allowIntranet ? hub.t("desktopSharingAllowed") : hub.t("desktopSharingBlocked"),
                            bg: allowIntranet ? p.sage : p.s1,
                            fg: allowIntranet ? p.sageInk : p.mute
                        )
                    }
                } header: {
                    Text(hub.t("desktopSharingTitle"))
                }

                let harnesses = peer.harnesses ?? []
                let embedModels = peer.embeddingModels ?? []
                let workspaces = peer.workspaces ?? []
                let bots = peer.activeBots ?? []
                if !harnesses.isEmpty || !embedModels.isEmpty || !workspaces.isEmpty || !bots.isEmpty {
                    Section {
                        if !harnesses.isEmpty {
                            LabeledContent(hub.t("nodeHarnesses"), value: harnesses.joined(separator: ", "))
                        }
                        if !embedModels.isEmpty {
                            LabeledContent(hub.t("meshEmbeddingLabel")) {
                                FlowLayout(spacing: 6) {
                                    ForEach(embedModels, id: \.self) { m in
                                        Tag(
                                            text: peer.embeddingWarm == true ? "\(m) · \(hub.t("meshEmbeddingWarm"))" : m,
                                            bg: peer.embeddingWarm == true ? p.sage : p.s1,
                                            fg: peer.embeddingWarm == true ? p.sageInk : p.text2
                                        )
                                    }
                                }
                            }
                        }
                        if !bots.isEmpty {
                            LabeledContent(
                                hub.t("meshActiveBots"),
                                value: bots.map { $0.name ?? $0.id }.joined(separator: ", ")
                            )
                        }
                        ForEach(workspaces) { ws in
                            LabeledContent(ws.name) {
                                Text(ws.path)
                                    .font(AppFont.font(.caption, design: .monospaced))
                                    .foregroundStyle(p.mute)
                            }
                        }
                    } header: {
                        Text(hub.t("meshCapabilitiesSection"))
                    }
                }

                if canOpenDesktop
                    || (peer.scheduleMode != "client_only" && onManageHarnesses != nil)
                    || (!peer.isSelf && peer.online && selfCanUpdate && !selfVersion.isEmpty && (peer.version?.isEmpty == false) && isSemVerNewer(peer.version!, than: selfVersion))
                    || (peer.canRemove == true)
                {
                    Section {
                        if peer.scheduleMode != "client_only", let onManageHarnesses {
                            Button {
                                onClose()
                                onManageHarnesses(peer.id)
                            } label: {
                                Label(hub.t("engineManageThisDevice"), systemImage: "cpu")
                            }
                        }

                        if canOpenDesktop, let target = peer.desktopTarget {
                            Button {
                                onClose()
                                onOpenDesktopTarget(target)
                            } label: {
                                Label(hub.t("meshOpenDesktopControl"), systemImage: "display")
                            }
                        }

                        if !peer.isSelf,
                           peer.online,
                           selfCanUpdate,
                           !selfVersion.isEmpty,
                           let ver = peer.version,
                           !ver.isEmpty,
                           isSemVerNewer(ver, than: selfVersion)
                        {
                            Button(hub.t("devicesPullUpdateFromPeer", ["version": ver])) {
                                onPullUpdate(peer)
                            }
                            .disabled(busy)
                        }

                        if peer.canRemove == true {
                            Button(hub.t("devicesRemoveHost"), role: .destructive) {
                                onRemovePeer(peer)
                            }
                            .disabled(busy)
                        }
                    }
                }
            }
            .hubForm()
        }
    }
}
