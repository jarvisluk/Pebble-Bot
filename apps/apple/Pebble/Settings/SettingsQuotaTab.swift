import SwiftUI

private struct QuotaMachineTarget: Identifiable, Hashable {
    let peerId: String
    let name: String
    var id: String { peerId }
}

private struct QuotaMachineViewData: Identifiable {
    let machine: QuotaMachineTarget
    let resp: HarnessQuotasResp?
    let liveQuotas: [HarnessQuota]
    let issueQuotas: [HarnessQuota]
    let error: String?
    var id: String { machine.peerId }
    var hasContent: Bool { !liveQuotas.isEmpty || !issueQuotas.isEmpty || (error?.isEmpty == false) }
}

struct SettingsQuotaTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Binding var error: String

    @State private var byNode: [String: HarnessQuotasResp] = [:]
    @State private var nodeErrors: [String: String] = [:]
    @State private var expandedMap: [String: Bool] = [:]
    @State private var hydratedCache = false
    @State private var loading = false
    @State private var refreshing = false

    private var machines: [QuotaMachineTarget] {
        var list: [QuotaMachineTarget] = []
        var seen: Set<String> = []
        for node in hub.nodes where node.connected == true {
            guard seen.insert(node.id).inserted else { continue }
            let rawName = (node.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let fallbackName = (byNode[node.id]?.peerName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let title = !rawName.isEmpty ? rawName : (!fallbackName.isEmpty ? fallbackName : node.id)
            list.append(QuotaMachineTarget(peerId: node.id, name: title))
        }
        let selfId = (hub.serverInfo?.hostId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !selfId.isEmpty && !seen.contains(selfId) {
            let selfName: String = {
                if let n = hub.nodes.first(where: { $0.id == selfId })?.name?.trimmingCharacters(in: .whitespacesAndNewlines), !n.isEmpty { return n }
                if let pn = byNode[selfId]?.peerName?.trimmingCharacters(in: .whitespacesAndNewlines), !pn.isEmpty { return pn }
                let resolved = hub.selfDeviceDisplayName
                return resolved.isEmpty ? selfId : resolved
            }()
            list.append(QuotaMachineTarget(peerId: selfId, name: selfName))
        }
        return list.sorted { $0.name.localizedCaseInsensitiveCompare($1.name) == .orderedAscending }
    }

    private func buildMachineViews(for list: [QuotaMachineTarget]) -> [QuotaMachineViewData] {
        list.map { m in
            let r = byNode[m.peerId]
            let all = r?.quotas ?? []
            var live: [HarnessQuota] = []
            var issues: [HarnessQuota] = []
            for q in all where q.installed {
                if q.status == "ok" {
                    live.append(q)
                } else if q.status == "needs_login" || q.status == "error" {
                    issues.append(q)
                }
            }
            return QuotaMachineViewData(
                machine: m,
                resp: r,
                liveQuotas: live,
                issueQuotas: issues,
                error: nodeErrors[m.peerId]
            )
        }
    }

    var body: some View {
        let currentMachines = machines
        let currentViews = buildMachineViews(for: currentMachines)
        let currentVisible = currentViews.filter { $0.hasContent || $0.resp == nil }
        let currentAllLoadedEmpty = !loading && !currentViews.isEmpty && currentViews.allSatisfy { $0.resp != nil && !$0.hasContent }
        let currentSignature = currentMachines.map(\.peerId).joined(separator: ",")
        let firstPeerId = currentMachines.first?.peerId
        let updatedText = formattedUpdatedAt(for: currentMachines)
        Section {
            VStack(alignment: .leading, spacing: 8) {
                Text(hub.t("quotaIntro"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.text2)
                HStack(spacing: 10) {
                    if let updated = updatedText {
                        Text(hub.t("quotaUpdatedAt", ["time": updated]))
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(p.mute)
                    }
                    Spacer(minLength: 4)
                    Button {
                        Task { await loadAll(fresh: true) }
                    } label: {
                        HubLoadingLabel(loading: refreshing) {
                            Label(hub.t(refreshing ? "quotaRefreshing" : "quotaRefresh"), systemImage: "arrow.clockwise")
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(loading || refreshing)
                }
            }
        }
        .onAppear {
            if !hydratedCache {
                byNode = hub.cachedHarnessQuotas()
                hydratedCache = true
            }
        }
        .task(id: currentSignature) {
            if !hydratedCache {
                byNode = hub.cachedHarnessQuotas()
                hydratedCache = true
            }
            await loadAll(fresh: false)
        }

        if loading && currentVisible.allSatisfy({ $0.resp == nil }) {
            Section {
                HStack(spacing: 10) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Text(hub.t("quotaLoading"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.mute)
                }
                .frame(maxWidth: .infinity, alignment: .center)
                .padding(.vertical, 8)
            }
        } else if currentAllLoadedEmpty {
            Section {
                VStack(spacing: 10) {
                    Text(hub.t("quotaEmpty"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.mute)
                        .multilineTextAlignment(.center)
                    Button(hub.t("quotaOpenModels")) {
                        router.selectSettingsTab(.models)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                }
                .frame(maxWidth: .infinity)
                .padding(.vertical, 8)
            }
        } else {
            ForEach(currentVisible) { mv in
                if mv.resp != nil || !loading {
                    Section {
                        DisclosureGroup(isExpanded: expandedBinding(for: mv.machine, defaultExpandedPeerId: firstPeerId)) {
                            machineBody(mv)
                        } label: {
                            HStack(spacing: 8) {
                                Text(mv.machine.name)
                                    .font(AppFont.font(.cardTitle, weight: .semibold))
                                    .foregroundStyle(p.text)
                                    .lineLimit(1)
                                Spacer(minLength: 4)
                                if !mv.liveQuotas.isEmpty {
                                    Tag(text: hub.t("quotaLiveCount", ["count": mv.liveQuotas.count]), bg: p.sage, fg: p.sageInk)
                                }
                                if !mv.issueQuotas.isEmpty {
                                    Tag(text: hub.t("quotaIssueCount", ["count": mv.issueQuotas.count]), bg: p.s1, fg: p.busyInk)
                                }
                                if let err = mv.error, !err.isEmpty {
                                    Tag(text: hub.t("quotaStatusError"), bg: p.pink, fg: p.pinkInk)
                                }
                            }
                            .padding(.vertical, 2)
                        }
                    }
                }
            }
        }
    }

    @ViewBuilder
    private func machineBody(_ mv: QuotaMachineViewData) -> some View {
        if let err = mv.error, !err.isEmpty {
            Text(err)
                .font(AppFont.font(.caption))
                .foregroundStyle(p.danger)
        }
        if mv.resp == nil && (mv.error?.isEmpty ?? true) {
            HStack(spacing: 8) {
                ProgressView().controlSize(platformInlineProgressControlSize)
                Text(hub.t("quotaLoading"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
            }
            .padding(.vertical, 4)
        }
        ForEach(mv.liveQuotas) { q in
            VStack(alignment: .leading, spacing: 10) {
                HStack(spacing: 8) {
                    Text(q.label.isEmpty ? q.harnessId : q.label)
                        .font(AppFont.font(.body, weight: .semibold))
                        .foregroundStyle(p.text)
                    if let plan = q.plan, !plan.isEmpty {
                        Tag(text: plan.uppercased(), bg: p.s1, fg: p.text2)
                    }
                    Spacer(minLength: 4)
                    Tag(text: hub.t("quotaStatusReady"), bg: p.sage, fg: p.sageInk)
                }

                ForEach(q.groups ?? [], id: \.stableId) { group in
                    VStack(alignment: .leading, spacing: 8) {
                        if (q.groups?.count ?? 0) > 1 || !(group.description ?? "").isEmpty {
                            VStack(alignment: .leading, spacing: 2) {
                                Text(group.name)
                                    .font(AppFont.font(.secondary, weight: .semibold))
                                    .foregroundStyle(p.text)
                                if let desc = group.description, !desc.isEmpty {
                                    Text(desc)
                                        .font(AppFont.font(.caption))
                                        .foregroundStyle(p.mute)
                                }
                            }
                        }
                        ForEach(group.buckets) { bucket in
                            quotaBucketView(bucket)
                        }
                    }
                    .padding(.vertical, 2)
                }

                if let credits = q.credits {
                    LabeledContent(hub.t("quotaCreditsLabel")) {
                        Text(formatCredits(credits))
                            .font(AppFont.font(.secondary, weight: .semibold, design: .monospaced))
                            .foregroundStyle(p.text)
                    }
                }
            }
            .padding(.vertical, 4)
        }

        ForEach(mv.issueQuotas) { q in
            let st = statusTag(q)
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 8) {
                    Text(q.label.isEmpty ? q.harnessId : q.label)
                        .font(AppFont.font(.body, weight: .medium))
                        .foregroundStyle(p.text)
                    Spacer(minLength: 4)
                    Tag(text: st.label, bg: st.bg, fg: st.fg)
                }
                if q.status == "error", let msg = q.error, !msg.isEmpty {
                    Text(msg)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.danger)
                }
            }
            .padding(.vertical, 2)
        }
    }

    private func expandedBinding(for m: QuotaMachineTarget, defaultExpandedPeerId: String?) -> Binding<Bool> {
        Binding(
            get: { expandedMap[m.peerId] ?? (defaultExpandedPeerId == m.peerId) },
            set: { expandedMap[m.peerId] = $0 }
        )
    }

    @ViewBuilder
    private func quotaBucketView(_ b: QuotaBucket) -> some View {
        let disabled = b.disabled == true
        let rem = max(0, min(100, Int((b.remainingPercent ?? 0).rounded())))
        let tintColor: Color = disabled ? p.mute : (rem <= 10 ? p.danger : (rem <= 30 ? p.busyInk : p.sageInk))
        let barTint: Color = disabled ? p.s3 : (rem <= 10 ? p.danger : (rem <= 30 ? p.busy : p.sageInk))
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline, spacing: 8) {
                Text(b.label)
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.text2)
                Spacer(minLength: 4)
                Text(disabled ? hub.t("quotaDisabled") : hub.t("quotaRemaining", ["pct": rem]))
                    .font(AppFont.font(.secondary, weight: .semibold, design: .monospaced))
                    .foregroundStyle(tintColor)
            }
            ProgressView(value: disabled ? 0 : Double(rem), total: 100)
                .tint(barTint)
            if let resetText = formatResetTime(b.resetAt), !resetText.isEmpty {
                Text(hub.t("quotaResetAt", ["time": resetText]))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.mute)
            }
        }
    }

    private func statusTag(_ q: HarnessQuota) -> (label: String, bg: Color, fg: Color) {
        switch q.status {
        case "ok": return (hub.t("quotaStatusReady"), p.sage, p.sageInk)
        case "needs_login": return (hub.t("quotaStatusNeedsLogin"), p.s1, p.busyInk)
        case "error": return (hub.t("quotaStatusError"), p.pink, p.pinkInk)
        default: return (hub.t("quotaStatusUnsupported"), p.s1, p.text2)
        }
    }

    private func formatCredits(_ c: QuotaCreditBalance) -> String {
        if c.unlimited == true { return hub.t("quotaUnlimited") }
        let cur = (c.currency?.isEmpty == false) ? "\(c.currency!) " : ""
        if let used = c.used, let limit = c.limit {
            return String(format: "%@%.2f / %.2f", cur, used, limit)
        }
        if let bal = c.balance {
            return String(format: "%@%.2f", cur, bal)
        }
        return c.displayValue ?? "—"
    }

    private static let updatedAtFormatter: DateFormatter = {
        let df = DateFormatter()
        df.timeStyle = .medium
        df.dateStyle = .none
        return df
    }()

    private static let resetTimeFormatter: DateFormatter = {
        let df = DateFormatter()
        df.dateFormat = "MMM d HH:mm"
        return df
    }()

    private func formattedUpdatedAt(for list: [QuotaMachineTarget]) -> String? {
        var latestDate: Date?
        for m in list {
            if let iso = byNode[m.peerId]?.fetchedAt, let dt = parseISO(iso) {
                if latestDate == nil || dt > latestDate! {
                    latestDate = dt
                }
            }
        }
        guard let dt = latestDate else { return nil }
        return Self.updatedAtFormatter.string(from: dt)
    }

    private func formatResetTime(_ iso: String?) -> String? {
        guard let iso, let dt = parseISO(iso) else { return nil }
        let diffSec = dt.timeIntervalSinceNow
        var rel = ""
        if diffSec > 0 {
            let mins = max(0, Int((diffSec / 60).rounded()))
            if mins < 60 {
                rel = hub.t("quotaRelMin", ["m": mins])
            } else if mins < 1440 {
                let h = mins / 60
                let m = mins % 60
                rel = m > 0 ? hub.t("quotaRelHourMin", ["h": h, "m": m]) : hub.t("quotaRelHour", ["h": h])
            } else {
                let d = mins / 1440
                let h = (mins % 1440) / 60
                rel = h > 0 ? hub.t("quotaRelDayHour", ["d": d, "h": h]) : hub.t("quotaRelDay", ["d": d])
            }
        }
        let formatted = Self.resetTimeFormatter.string(from: dt)
        return rel.isEmpty ? formatted : "\(rel) · \(formatted)"
    }

    private func loadAll(fresh: Bool) async {
        guard hub.isConnected else { return }
        let targets = machines
        let hasAnyCached = targets.contains { byNode[$0.peerId] != nil }
        if fresh {
            refreshing = true
        } else if !hasAnyCached {
            loading = true
        }
        error = ""
        defer {
            loading = false
            refreshing = false
        }

        var nextMap = byNode
        var nextErrors: [String: String] = [:]
        await withTaskGroup(of: (String, Result<HarnessQuotasResp, Error>).self) { group in
            for m in targets {
                group.addTask {
                    do {
                        let r = try await hub.loadHarnessQuotas(fresh: fresh, peerId: m.peerId)
                        return (m.peerId, .success(r))
                    } catch {
                        return (m.peerId, .failure(error))
                    }
                }
            }
            for await (key, result) in group {
                switch result {
                case .success(let r):
                    nextMap[key] = r
                case .failure(let err):
                    nextErrors[key] = err.localizedDescription
                }
            }
        }
        byNode = nextMap
        nodeErrors = nextErrors
        hub.saveCachedHarnessQuotas(nextMap)
    }
}
