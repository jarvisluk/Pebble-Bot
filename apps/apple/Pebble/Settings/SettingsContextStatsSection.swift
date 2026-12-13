import SwiftUI

extension SettingsContextTab {
    @ViewBuilder
    private var refreshStatsHeaderButton: some View {
        Button {
            refreshContextStats()
        } label: {
            HubLoadingLabel(loading: busy == "ctx:refresh") {
                Text(hub.t("refresh"))
                    .hubTouchTarget()
            }
        }
        .buttonStyle(.borderless)
        .font(AppFont.font(.secondary))
        .textCase(nil)
        .disabled(busy == "ctx:refresh")
    }

    @ViewBuilder
    var contextStatsSection: some View {
        let stats = hub.contextStats
        let recent = Array((stats?.recentRotations ?? []).prefix(20))

        Section {
            contextStatsKpiGrid(stats)

            if let diags = stats?.diagnostics, !diags.isEmpty {
                VStack(alignment: .leading, spacing: 6) {
                    ForEach(diags) { diag in
                        let bg: Color = diag.severity == "warn"
                            ? p.busy.opacity(p.dark ? 0.22 : 0.14)
                            : diag.severity == "ok" ? p.sage : p.s1
                        let fg: Color = diag.severity == "warn"
                            ? p.busyInk
                            : diag.severity == "ok" ? p.sageInk : p.text2
                        Text(contextDiagnosticMessage(diag, hub: hub))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(fg)
                            .fixedSize(horizontal: false, vertical: true)
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 8)
                            .background(bg, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    }
                }
                .padding(.vertical, 2)
            }

            VStack(alignment: .leading, spacing: 10) {
                Text(hub.t("ctxStatsRecentTitle"))
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.text)

                if recent.isEmpty {
                    Text(hub.t("ctxStatsEmpty"))
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(p.mute)
                        .fixedSize(horizontal: false, vertical: true)
                } else {
                    VStack(alignment: .leading, spacing: 0) {
                        ForEach(Array(recent.enumerated()), id: \.element.id) { idx, rot in
                            if idx > 0 {
                                Rectangle()
                                    .fill(p.s2)
                                    .frame(height: 0.5)
                                    .padding(.vertical, 8)
                            }
                            recentRotationRow(rot)
                        }
                    }
                }
            }
            .padding(.vertical, 2)
        } header: {
            HStack {
                Text(hub.t("ctxStatsTitle"))
                Spacer()
                refreshStatsHeaderButton
            }
        } footer: {
            Text(hub.t("ctxStatsDesc", ["days": stats?.days ?? 30]))
        }
    }

    @ViewBuilder
    private func contextStatsKpiGrid(_ stats: ContextStatsSummary?) -> some View {
        let cols = dynamicTypeSize.isAccessibilitySize
            ? [GridItem(.flexible(), spacing: 8)]
            : [
                GridItem(.flexible(), spacing: 8),
                GridItem(.flexible(), spacing: 8),
            ]
        let hitRateValue: String = {
            guard let stats, stats.cacheEvalCount > 0 else { return "—" }
            return formatHitRatePercent(stats.totalCacheHitRate)
        }()
        let hitRateSub: String? = {
            guard let stats, stats.cacheEvalCount > 0 else { return nil }
            return "\(stats.cacheHitCount)/\(stats.cacheEvalCount)"
        }()
        let cleanStartsValue = stats.map { "\($0.rotationCount)" } ?? "—"
        let avgFirstTurnValue: String = {
            guard let stats, stats.avgFirstTurnContextTokens > 0 else { return "—" }
            return formatCompactTokens(stats.avgFirstTurnContextTokens)
        }()
        let savedTokensValue: String = {
            guard let stats else { return "—" }
            if stats.totalSavedTokens > 0 { return formatCompactTokens(stats.totalSavedTokens) }
            if stats.totalSavedTokens < 0 { return "-\(formatCompactTokens(abs(stats.totalSavedTokens)))" }
            return "0"
        }()
        let hasSaved = (stats?.totalSavedTokens ?? 0) > 0
        let warmActions = stats?.warmActionCount ?? 0
        let warmLate = stats?.warmTooLateCount ?? 0
        let warmHitValue: String = warmActions > 0 ? formatHitRatePercent(stats?.warmHitRate) : "—"
        let missedCold = stats?.missedColdTurns ?? 0
        let missedColdValue: String = {
            guard let stats else { return "—" }
            return missedCold > 0 ? "\(missedCold) (\(formatCompactTokens(stats.missedColdTokens)))" : "0"
        }()
        let premature = stats?.prematureRotationCount ?? 0
        let prematureValue = stats.map { "\($0.prematureRotationCount)" } ?? "—"
        let recallValue: String = {
            guard let stats, stats.rotationCount > 0 else { return "—" }
            return formatHitRatePercent(stats.postRotationRecallRate)
        }()

        LazyVGrid(columns: cols, spacing: 8) {
            kpiCard(
                label: hub.t("ctxStatsCacheHitRate"),
                value: hitRateValue,
                sublabel: hitRateSub,
                valueColor: p.text
            )
            kpiCard(
                label: hub.t("ctxStatsCleanStarts"),
                value: cleanStartsValue,
                sublabel: nil,
                valueColor: p.text
            )
            kpiCard(
                label: hub.t("ctxStatsAvgFirstTurn"),
                value: avgFirstTurnValue,
                sublabel: nil,
                valueColor: p.text
            )
            kpiCard(
                label: hub.t("ctxStatsSavedTokens"),
                value: savedTokensValue,
                sublabel: nil,
                valueColor: hasSaved ? p.sageInk : p.text
            )
            kpiCard(
                label: hub.t("ctxStatsKpiWarmHit"),
                value: warmHitValue,
                sublabel: warmLate > 0 ? "\(warmLate) \(hub.t("ctxRotWarmLate"))" : nil,
                valueColor: warmLate > 0 ? p.busyInk : p.text
            )
            kpiCard(
                label: hub.t("ctxStatsKpiMissedCold"),
                value: missedColdValue,
                sublabel: nil,
                valueColor: missedCold >= 2 ? p.busyInk : p.text
            )
            kpiCard(
                label: hub.t("ctxStatsKpiPremature"),
                value: prematureValue,
                sublabel: nil,
                valueColor: premature > 0 ? p.busyInk : p.text
            )
            kpiCard(
                label: hub.t("ctxStatsKpiPostRecall"),
                value: recallValue,
                sublabel: nil,
                valueColor: p.text
            )
        }
        .padding(.vertical, 2)
    }

    @ViewBuilder
    private func kpiCard(label: String, value: String, sublabel: String?, valueColor: Color) -> some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Text(value)
                    .font(AppFont.font(.cardTitle, weight: .bold))
                    .monospacedDigit()
                    .foregroundStyle(valueColor)
                    .lineLimit(1)
                    .minimumScaleFactor(0.8)
                if let sublabel, !sublabel.isEmpty {
                    Text(sublabel)
                        .font(AppFont.font(.caption))
                        .monospacedDigit()
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                }
            }
            Text(label)
                .font(AppFont.font(.caption))
                .foregroundStyle(p.mute)
                .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                .minimumScaleFactor(0.85)
        }
        .padding(.horizontal, 12)
        .padding(.vertical, 10)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }

    @ViewBuilder
    private func recentRotationRow(_ rot: ContextRotationRecord) -> some View {
        let botName = hub.bots.first(where: { $0.id == rot.botId })?.displayName ?? rot.botId
        let saved = rot.effectiveSavedTokens
        let timeStr = formatShortTime(rot.createdAt)

        VStack(alignment: .leading, spacing: 5) {
            HStack(alignment: .center, spacing: 6) {
                Text(botName.isEmpty ? rot.id : botName)
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.text)
                    .lineLimit(1)
                Tag(text: contextRotationReasonLabel(rot.reason, hub: hub), bg: p.s1, fg: p.text2)
                Spacer(minLength: 6)
                if !timeStr.isEmpty {
                    Text(timeStr)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                }
            }

            FlowLayout(spacing: 6) {
                if rot.prevContextTokens > 0 || rot.effectiveNewTokens > 0 {
                    Text(formatRotationTransition(rot))
                        .font(AppFont.font(.secondary, weight: .medium, design: .monospaced))
                        .foregroundStyle(p.text)
                }
                if saved > 0 {
                    Tag(
                        text: hub.t("ctxStatsSavedBadge", ["tokens": formatCompactTokens(saved)]),
                        bg: p.sage,
                        fg: p.sageInk
                    )
                }
                if let warmHit = rot.warmHit {
                    Tag(
                        text: hub.t(warmHit ? "ctxRotWarmHit" : "ctxRotWarmLate"),
                        bg: warmHit ? p.sage : p.busy.opacity(p.dark ? 0.22 : 0.14),
                        fg: warmHit ? p.sageInk : p.busyInk
                    )
                }
                if rot.recalledAfter {
                    Tag(text: hub.t("ctxRotRecalled"), bg: p.s1, fg: p.text2)
                }
                if let src = contextTTLSourceLabel(rot.ttlSource, hub: hub) {
                    Tag(text: src, bg: p.s1, fg: p.mute)
                }
            }

            if rot.reason != "auto_compact" {
                FlowLayout(spacing: 8) {
                    if rot.idleSec > 0 || rot.effectiveTtlSec > 0 {
                        Text(hub.t("ctxStatsIdleTtl", [
                            "idle": formatContextDurationSec(rot.idleSec),
                            "ttl": formatContextDurationSec(rot.effectiveTtlSec),
                        ]))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                    }
                    if rot.seedMessages > 0 || rot.seedChars > 0 {
                        Text(hub.t("ctxStatsSeedSummary", [
                            "msgs": rot.seedMessages,
                            "chars": formatCompactChars(rot.seedChars),
                        ]))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                    }
                    if rot.memorySnapshotChars > 0 {
                        Text(hub.t("ctxStatsMemSummary", [
                            "chars": formatCompactChars(rot.memorySnapshotChars),
                        ]))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                    }
                }
            }
        }
    }

    func refreshContextStats(days: Int? = nil) {
        let targetDays = days ?? evalDays
        run("ctx:refresh", "opFailed") {
            _ = try await hub.loadContextStats(days: targetDays)
            return nil
        }
    }
}
