import SwiftUI
extension SettingsContextTab {
    private var probeHarnessOptions: [(String, String)] { let list = installedHarnesses.isEmpty ? harnesses : installedHarnesses; return list.map { ($0.id, $0.title) } }
    @ViewBuilder private var refreshCacheHeaderButton: some View {
        Button { refreshCacheWindows() } label: {
            HubLoadingLabel(loading: busy == "cache:refresh") { Text(hub.t("refresh")).hubTouchTarget() }
        }.buttonStyle(.borderless).font(AppFont.font(.secondary)).textCase(nil).disabled(busy == "cache:refresh")
    }
    @ViewBuilder var cacheWindowsSection: some View {
        let runningProbes = hub.activeCacheProbes.filter { !$0.isTerminal }
        Section {
            Text(hub.t("cacheWindowsNote")).font(AppFont.font(.caption)).foregroundStyle(p.mute).fixedSize(horizontal: false, vertical: true)
            if !runningProbes.isEmpty { ForEach(runningProbes) { job in activeProbeRow(job) } }
            if hub.cacheWindowProfiles.isEmpty { Text(hub.t("cacheWindowsEmpty")).font(AppFont.font(.secondary)).foregroundStyle(p.mute).fixedSize(horizontal: false, vertical: true) } else { ForEach(hub.cacheWindowProfiles) { profile in cacheProfileRow(profile) } }
            manualProbeFormRow
        } header: {
            HStack {
                Text(hub.t("cacheWindowsTitle"))
                Spacer()
                refreshCacheHeaderButton
            }
        }
    }
    @ViewBuilder private func activeProbeRow(_ job: CacheProbeJob) -> some View {
        let stopKey = "cache:stop:\(job.profileKey)"
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .center, spacing: 8) {
                ProgressView().controlSize(platformInlineProgressControlSize)
                FlowLayout(spacing: 6) {
                    Tag(text: job.harness, bg: p.s1, fg: p.text2)
                    Tag(text: cacheProbePhaseLabel(job.effectivePhase), bg: p.lilac, fg: p.lilacInk)
                }
                Spacer(minLength: 8)
                Button { cancelCacheProbe(job.profileKey) } label: {
                    HubLoadingLabel(loading: busy == stopKey) { Text(hub.t("cacheProbeStop")) }
                }
                .buttonStyle(.bordered).controlSize(platformControlSize).disabled(busy == stopKey)
            }
            Text(job.displayTarget).font(AppFont.font(.secondary, weight: .semibold, design: .monospaced)).foregroundStyle(p.text).fixedSize(horizontal: false, vertical: true)
            let progressText = formatProbeProgress(job)
            if !progressText.isEmpty { Text(progressText).font(AppFont.font(.caption)).foregroundStyle(p.mute).fixedSize(horizontal: false, vertical: true) }
            if let errMsg = job.error, !errMsg.isEmpty { Text(errMsg).font(AppFont.font(.caption)).foregroundStyle(p.danger).fixedSize(horizontal: false, vertical: true) }
        }.padding(.vertical, 2)
    }
    @ViewBuilder private func cacheProfileRow(_ profile: CacheWindowProfile) -> some View {
        let runningJob = hub.activeCacheProbes.first { $0.profileKey == profile.profileKey && !$0.isTerminal }; let status = profile.effectiveStatus; let statusColors = cacheStatusTagColors(status); let probeKey = "cache:probe:\(profile.profileKey)"; let stopKey = "cache:stop:\(profile.profileKey)"; let deleteKey = "cache:delete:\(profile.profileKey)"
        VStack(alignment: .leading, spacing: 6) {
            FlowLayout(spacing: 6) {
                Tag(text: profile.harness, bg: p.s1, fg: p.text2)
                Tag(text: hub.t("cacheStatus_\(status)"), bg: statusColors.bg, fg: statusColors.fg)
            }
            Text(profile.displayTarget).font(AppFont.font(.secondary, weight: .semibold, design: .monospaced)).foregroundStyle(p.text).fixedSize(horizontal: false, vertical: true)
            FlowLayout(spacing: 8) {
                Text(formatCacheWindow(profile)).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text2)
                Text(hub.t("cacheWindowSamples", ["n": profile.sampleCount ?? 0])).font(AppFont.font(.caption)).foregroundStyle(p.mute)
            }
            HStack(spacing: 8) {
                if runningJob != nil {
                    Button { cancelCacheProbe(profile.profileKey) } label: {
                        HubLoadingLabel(loading: busy == stopKey) { Text(hub.t("cacheProbeStop")) }
                    }
                    .buttonStyle(.bordered).controlSize(platformControlSize).disabled(busy == stopKey)
                } else {
                    Button { startCacheProbe(key: probeKey, harness: profile.harness, provider: profile.provider ?? "", model: profile.model) } label: {
                        HubLoadingLabel(loading: busy == probeKey) { Text(hub.t("cacheProbeBtn")) }
                    }
                    .buttonStyle(.bordered).controlSize(platformControlSize).disabled(!busy.isEmpty)
                }
                Button(role: .destructive) { confirmDeleteCacheProfile(profile) } label: {
                    HubLoadingLabel(loading: busy == deleteKey) { Text(hub.t("cacheProfileReset")) }
                }
                .buttonStyle(.bordered).controlSize(platformControlSize).disabled(runningJob != nil || !busy.isEmpty)
                Spacer(minLength: 0)
            }
        }.padding(.vertical, 2)
    }
    @ViewBuilder private var manualProbeFormRow: some View {
        let trimmedHarness = probeHarness.trimmingCharacters(in: .whitespacesAndNewlines); let trimmedModel = probeModel.trimmingCharacters(in: .whitespacesAndNewlines); let canStart = !trimmedHarness.isEmpty && !trimmedModel.isEmpty && busy != "cache:probe"
        VStack(alignment: .leading, spacing: 10) {
            Text(hub.t("cacheProbeManualTitle")).font(AppFont.font(.secondary, weight: .semibold)).foregroundStyle(p.text)
            HubFormField(label: hub.t("cacheProbeModel")) {
                HarnessModelFieldRow(
                    title: hub.t("cacheProbeModel"),
                    harness: $probeHarness,
                    model: $probeModel,
                    placeholder: hub.t("cacheProbeModelPh"),
                    allowDefault: false,
                    onError: { error = $0 }
                )
            }
            HubFormField(label: hub.t("cacheProbeProvider")) { TextField(hub.t("cacheProbeProvider"), text: $probeProvider, prompt: Text(hub.t("cacheProbeProviderPh"))).monoInput() }
            HStack {
                Spacer(minLength: 8)
                Button { startCacheProbe(key: "cache:probe", harness: trimmedHarness, provider: probeProvider.trimmingCharacters(in: .whitespacesAndNewlines), model: trimmedModel) } label: {
                    HubLoadingLabel(loading: busy == "cache:probe") { Text(hub.t("cacheProbeStart")) }
                }
                .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground(disabled: !canStart).controlSize(platformControlSize).disabled(!canStart)
            }
        }.padding(.vertical, 2)
    }
    private func cacheStatusTagColors(_ status: String) -> (bg: Color, fg: Color) { switch status { case "probed": return (p.sage, p.sageInk); case "unsupported": return (p.pink, p.pinkInk); case "learning": return (p.s1, p.text2); default: return (p.s1, p.mute) } }; private func cacheProbePhaseLabel(_ phase: String) -> String { switch phase { case "smoke", "bracketing", "binary_search", "done", "error", "cancelled": return hub.t("cacheProbePhase_\(phase)"); default: return phase } }; private func formatDurationSec(_ sec: Int) -> String { if sec < 60 { return "\(sec)s" }; if sec < 3600 { let m = sec / 60; let rem = sec % 60; return rem == 0 ? "\(m)m" : "\(m)m\(rem)s" }; let h = sec / 3600; let m = (sec % 3600) / 60; return m == 0 ? "\(h)h" : "\(h)h\(m)m" }; private func formatCacheWindow(_ profile: CacheWindowProfile) -> String { if profile.effectiveStatus == "unsupported" { return hub.t("cacheWindowUnsupported") }; let est = profile.estimatedTtlSec ?? 0; let low = profile.lowerBoundSec ?? 0; let high = profile.upperBoundSec ?? 0; if est > 0 && low > 0 && high > 0 { return "~\(formatDurationSec(est)) (\(low)-\(high)s)" }; if est > 0 { return "~\(formatDurationSec(est))" }; if low > 0 && high > 0 { return "\(low)-\(high)s" }; if low > 0 { return ">=\(formatDurationSec(low))" }; if high > 0 { return "<=\(formatDurationSec(high))" }; return hub.t("cacheWindowUnknown") }
    private func formatProbeProgress(_ job: CacheProbeJob) -> String { var parts: [String] = []; if let step = job.step, step > 0 { parts.append(hub.t("cacheProbeStep", ["step": step])) }; let low = job.lowerBoundSec ?? 0; let high = job.upperBoundSec ?? 0; if low > 0 && high > 0 { parts.append("\(low)-\(high)s") } else if low > 0 { parts.append(">=\(low)s") } else if high > 0 { parts.append("<=\(high)s") }; if let msg = job.message?.trimmingCharacters(in: .whitespacesAndNewlines), !msg.isEmpty { parts.append(msg) }; return parts.joined(separator: " · ") }; private func refreshCacheWindows() { run("cache:refresh", "opFailed") { _ = try await hub.loadCacheWindows(); return nil } }; private func startCacheProbe(key: String, harness: String, provider: String, model: String) { run(key, "opFailed") { _ = try await hub.startCacheWindowProbe(harness: harness, provider: provider, model: model); return hub.t("cacheProbeStarted") } }; private func cancelCacheProbe(_ profileKey: String) { run("cache:stop:\(profileKey)", "opFailed") { _ = try await hub.cancelCacheWindowProbe(profileKey: profileKey); return hub.t("cacheProbeStopped") } }
    private func confirmDeleteCacheProfile(_ profile: CacheWindowProfile) { confirm = ConfirmItem(title: hub.t("cacheProfileResetTitle"), message: hub.t("cacheProfileResetDesc", ["name": profile.displayTarget])) { run("cache:delete:\(profile.profileKey)", "opFailed") { _ = try await hub.deleteCacheWindowProfile(profileKey: profile.profileKey); return hub.t("cacheProfileResetDone") } } }

    @ViewBuilder
    var contextReceiptsSection: some View {
        let botOptions: [(String, String)] = hub.bots.map { ($0.id, $0.displayName) }
        Section {
            if !botOptions.isEmpty {
                HubMenuPicker(
                    title: hub.t("ctxReceiptsSelectBot"),
                    selection: Binding(
                        get: { receiptBotId.isEmpty ? (botOptions.first?.0 ?? "") : receiptBotId },
                        set: { next in
                            guard next != receiptBotId else { return }
                            receiptBotId = next
                            expandedReceiptId = nil
                            Task { await loadReceiptsAndBlocks(botId: next) }
                        }
                    ),
                    options: botOptions
                )
            }
            if receiptsLoading && receipts.isEmpty && compactionBlocks.isEmpty {
                HStack(spacing: 8) {
                    ProgressView().controlSize(platformInlineProgressControlSize)
                    Text(hub.t("loading")).font(AppFont.font(.secondary)).foregroundStyle(p.mute)
                }
            } else if receipts.isEmpty && compactionBlocks.isEmpty {
                Text(hub.t("ctxReceiptsEmpty"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
            } else {
                if !compactionBlocks.isEmpty {
                    ForEach(compactionBlocks) { block in
                        VStack(alignment: .leading, spacing: 4) {
                            HStack(spacing: 6) {
                                if let tier = block.tier {
                                    Tag(text: "T\(tier)", bg: p.lilac, fg: p.lilacInk)
                                }
                                Text((block.topic?.isEmpty == false ? block.topic! : block.id))
                                    .font(AppFont.font(.secondary, weight: .semibold))
                                    .foregroundStyle(p.text)
                                    .lineLimit(1)
                                Spacer(minLength: 4)
                                if let before = block.tokenBefore, let after = block.tokenAfter {
                                    Text("\(formatCompactTokens(before)) → \(formatCompactTokens(after))")
                                        .font(AppFont.font(.caption, design: .monospaced))
                                        .foregroundStyle(p.mute)
                                }
                            }
                            if let summary = block.summary, !summary.isEmpty {
                                Text(summary)
                                    .font(AppFont.font(.caption))
                                    .foregroundStyle(p.text2)
                                    .lineLimit(3)
                            }
                        }
                        .padding(.vertical, 2)
                    }
                }
                ForEach(receipts) { rec in
                    let isExpanded = expandedReceiptId == rec.id
                    VStack(alignment: .leading, spacing: 4) {
                        Button {
                            expandedReceiptId = isExpanded ? nil : rec.id
                        } label: {
                            HStack(spacing: 6) {
                                Text("#\(rec.turn)")
                                    .font(AppFont.font(.caption, weight: .semibold, design: .monospaced))
                                    .foregroundStyle(p.text)
                                Tag(text: rec.harness, bg: p.s1, fg: p.text2)
                                if rec.warmCacheHit > 0 {
                                    Tag(text: "HIT", bg: p.sage, fg: p.sageInk)
                                } else if let cold = rec.coldReason, !cold.isEmpty {
                                    Tag(text: cold, bg: p.s2, fg: p.busyInk)
                                }
                                Spacer(minLength: 4)
                                Text(rec.createdAt)
                                    .font(AppFont.font(.caption, design: .monospaced))
                                    .foregroundStyle(p.mute)
                                    .lineLimit(1)
                                Image(systemName: isExpanded ? "chevron.up" : "chevron.down")
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .foregroundStyle(p.mute)
                                    .accessibilityHidden(true)
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.borderless)
                        if let hash = rec.prefixHash, !hash.isEmpty {
                            Text(String(hash.prefix(16)))
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(p.mute)
                        }
                        if isExpanded && !rec.receiptJson.isEmpty {
                            Text(rec.receiptJson)
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(p.text2)
                                .textSelection(.enabled)
                                .padding(8)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .background(p.s1, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                        }
                    }
                    .padding(.vertical, 2)
                }
            }
        } header: {
            HStack {
                Text(hub.t("ctxReceiptsTitle"))
                Spacer()
                Button {
                    let target = receiptBotId.isEmpty ? (hub.bots.first?.id ?? "") : receiptBotId
                    Task { await loadReceiptsAndBlocks(botId: target) }
                } label: {
                    HubLoadingLabel(loading: receiptsLoading) { Text(hub.t("refresh")).hubTouchTarget() }
                }
                .buttonStyle(.borderless)
                .font(AppFont.font(.secondary))
                .textCase(nil)
                .disabled(receiptsLoading || hub.bots.isEmpty)
            }
        }
    }
}
