import SwiftUI

struct SettingsQuotaTab: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    @Binding var error: String

    @State private var selectedPeerId = ""
    @State private var loading = false
    @State private var refreshing = false
    @State private var resp: HarnessQuotasResp?

    private var onlineNodes: [NodeInfo] {
        let selfId = hub.serverInfo?.hostId ?? ""
        return hub.nodes.filter { $0.connected == true || (!selfId.isEmpty && $0.id == selfId) }
    }

    private var quotas: [HarnessQuota] { resp?.quotas ?? [] }
    private var liveQuotas: [HarnessQuota] { quotas.filter { $0.installed && $0.status == "ok" } }
    private var otherInstalled: [HarnessQuota] { quotas.filter { $0.installed && $0.status != "ok" } }
    private var notInstalledCount: Int { quotas.filter { !$0.installed }.count }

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
                        Task { await load(fresh: true) }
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
            if onlineNodes.count > 1 {
                let selfId = hub.serverInfo?.hostId ?? ""
                Picker(hub.t("quotaDeviceLabel"), selection: $selectedPeerId) {
                    ForEach(onlineNodes) { node in
                        Text(node.name?.isEmpty == false ? node.name! : node.id)
                            .tag(node.id == selfId ? "" : node.id)
                    }
                }
            }
        }
        .task(id: selectedPeerId) {
            await load(fresh: false)
        }

        if loading && resp == nil {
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
        } else if let _ = resp, liveQuotas.isEmpty && otherInstalled.isEmpty {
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
        }

        if !liveQuotas.isEmpty {
            ForEach(liveQuotas) { q in
                Section {
                    HStack(spacing: 8) {
                        Text(q.label.isEmpty ? q.harnessId : q.label)
                            .font(AppFont.font(.cardTitle, weight: .semibold))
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
                } header: {
                    if q.id == liveQuotas.first?.id {
                        Text(hub.t("quotaLiveSection"))
                    }
                }
            }
        }

        if !otherInstalled.isEmpty {
            Section(hub.t("quotaOtherSection")) {
                ForEach(otherInstalled) { q in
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
                }
            }
        }

        if notInstalledCount > 0 {
            Section {
                HStack {
                    Text(hub.t("quotaNotInstalledCount", ["count": notInstalledCount]))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                    Spacer(minLength: 4)
                    Button(hub.t("quotaOpenModels")) {
                        router.selectSettingsTab(.models)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                }
            }
        }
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
        case "api_key": return (hub.t("quotaStatusApiKey"), p.s1, p.text2)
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
        guard let iso = resp?.fetchedAt, let dt = parseISO(iso) else { return nil }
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

    private func load(fresh: Bool) async {
        guard hub.isConnected else { return }
        if fresh { refreshing = true } else { loading = true }
        error = ""
        defer {
            loading = false
            refreshing = false
        }
        do {
            resp = try await hub.loadHarnessQuotas(fresh: fresh, peerId: selectedPeerId.isEmpty ? nil : selectedPeerId)
        } catch {
            self.error = error.localizedDescription
        }
    }
}
