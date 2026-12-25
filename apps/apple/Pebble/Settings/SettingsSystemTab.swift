import SwiftUI

struct SettingsSystemTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @State private var notesExpanded = false
    @State private var showDebugLogs = false
    @State private var diagUploading = false
    @State private var diagUploadNotice = ""

    private static let isoFractionalFormatter: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()

    private static let isoBasicFormatter = ISO8601DateFormatter()

    private static let checkedAtDateFormatter: DateFormatter = {
        let df = DateFormatter()
        df.dateStyle = .short
        df.timeStyle = .short
        return df
    }()

    var body: some View {
        if hub.isConnected && hub.supports("update.check") {
            updateSection
        }
        if !hub.isConnected || hub.supports("debug.logs") {
            diagnosticsSection
        }
        if hub.isConnected {
            SettingsMCPServersSection()
            SettingsConfigSnapshotsSection()
        }
        aboutSection
            .sheet(isPresented: $showDebugLogs) {
                SettingsDiagnosticsSheet(onClose: { showDebugLogs = false })
                    .hubSheetFrame(width: 640, height: 520)
            }
    }

    @ViewBuilder
    private var updateSection: some View {
        let st = hub.updateStatus
        let isApplying = st?.isApplying ?? false
        let checking = hub.updateChecking || st?.state == "checking"
        let hasUpdate = hub.effectiveHasUpdate
        let canSelfUpdate = hub.supports("update.apply") && (st?.selfUpdateSupported ?? false)
        let latest = st?.latest
        let checkedStr = formattedCheckedAt(st?.checkedAt)
        let autoCheck = st?.config.autoCheck ?? true
        let autoApply = st?.config.autoApply ?? false
        let autoFollowPeers = st?.config.autoFollowPeers ?? true
        let interval = st?.config.interval ?? "6h"
        let channel = st?.config.channel ?? "stable"
        let showDev = hub.resolvedUIMode.showDeveloperSettings
        let showPeerFollow = hub.nodes.count > 1 || hub.resolvedUIMode.enabled("devicesNet") || showDev
        let minClientVer = (latest?.compat?.minClientVersion ?? latest?.minClientVersion ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let isClientOutdated = !minClientVer.isEmpty && isSemVerNewer(minClientVer, than: platformCurrentShortVersion)
        let isHardCompatGate = isClientOutdated && (latest?.compat?.hardGate == true)

        Section {
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 8) {
                    updateStatusLabel(st: st, isApplying: isApplying, hasUpdate: hasUpdate, checkedStr: checkedStr)
                    Spacer()
                    updateStatusAction(st: st, isApplying: isApplying, checking: checking)
                }
                VStack(alignment: .leading, spacing: 8) {
                    updateStatusLabel(st: st, isApplying: isApplying, hasUpdate: hasUpdate, checkedStr: checkedStr)
                    updateStatusAction(st: st, isApplying: isApplying, checking: checking)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            if let rbFrom = st?.rolledBackFrom, !rbFrom.isEmpty {
                Label(
                    hub.t("updateRolledBack", ["from": rbFrom, "to": st?.currentVersion ?? ""]),
                    systemImage: "arrow.uturn.backward.circle"
                )
                .font(AppFont.font(.caption))
                .foregroundStyle(p.busyInk)
                .fixedSize(horizontal: false, vertical: true)
            }
            if isClientOutdated {
                Label(
                    hub.t(isHardCompatGate ? "updateCompatHard" : "updateCompatSoft", ["version": minClientVer]),
                    systemImage: isHardCompatGate ? "exclamationmark.triangle.fill" : "info.circle"
                )
                .font(AppFont.font(.caption))
                .foregroundStyle(isHardCompatGate ? p.danger : p.busyInk)
                .fixedSize(horizontal: false, vertical: true)
            }
            if !isApplying && hasUpdate && canSelfUpdate {
                Button {
                    Task { await hub.applyUpdate() }
                } label: {
                    Label(hub.t("updateApplyBtn"), systemImage: "arrow.down.circle")
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground()
                .controlSize(platformControlSize)
            }
            if hasUpdate, let latest, let url = validatedExternalWebURL(latest.url) {
                Link(destination: url) {
                    HStack {
                        Text(hub.t("updateViewRelease")).foregroundStyle(p.text)
                        Spacer()
                        Image(systemName: "arrow.up.right")
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.mute)
                            .accessibilityHidden(true)
                    }
                    .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
                    .contentShape(Rectangle())
                }
            }
            if hasUpdate, let notes = latest?.notes, !notes.isEmpty {
                DisclosureGroup(hub.t("updateReleaseNotes"), isExpanded: $notesExpanded) {
                    Text(notes)
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.text2)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .textSelection(.enabled)
                        .padding(.top, 6)
                }
            }
        } header: {
            Text(hub.t("updateSection"))
        } footer: {
            if !checkedStr.isEmpty {
                Text(hub.t("updateLastChecked", ["time": checkedStr]))
            }
        }
        .task {
            if hub.updateStatus == nil { await hub.refreshUpdateStatus() }
        }

        if st != nil {
            Section {
                Toggle(
                    hub.t("updateAutoCheck"),
                    isOn: Binding(
                        get: { autoCheck },
                        set: { next in Task { await hub.saveUpdateConfig(autoCheck: next) } }
                    )
                )
                .tint(p.sageInk)

                VStack(alignment: .leading, spacing: 2) {
                    Toggle(
                        hub.t("updateAutoApply"),
                        isOn: Binding(
                            get: { autoApply },
                            set: { next in Task { await hub.saveUpdateConfig(autoApply: next) } }
                        )
                    )
                    .tint(p.sageInk)
                    Text(hub.t("updateAutoApplyDesc"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)
                }

                if showPeerFollow {
                    Toggle(
                        hub.t("updateAutoFollowPeers"),
                        isOn: Binding(
                            get: { autoFollowPeers },
                            set: { next in Task { await hub.saveUpdateConfig(autoFollowPeers: next) } }
                        )
                    )
                    .tint(p.sageInk)
                }

                if autoCheck && showDev {
                    HubMenuPicker(
                        title: hub.t("updateInterval"),
                        selection: Binding(
                            get: { interval },
                            set: { next in Task { await hub.saveUpdateConfig(interval: next) } }
                        ),
                        options: [
                            ("30m", hub.t("updateInterval_30m")),
                            ("1h", hub.t("updateInterval_1h")),
                            ("6h", hub.t("updateInterval_6h")),
                            ("24h", hub.t("updateInterval_24h")),
                        ]
                    )
                }

                if showDev {
                    HubMenuPicker(
                        title: hub.t("updateChannel"),
                        selection: Binding(
                            get: { channel },
                            set: { next in Task { await hub.saveUpdateConfig(channel: next) } }
                        ),
                        options: [
                            ("stable", hub.t("updateChannel_stable")),
                            ("prerelease", hub.t("updateChannel_prerelease")),
                        ]
                    )
                }
            } footer: {
                Text(hub.t("updateScopeNote"))
            }
        }
    }

    private func updateApplyingText(_ st: UpdateStatus) -> String {
        let ver: String
        if let tv = st.targetVersion, !tv.isEmpty {
            ver = "v\(tv)"
        } else if let latest = st.latest {
            ver = latest.tag.isEmpty ? "v\(latest.version)" : latest.tag
        } else {
            ver = ""
        }
        switch st.state {
        case "downloading":
            if let peer = st.sourcePeer, !peer.isEmpty {
                return hub.t("updateDownloadingFromPeer", ["version": ver, "peer": peer, "progress": st.progress ?? 0])
            }
            return hub.t("updateDownloading", ["version": ver, "progress": st.progress ?? 0])
        case "verifying":
            return hub.t("updateVerifying", ["version": ver])
        case "waiting_idle":
            let sec = max(st.drain?.idleSeconds ?? 0, 1)
            let active = max(st.drain?.total ?? 0, 0)
            if active > 0 {
                return hub.t("updateWaitingIdleBusy", ["count": active, "seconds": sec])
            }
            return hub.t("updateWaitingIdle", ["seconds": sec])
        case "draining":
            return hub.t("updateDraining", ["count": max(st.drain?.total ?? 0, 0)])
        case "restarting":
            return hub.t("updateRestarting")
        default:
            return ""
        }
    }

    @ViewBuilder
    private func updateStatusLabel(st: UpdateStatus?, isApplying: Bool, hasUpdate: Bool, checkedStr: String) -> some View {
        if isApplying, let st {
            VStack(alignment: .leading, spacing: 4) {
                Text(updateApplyingText(st))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text)
                    .fixedSize(horizontal: false, vertical: true)
                if (st.state == "draining" || st.state == "waiting_idle"), let drain = st.drain, drain.pendingInputs > 0 {
                    Text(hub.t("updateDrainingPendingInputs", ["count": drain.pendingInputs]))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.text2)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
        } else if hasUpdate, let latest = st?.latest {
            let verLabel = latest.tag.isEmpty ? "v\(latest.version)" : latest.tag
            Tag(text: hub.t("updateAvailableTag", ["version": verLabel]), bg: p.sage, fg: p.sageInk)
        } else if st?.state == "error" {
            Text(updateErrorText(st))
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.danger)
                .fixedSize(horizontal: false, vertical: true)
        } else {
            Text(checkedStr.isEmpty ? hub.t("updateNeverChecked") : hub.t("updateUpToDate"))
                .font(AppFont.font(.body))
                .foregroundStyle(p.text2)
        }
    }

    @ViewBuilder
    private func updateStatusAction(st: UpdateStatus?, isApplying: Bool, checking: Bool) -> some View {
        if isApplying {
            if st?.state == "restarting" {
                ProgressView().controlSize(platformInlineProgressControlSize)
            } else {
                HStack(spacing: 8) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Button(hub.t("updateCancelBtn")) {
                        Task { await hub.cancelUpdate() }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                }
            }
        } else if checking {
            ProgressView().controlSize(platformInlineProgressControlSize)
        } else {
            Button {
                Task { await hub.checkForUpdates() }
            } label: {
                Text(hub.t("updateCheckBtn"))
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.text)
                    .frame(minHeight: platformMinHitTarget)
                    .contentShape(Rectangle())
            }
            .buttonStyle(.borderless)
        }
    }

    private func updateErrorText(_ st: UpdateStatus?) -> String {
        switch st?.errorCode {
        case "rate_limited": return hub.t("updateErrRateLimited")
        case "network_error": return hub.t("updateErrNetwork")
        case "self_update_unsupported": return hub.t("updateErrUnsupported")
        case "not_writable": return hub.t("updateErrNotWritable")
        case "asset_not_found": return hub.t("updateErrAssetNotFound")
        case "bundle_incompatible": return hub.t("updateErrBundleIncompatible")
        case "peer_unavailable": return hub.t("updateErrPeerUnavailable")
        case "checksum_mismatch": return hub.t("updateErrChecksum")
        case "verify_failed": return hub.t("updateErrVerify")
        case "drain_timeout": return hub.t("updateErrDrainTimeout")
        case "apply_failed": return hub.t("updateErrApply")
        case "local_update_forbidden": return hub.t("updateErrLocalForbidden")
        case "invalid_local_artifact": return hub.t("updateErrInvalidLocal")
        case "signature_invalid": return hub.t("updateErrSignature")
        case "downgrade_blocked": return hub.t("updateErrDowngrade")
        case "release_yanked": return hub.t("updateErrYanked")
        default:
            let msg = st?.error ?? ""
            return msg.isEmpty ? hub.t("updateErrGeneric") : msg
        }
    }

    private func formattedCheckedAt(_ iso: String?) -> String {
        guard let iso, !iso.isEmpty else { return "" }
        let date = Self.isoFractionalFormatter.date(from: iso) ?? Self.isoBasicFormatter.date(from: iso)
        guard let date else { return iso }
        return Self.checkedAtDateFormatter.string(from: date)
    }

    private var diagnosticsSection: some View {
        let canSyncLogs = hub.isConnected && hub.supports("debug.logs")
        return Section {
            FlowLayout(spacing: 8) {
                Button(hub.t("debugLogsOpenBtn")) { showDebugLogs = true }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground()
                    .controlSize(platformControlSize)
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
                Text(diagUploadNotice).font(AppFont.font(.caption)).foregroundStyle(p.text2)
            }
        } header: {
            Text(hub.t("debugLogsSection"))
        } footer: {
            Text(hub.t("debugLogsDesc"))
        }
    }

    private var aboutSection: some View {
        let showDev = hub.resolvedUIMode.showDeveloperSettings
        let clientTargetVer = hub.clientUpdateTargetVersion
        let isHardGate = hub.isClientHardGatedByUpdate
        let updateAction = hub.clientUpdateAction
        return Section {
            LabeledContent(hub.t("appVersionLbl")) {
                Text(platformAppVersionString).foregroundStyle(p.text2).textSelection(.enabled)
            }
            if !clientTargetVer.isEmpty {
                Label(
                    hub.t(isHardGate ? "updateCompatHard" : "clientUpdateNewerAvailable", ["version": clientTargetVer]),
                    systemImage: isHardGate ? "exclamationmark.triangle.fill" : "arrow.up.circle"
                )
                .font(AppFont.font(.caption))
                .foregroundStyle(isHardGate ? p.danger : p.accent)
                .fixedSize(horizontal: false, vertical: true)
            }
            if let updateAction {
                Link(destination: updateAction.url) {
                    HStack {
                        Text(hub.t(updateAction.buttonKey)).foregroundStyle(p.accent)
                        Spacer()
                        Image(systemName: "arrow.up.right")
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.mute)
                            .accessibilityHidden(true)
                    }
                    .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
                    .contentShape(Rectangle())
                }
            }
            if showDev {
                LabeledContent(hub.t("serverVersionLbl")) {
                    Text(formatVersionWithCommit(hub.serverInfo?.version, commit: hub.serverInfo?.commit))
                        .foregroundStyle(p.text2)
                        .textSelection(.enabled)
                }
            }
            Link(destination: URL(string: "https://github.com/jarvisluk/Pebble-Bot")!) {
                HStack {
                    Text(hub.t("openSourceLinkBtn")).foregroundStyle(p.text)
                    Spacer()
                    Image(systemName: "arrow.up.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                        .accessibilityHidden(true)
                }
                .frame(maxWidth: .infinity, minHeight: platformMinHitTarget, alignment: .leading)
                .contentShape(Rectangle())
            }
        } header: {
            Text(hub.t("aboutSection"))
        } footer: {
            Text(hub.t("openSourceDesc"))
        }
    }
}
