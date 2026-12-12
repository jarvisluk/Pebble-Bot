import SwiftUI

struct ClusterJoinSheet: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var onJoined: (String) -> Void
    var onClose: () -> Void

    @State private var peerUrl = ""
    @State private var peerToken = ""
    @State private var peerLabel = ""

    @State private var previewing = false
    @State private var joining = false
    @State private var err = ""

    @State private var previewResp: ClusterJoinPreviewResponse? = nil
    @State private var botStrategies: [String: String] = [:]
    @State private var botRenameIds: [String: String] = [:]
    @State private var projectStrategies: [String: String] = [:]
    @State private var projectRenameIds: [String: String] = [:]

    private var remoteHostDisplay: String {
        let lbl = peerLabel.trimmingCharacters(in: .whitespacesAndNewlines)
        if !lbl.isEmpty { return lbl }
        if let rid = previewResp?.remoteHostId?.trimmingCharacters(in: .whitespacesAndNewlines), !rid.isEmpty {
            if let manifestName = previewResp?.remoteManifest?.hosts?.first(where: { $0.hostId == rid })?.name?.trimmingCharacters(in: .whitespacesAndNewlines),
               !manifestName.isEmpty {
                return manifestName
            }
            return rid
        }
        if let rid = previewResp?.plan.remoteHostId?.trimmingCharacters(in: .whitespacesAndNewlines), !rid.isEmpty {
            return rid
        }
        return stripLinkFragment(peerUrl)
    }

    private var isCompatBlocked: Bool {
        previewResp?.compatStatus == "incompatible"
    }

    private var compatBlockedMessage: String {
        guard let resp = previewResp, resp.compatStatus == "incompatible" else { return "" }
        let minVer = resp.requiredVersion ?? ""
        if resp.compatReason == "local_version_too_old" {
            return hub.t("clusterJoinCompatBlockedLocal", ["min": minVer])
        }
        let remoteVer = (resp.remoteVersion?.isEmpty == false) ? resp.remoteVersion! : "?"
        return hub.t("clusterJoinCompatBlockedPeer", ["version": remoteVer, "min": minVer])
    }

    private var remoteHostDisplayWithVersion: String {
        if let v = previewResp?.remoteVersion, !v.isEmpty {
            return "\(remoteHostDisplay) (v\(v))"
        }
        return remoteHostDisplay
    }

    private var canConfirmJoin: Bool {
        guard let plan = previewResp?.plan else { return false }
        if isCompatBlocked { return false }
        for item in plan.bots where item.isCollision {
            let strategy = effectiveBotStrategy(item)
            if strategy == "rename_local" || strategy == "rename_remote" {
                let candidate = effectiveBotRenameId(item)
                if candidate.isEmpty || candidate == item.botId {
                    return false
                }
            }
        }
        for item in plan.projects where item.isCollision {
            let strategy = effectiveProjectStrategy(item)
            if strategy == "rename_local" || strategy == "rename_remote" {
                let candidate = effectiveProjectRenameId(item)
                let orig = strategy == "rename_remote"
                    ? (item.remoteProjectId ?? item.projectId)
                    : (item.localProjectId ?? item.projectId)
                if candidate.isEmpty || candidate == orig {
                    return false
                }
            }
        }
        return true
    }

    var body: some View {
        if let resp = previewResp {
            HubSheetScaffold(
                title: hub.t("clusterJoinTitle"),
                closeTitle: hub.t("clusterJoinBackBtn"),
                onClose: {
                    previewResp = nil
                    err = ""
                },
                enableCancelShortcut: false,
                actionTitle: joining ? hub.t("clusterJoinJoining") : hub.t("clusterJoinConfirmBtn"),
                actionDisabled: joining || !canConfirmJoin,
                loading: joining,
                onAction: { Task { await runJoin() } },
                actionIdentifier: "clusterJoin.confirm"
            ) {
                previewForm(resp.plan)
            }
        } else {
            HubSheetScaffold(
                title: hub.t("clusterJoinTitle"),
                closeTitle: hub.t("cancel"),
                onClose: onClose,
                actionTitle: previewing ? hub.t("clusterJoinPreviewing") : hub.t("clusterJoinPreviewBtn"),
                actionDisabled: previewing || peerUrl.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                loading: previewing,
                onAction: { Task { await runPreview() } },
                actionIdentifier: "clusterJoin.preview"
            ) {
                inputForm
            }
        }
    }

    private var inputForm: some View {
        Form {
            if !err.isEmpty {
                Section {
                    StatusText(text: err)
                }
            }

            Section {
                HubFormField(label: hub.t("clusterJoinUrlLabel")) {
                    TextField("", text: $peerUrl, prompt: Text(hub.t("clusterJoinUrlPh")))
                        .monoInput()
                }
                HubFormField(label: hub.t("clusterJoinTokenLabel")) {
                    SecureField("", text: $peerToken, prompt: Text(hub.t("clusterJoinTokenPh")))
                        .monoInput()
                }
                HubFormField(label: hub.t("clusterJoinLabelField")) {
                    TextField("", text: $peerLabel, prompt: Text(hub.t("clusterJoinLabelPh")))
                }
            } footer: {
                Text(hub.t("clusterJoinDesc"))
            }
        }
        .hubForm()
    }

    private func previewForm(_ plan: JoinMergePlan) -> some View {
        let summary = plan.summary
        return Form {
            if !err.isEmpty {
                Section {
                    StatusText(text: err)
                }
            }

            if isCompatBlocked {
                Section {
                    StatusText(text: compatBlockedMessage)
                }
            }

            Section {
                VStack(alignment: .leading, spacing: 6) {
                    Text(hub.t("clusterJoinRemoteHost", ["host": remoteHostDisplayWithVersion]))
                        .font(AppFont.font(.body, weight: .semibold))
                        .foregroundStyle(p.text)
                    Text(hub.t("clusterJoinPreviewSummary", [
                        "new": summary.totalNew,
                        "local": summary.totalLocalOnly,
                        "identical": summary.totalIdentical,
                        "conflicts": summary.totalConflicts,
                    ]))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                    Text(hub.t(summary.requiresResolution ? "clusterJoinCollisionsHint" : "clusterJoinNoCollisions"))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(summary.requiresResolution ? p.busy : p.sageInk)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }

            if plan.bots.isEmpty && plan.projects.isEmpty {
                Section {
                    Text(hub.t("clusterJoinEmptyPlan"))
                        .foregroundStyle(p.mute)
                }
            }

            if !plan.bots.isEmpty {
                Section(hub.t("clusterJoinBotsSection")) {
                    ForEach(plan.bots) { item in
                        botMergeRow(item)
                    }
                }
            }

            if !plan.projects.isEmpty {
                Section(hub.t("clusterJoinProjectsSection")) {
                    ForEach(plan.projects) { item in
                        projectMergeRow(item)
                    }
                }
            }
        }
        .hubForm()
    }

    private func botMergeRow(_ item: BotMergeItem) -> some View {
        let opts = item.strategyOptions ?? []
        let selected = effectiveBotStrategy(item)
        return VStack(alignment: .leading, spacing: 8) {
            LabeledContent {
                statusBadge(item.classification)
            } label: {
                VStack(alignment: .leading, spacing: 2) {
                    Text(item.displayName)
                        .font(AppFont.font(.body, weight: .semibold))
                        .foregroundStyle(p.text)
                        .lineLimit(1)
                    Text("@\(item.botId)")
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                }
            }

            if let diffs = item.diffFields, !diffs.isEmpty {
                Text(hub.t("clusterJoinDiffFields", ["fields": diffs.joined(separator: ", ")]))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if !opts.isEmpty {
                HubMenuPicker(
                    title: hub.t("clusterJoinStrategyLabel"),
                    selection: botStrategyBinding(for: item),
                    options: opts.map { ($0, strategyLabel($0)) }
                )

                if selected == "rename_local" || selected == "rename_remote" {
                    let placeholderId = (item.suggestedRenameId?.isEmpty == false)
                        ? item.suggestedRenameId!
                        : "\(item.botId)-local"
                    HubFormField(label: hub.t("clusterJoinRenameIdLabel")) {
                        TextField(
                            "",
                            text: botRenameBinding(for: item),
                            prompt: Text(hub.t("clusterJoinRenameIdPh", ["id": placeholderId]))
                        )
                        .monoInput()
                        .padding(.horizontal, 10)
                        .padding(.vertical, 7)
                        .background(
                            Color.primary.opacity(p.dark ? 0.07 : 0.045),
                            in: RoundedRectangle(cornerRadius: 10, style: .continuous)
                        )
                    }
                }
            }
        }
    }

    private func projectMergeRow(_ item: ProjectMergeItem) -> some View {
        let opts = item.strategyOptions ?? []
        let selected = effectiveProjectStrategy(item)
        return VStack(alignment: .leading, spacing: 8) {
            LabeledContent {
                statusBadge(item.classification)
            } label: {
                VStack(alignment: .leading, spacing: 2) {
                    Text(item.displayName)
                        .font(AppFont.font(.body, weight: .semibold))
                        .foregroundStyle(p.text)
                        .lineLimit(1)
                    Text(projectSubtitle(item))
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                }
            }

            if let suggestion = item.suggestion?.trimmingCharacters(in: .whitespacesAndNewlines), !suggestion.isEmpty {
                Text(suggestion)
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
            }

            if !opts.isEmpty {
                HubMenuPicker(
                    title: hub.t("clusterJoinStrategyLabel"),
                    selection: projectStrategyBinding(for: item),
                    options: opts.map { ($0, strategyLabel($0)) }
                )

                if selected == "rename_local" || selected == "rename_remote" {
                    let placeholderId = (item.suggestedRenameId?.isEmpty == false)
                        ? item.suggestedRenameId!
                        : "\(item.projectId)-local"
                    HubFormField(label: hub.t("clusterJoinRenameIdLabel")) {
                        TextField(
                            "",
                            text: projectRenameBinding(for: item),
                            prompt: Text(hub.t("clusterJoinRenameIdPh", ["id": placeholderId]))
                        )
                        .monoInput()
                        .padding(.horizontal, 10)
                        .padding(.vertical, 7)
                        .background(
                            Color.primary.opacity(p.dark ? 0.07 : 0.045),
                            in: RoundedRectangle(cornerRadius: 10, style: .continuous)
                        )
                    }
                }
            }
        }
    }

    private func projectSubtitle(_ item: ProjectMergeItem) -> String {
        let localId = (item.localProjectId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let remoteId = (item.remoteProjectId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if item.classification == "same_repo_different_id", !localId.isEmpty, !remoteId.isEmpty, localId != remoteId {
            return "\(localId) ↔ \(remoteId)"
        }
        return item.projectId
    }

    private func statusBadge(_ classification: String) -> some View {
        let key = "clusterJoinStatus_\(classification)"
        let localized = hub.t(key)
        let label = localized == key ? classification : localized
        let colors: (bg: Color, fg: Color) = {
            switch classification {
            case "add_from_remote", "update_from_remote":
                return (p.sage, p.sageInk)
            case "collision", "id_collision_different_repo", "same_repo_different_id":
                return (p.busy.opacity(0.16), p.busy)
            default:
                return (p.s1, p.text2)
            }
        }()
        return Text(label)
            .font(AppFont.font(.caption, weight: .semibold))
            .foregroundStyle(colors.fg)
            .lineLimit(1)
            .padding(.horizontal, 8)
            .padding(.vertical, 3)
            .background(colors.bg, in: Capsule())
    }

    private func strategyLabel(_ strategy: String) -> String {
        let key = "clusterJoinStrategy_\(strategy)"
        let localized = hub.t(key)
        return localized == key ? strategy : localized
    }

    private func effectiveBotStrategy(_ item: BotMergeItem) -> String {
        if let chosen = botStrategies[item.botId], !chosen.isEmpty {
            return chosen
        }
        if let def = item.defaultStrategy, !def.isEmpty {
            return def
        }
        return item.strategyOptions?.first ?? "merge"
    }

    private func effectiveBotRenameId(_ item: BotMergeItem) -> String {
        let raw = (botRenameIds[item.botId] ?? item.suggestedRenameId ?? "")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        return raw
    }

    private func botStrategyBinding(for item: BotMergeItem) -> Binding<String> {
        Binding(
            get: { effectiveBotStrategy(item) },
            set: { next in
                botStrategies[item.botId] = next
                if (next == "rename_local" || next == "rename_remote"),
                   (botRenameIds[item.botId] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                   let suggested = item.suggestedRenameId, !suggested.isEmpty {
                    botRenameIds[item.botId] = suggested
                }
            }
        )
    }

    private func botRenameBinding(for item: BotMergeItem) -> Binding<String> {
        Binding(
            get: { botRenameIds[item.botId] ?? item.suggestedRenameId ?? "" },
            set: { botRenameIds[item.botId] = $0 }
        )
    }

    private func effectiveProjectStrategy(_ item: ProjectMergeItem) -> String {
        let key = item.resolutionKey
        if let chosen = projectStrategies[key], !chosen.isEmpty {
            return chosen
        }
        if let def = item.defaultStrategy, !def.isEmpty {
            return def
        }
        return item.strategyOptions?.first ?? "keep_local"
    }

    private func effectiveProjectRenameId(_ item: ProjectMergeItem) -> String {
        let key = item.resolutionKey
        let raw = (projectRenameIds[key] ?? item.suggestedRenameId ?? "")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        return raw
    }

    private func projectStrategyBinding(for item: ProjectMergeItem) -> Binding<String> {
        let key = item.resolutionKey
        return Binding(
            get: { effectiveProjectStrategy(item) },
            set: { next in
                projectStrategies[key] = next
                if (next == "rename_local" || next == "rename_remote"),
                   (projectRenameIds[key] ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty,
                   let suggested = item.suggestedRenameId, !suggested.isEmpty {
                    projectRenameIds[key] = suggested
                }
            }
        )
    }

    private func projectRenameBinding(for item: ProjectMergeItem) -> Binding<String> {
        let key = item.resolutionKey
        return Binding(
            get: { projectRenameIds[key] ?? item.suggestedRenameId ?? "" },
            set: { projectRenameIds[key] = $0 }
        )
    }

    private func seedResolutions(from plan: JoinMergePlan) {
        var bStrat: [String: String] = [:]
        var bRename: [String: String] = [:]
        for item in plan.bots where item.isCollision {
            let def = (item.defaultStrategy?.isEmpty == false ? item.defaultStrategy! : nil)
                ?? item.strategyOptions?.first
                ?? "merge"
            bStrat[item.botId] = def
            if let sug = item.suggestedRenameId, !sug.isEmpty {
                bRename[item.botId] = sug
            }
        }
        botStrategies = bStrat
        botRenameIds = bRename

        var pStrat: [String: String] = [:]
        var pRename: [String: String] = [:]
        for item in plan.projects where item.isCollision {
            let key = item.resolutionKey
            let def = (item.defaultStrategy?.isEmpty == false ? item.defaultStrategy! : nil)
                ?? item.strategyOptions?.first
                ?? "keep_local"
            pStrat[key] = def
            if let sug = item.suggestedRenameId, !sug.isEmpty {
                pRename[key] = sug
            }
        }
        projectStrategies = pStrat
        projectRenameIds = pRename
    }

    private func runPreview() async {
        let trimmedUrl = peerUrl.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedUrl.isEmpty else {
            err = hub.t("clusterJoinUrlRequired")
            return
        }
        err = ""
        previewing = true
        defer { previewing = false }

        let trimmedTok = peerToken.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedLbl = peerLabel.trimmingCharacters(in: .whitespacesAndNewlines)
        let req = ClusterJoinPreviewRequest(
            peerUrl: trimmedUrl,
            peerToken: trimmedTok.isEmpty ? nil : trimmedTok,
            peerId: nil,
            peerLabel: trimmedLbl.isEmpty ? nil : trimmedLbl
        )
        do {
            let resp = try await hub.previewClusterJoin(req)
            seedResolutions(from: resp.plan)
            previewResp = resp
        } catch {
            err = errText(error, hub.t("clusterJoinFailed"))
        }
    }

    private func runJoin() async {
        guard let plan = previewResp?.plan else { return }
        let trimmedUrl = peerUrl.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedUrl.isEmpty else {
            err = hub.t("clusterJoinUrlRequired")
            return
        }
        err = ""
        joining = true
        defer { joining = false }

        var botRes: [String: JoinResolutionChoice] = [:]
        for item in plan.bots where item.isCollision {
            let strategy = effectiveBotStrategy(item)
            let newId = (strategy == "rename_local" || strategy == "rename_remote")
                ? effectiveBotRenameId(item)
                : nil
            botRes[item.botId] = JoinResolutionChoice(
                strategy: strategy,
                newId: (newId?.isEmpty == false) ? newId : nil
            )
        }

        var projRes: [String: JoinResolutionChoice] = [:]
        for item in plan.projects where item.isCollision {
            let key = item.resolutionKey
            let strategy = effectiveProjectStrategy(item)
            let newId = (strategy == "rename_local" || strategy == "rename_remote")
                ? effectiveProjectRenameId(item)
                : nil
            projRes[key] = JoinResolutionChoice(
                strategy: strategy,
                newId: (newId?.isEmpty == false) ? newId : nil
            )
        }

        let trimmedTok = peerToken.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedLbl = peerLabel.trimmingCharacters(in: .whitespacesAndNewlines)
        let req = ClusterJoinRequest(
            peerUrl: trimmedUrl,
            peerToken: trimmedTok.isEmpty ? nil : trimmedTok,
            peerId: previewResp?.remoteHostId,
            peerLabel: trimmedLbl.isEmpty ? nil : trimmedLbl,
            priority: nil,
            botResolutions: botRes.isEmpty ? nil : botRes,
            projectResolutions: projRes.isEmpty ? nil : projRes
        )

        do {
            let resp = try await hub.executeClusterJoin(req)
            let hostName = (resp.peer?.label?.isEmpty == false ? resp.peer?.label : nil)
                ?? (resp.peer?.id?.isEmpty == false ? resp.peer?.id : nil)
                ?? remoteHostDisplay
            let totalMsgs = (resp.pull?.messagesSynced ?? 0) + (resp.push?.messagesSynced ?? 0)
            let totalFiles = (resp.pull?.filesSynced ?? 0) + (resp.push?.filesSynced ?? 0)
            let toast: String
            if totalMsgs > 0 || totalFiles > 0 {
                toast = hub.t("clusterJoinSuccessSummary", [
                    "messages": totalMsgs,
                    "files": totalFiles,
                    "host": hostName,
                ])
            } else {
                toast = hub.t("clusterJoinSuccessToast", ["host": hostName])
            }
            onJoined(toast)
        } catch {
            err = errText(error, hub.t("clusterJoinFailed"))
        }
    }
}
