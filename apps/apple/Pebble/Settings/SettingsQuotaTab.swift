import SwiftUI

private struct QuotaMachineTarget: Identifiable, Hashable {
    let cacheKey: String
    let peerId: String // empty = local host
    let name: String
    let isLocal: Bool
    var id: String { cacheKey }
}

private struct QuotaMachineViewData: Identifiable {
    let machine: QuotaMachineTarget
    let resp: HarnessQuotasResp?
    let liveQuotas: [HarnessQuota]
    let issueQuotas: [HarnessQuota]
    let error: String?
    var id: String { machine.cacheKey }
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
        let selfId = hub.serverInfo?.hostId ?? ""
        let localNode = selfId.isEmpty ? nil : hub.nodes.first(where: { $0.id == selfId })
        let localKey = selfId.isEmpty ? "__local__" : selfId
        let localName: String = {
            if let n = localNode?.name, !n.isEmpty { return n }
            if let pn = byNode[localKey]?.peerName, !pn.isEmpty { return pn }
            return hub.t("quotaThisDevice")
        }()
        var list: [QuotaMachineTarget] = [
            QuotaMachineTarget(cacheKey: localKey, peerId: "", name: localName, isLocal: true)
        ]
        let remotes = hub.nodes
            .filter { $0.connected == true && (selfId.isEmpty || $0.id != selfId) }
            .sorted { ($0.name ?? $0.id).localizedCaseInsensitiveCompare($1.name ?? $1.id) == .orderedAscending }
        for node in remotes {
            let title = (node.name?.isEmpty == false) ? node.name! : node.id
            list.append(QuotaMachineTarget(cacheKey: node.id, peerId: node.id, name: title, isLocal: false))
        }
        return list
    }

    private var machineViews: [QuotaMachineViewData] {
        machines.map { m in
            let r = byNode[m.cacheKey]
            let all = r?.quotas ?? []
            let live = all.filter { $0.installed && $0.status == "ok" }
            let issues = all.filter { $0.installed && ($0.status == "needs_login" || $0.status == "error") }
            return QuotaMachineViewData(
                machine: m,
                resp: r,
                liveQuotas: live,
                issueQuotas: issues,
                error: nodeErrors[m.cacheKey]
            )
        }
    }

    private var visibleMachines: [QuotaMachineViewData] {
        machineViews.filter { $0.hasContent || $0.resp == nil }
    }

    private var allLoadedEmpty: Bool {
        !loading && !machineViews.isEmpty && machineViews.allSatisfy { $0.resp != nil && !$0.hasContent }
    }

    private var nodesSignature: String {
        machines.map(\.cacheKey).joined(separator: ",")
    }

    var body: some View {
        Section {
            VStack(alignment: .leading, spacing: 8) {
                Text(hub.t("quotaIntro"))
                    .font(AppFont.font(.caption))
                    .foregroundStyle(p.text2)
                HStack(spacing: 10) {
                    if let updated = formattedUpdatedAt {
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
        .task(id: nodesSignature) {
            if !hydratedCache {
                byNode = hub.cachedHarnessQuotas()
                hydratedCache = true
            }
            await loadAll(fresh: false)
        }

        if loading && visibleMachines.allSatisfy({ $0.resp == nil }) {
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
        } else if allLoadedEmpty {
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
            ForEach(visibleMachines) { mv in
                if mv.resp != nil || !loading {
                    Section {
                        DisclosureGroup(isExpanded: expandedBinding(for: mv.machine)) {
                            machineBody(mv)
                        } label: {
                            HStack(spacing: 8) {
                                Text(mv.machine.name)
                                    .font(AppFont.font(.cardTitle, weight: .semibold))
                                    .foregroundStyle(p.text)
                                    .lineLimit(1)
                                if mv.machine.isLocal {
                                    Tag(text: hub.t("quotaThisDevice"), bg: p.s1, fg: p.text2)
                                }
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

    private func expandedBinding(for m: QuotaMachineTarget) -> Binding<Bool> {
        Binding(
            get: { expandedMap[m.cacheKey] ?? m.isLocal },
            set: { expandedMap[m.cacheKey] = $0 }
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

    private var formattedUpdatedAt: String? {
        var latestDate: Date?
        for m in machines {
            if let iso = byNode[m.cacheKey]?.fetchedAt, let dt = parseISO(iso) {
                if latestDate == nil || dt > latestDate! {
                    latestDate = dt
                }
            }
        }
        guard let dt = latestDate else { return nil }
        let df = DateFormatter()
        df.timeStyle = .medium
        df.dateStyle = .none
        return df.string(from: dt)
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
        let df = DateFormatter()
        df.dateFormat = "MMM d HH:mm"
        let formatted = df.string(from: dt)
        return rel.isEmpty ? formatted : "\(rel) · \(formatted)"
    }

    private func parseISO(_ iso: String) -> Date? {
        let f1 = ISO8601DateFormatter()
        f1.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let d = f1.date(from: iso) { return d }
        let f2 = ISO8601DateFormatter()
        f2.formatOptions = [.withInternetDateTime]
        return f2.date(from: iso)
    }

    private func loadAll(fresh: Bool) async {
        guard hub.isConnected else { return }
        let targets = machines
        let hasAnyCached = targets.contains { byNode[$0.cacheKey] != nil }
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
                        let r = try await hub.loadHarnessQuotas(fresh: fresh, peerId: m.peerId.isEmpty ? nil : m.peerId)
                        return (m.cacheKey, .success(r))
                    } catch {
                        return (m.cacheKey, .failure(error))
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
