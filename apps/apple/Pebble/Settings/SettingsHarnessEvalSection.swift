import SwiftUI

extension SettingsContextTab {
    @ViewBuilder
    var harnessEvalSection: some View {
        let stats = hub.contextStats
        let evals = stats?.harnessEvaluations ?? []
        let platTokens = stats?.platformPromptEstTokens ?? 0
        let platChars = stats?.platformPromptChars ?? 0
        let displayDays = stats?.days ?? evalDays

        Section {
            HubSegmentedPicker(
                selection: $evalDays,
                options: [
                    (7, hub.t("harnessEvalDays7")),
                    (30, hub.t("harnessEvalDays30")),
                    (90, hub.t("harnessEvalDays90")),
                ]
            )
            .onChange(of: evalDays) { _, nextDays in
                refreshContextStats(days: nextDays)
            }

            if evals.isEmpty {
                Text(hub.t("harnessEvalEmpty"))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.mute)
                    .fixedSize(horizontal: false, vertical: true)
                    .padding(.vertical, 4)
            } else {
                VStack(alignment: .leading, spacing: 10) {
                    ForEach(evals) { ev in
                        harnessEvalRow(ev)
                    }
                }
                .padding(.vertical, 2)
            }
        } header: {
            Text(hub.t("harnessEvalTitle"))
        } footer: {
            let desc = hub.t("harnessEvalDesc", ["days": displayDays])
            if platTokens > 0 {
                let baseText = hub.t("harnessEvalPlatformBase", [
                    "tokens": formatCompactTokens(platTokens),
                    "chars": "\(platChars)",
                ])
                Text("\(desc)\n\(baseText)")
            } else {
                Text(desc)
            }
        }
    }

    private func harnessDisplayLabel(_ id: String) -> String {
        let norm = id.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if let match = harnesses.first(where: { $0.id.lowercased() == norm }) {
            return match.title
        }
        return id
    }

    private func overallBadgeColors(_ health: String) -> (bg: Color, fg: Color, key: String) {
        switch health {
        case "good":
            return (p.sage, p.sageInk, "harnessEvalHealthGood")
        case "warn":
            return (p.s1, p.busyInk, "harnessEvalHealthWarn")
        case "critical":
            return (p.pink, p.pinkInk, "harnessEvalHealthCritical")
        default:
            return (p.s1, p.mute, "harnessEvalHealthNoData")
        }
    }

    private func startupTone(_ health: String) -> (fg: Color, key: String) {
        switch health {
        case "good":
            return (p.sageInk, "harnessEvalStartupGood")
        case "heavy":
            return (p.busyInk, "harnessEvalStartupHeavy")
        case "critical":
            return (p.danger, "harnessEvalStartupCritical")
        default:
            return (p.mute, "harnessEvalHealthNoData")
        }
    }

    private func cacheTone(_ health: String) -> (fg: Color, key: String) {
        switch health {
        case "good":
            return (p.sageInk, "harnessEvalCacheGood")
        case "low":
            return (p.busyInk, "harnessEvalCacheLow")
        case "critical":
            return (p.danger, "harnessEvalCacheCritical")
        default:
            return (p.mute, "harnessEvalHealthNoData")
        }
    }

    @ViewBuilder
    private func harnessEvalRow(_ ev: HarnessCacheEval) -> some View {
        let label = harnessDisplayLabel(ev.harness)
        let badge = overallBadgeColors(ev.overallHealth)
        let sTone = startupTone(ev.startupHealth)
        let cTone = cacheTone(ev.cacheHealth)
        let hasStartup = ev.firstTurnCount > 0 && ev.avgFirstTurnTokens > 0
        let hasWarm = ev.warmTurnCount > 0
        let hasPassive = ev.passiveEvalCount > 0
        let effectiveRate: Double? = hasWarm ? ev.avgCacheHitRate : (hasPassive ? ev.passiveHitRate : nil)
        let clampedFraction = effectiveRate.map { min(max($0, 0), 1) }
        let showHeavyHint = ev.startupHealth == "heavy" || ev.startupHealth == "critical"
        let showLowCacheHint = ev.cacheHealth == "low" || ev.cacheHealth == "critical"
        let cols = dynamicTypeSize.isAccessibilitySize
            ? [GridItem(.flexible(), spacing: 8)]
            : [
                GridItem(.flexible(), spacing: 8),
                GridItem(.flexible(), spacing: 8),
            ]

        VStack(alignment: .leading, spacing: 10) {
            HStack(alignment: .center, spacing: 6) {
                Text(label)
                    .font(AppFont.font(.secondary, weight: .semibold))
                    .foregroundStyle(p.text)
                    .lineLimit(1)
                if label.lowercased() != ev.harness.lowercased() {
                    Text(ev.harness)
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                }
                Spacer(minLength: 6)
                Tag(text: hub.t(badge.key), bg: badge.bg, fg: badge.fg)
            }

            LazyVGrid(columns: cols, spacing: 8) {
                VStack(alignment: .leading, spacing: 4) {
                    HStack(spacing: 4) {
                        Text(hub.t("harnessEvalStartupLabel"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                        Spacer(minLength: 4)
                        Text(hub.t(sTone.key))
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(sTone.fg)
                            .lineLimit(1)
                    }
                    Text(hasStartup ? formatCompactTokens(ev.avgFirstTurnTokens) : "—")
                        .font(AppFont.font(.cardTitle, weight: .bold))
                        .monospacedDigit()
                        .foregroundStyle(p.text)
                        .lineLimit(1)
                        .minimumScaleFactor(0.85)
                    FlowLayout(spacing: 6) {
                        if ev.firstTurnCount > 0 {
                            Text(hub.t("harnessEvalColdTurns", ["n": ev.firstTurnCount]))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                        }
                        if ev.p90FirstTurnTokens > 0 && ev.p90FirstTurnTokens != ev.avgFirstTurnTokens {
                            Text(hub.t("harnessEvalP90", ["tokens": formatCompactTokens(ev.p90FirstTurnTokens)]))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                        }
                        if ev.estBasePromptTokens > 0 {
                            Text(hub.t("harnessEvalBase", ["tokens": formatCompactTokens(ev.estBasePromptTokens)]))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                        }
                    }
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 9)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                .background(p.float, in: RoundedRectangle(cornerRadius: 10, style: .continuous))

                VStack(alignment: .leading, spacing: 4) {
                    HStack(spacing: 4) {
                        Text(hub.t("harnessEvalCacheLabel"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                            .lineLimit(1)
                        Spacer(minLength: 4)
                        Text(hub.t(cTone.key))
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(cTone.fg)
                            .lineLimit(1)
                    }
                    Text(effectiveRate.map { formatHitRatePercent($0) } ?? "—")
                        .font(AppFont.font(.cardTitle, weight: .bold))
                        .monospacedDigit()
                        .foregroundStyle(p.text)
                        .lineLimit(1)
                        .minimumScaleFactor(0.85)
                    if let frac = clampedFraction {
                        GeometryReader { geo in
                            ZStack(alignment: .leading) {
                                Capsule().fill(p.s2)
                                Capsule()
                                    .fill(cTone.fg)
                                    .frame(width: max(4, geo.size.width * frac))
                            }
                        }
                        .frame(height: 4)
                        .accessibilityHidden(true)
                    }
                    FlowLayout(spacing: 6) {
                        if hasWarm {
                            Text(hub.t("harnessEvalWarmTurns", ["n": ev.warmTurnCount]))
                                .font(AppFont.font(.caption))
                                .foregroundStyle(p.mute)
                        }
                        if hasPassive {
                            Text(hub.t("harnessEvalPassiveObs", [
                                "n": ev.passiveEvalCount,
                                "rate": formatHitRatePercent(ev.passiveHitRate),
                            ]))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                        }
                        if ev.totalCacheReadTokens > 0 || ev.totalCacheWriteTokens > 0 {
                            Text(hub.t("harnessEvalReadWrite", [
                                "read": formatCompactTokens(Int(min(ev.totalCacheReadTokens, Int64(Int.max)))),
                                "write": formatCompactTokens(Int(min(ev.totalCacheWriteTokens, Int64(Int.max)))),
                            ]))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.mute)
                        }
                    }
                }
                .padding(.horizontal, 10)
                .padding(.vertical, 9)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                .background(p.float, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
            }

            if showHeavyHint || showLowCacheHint {
                VStack(alignment: .leading, spacing: 3) {
                    if showHeavyHint {
                        Text(hub.t("harnessEvalHintHeavy"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.text2)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    if showLowCacheHint {
                        Text(hub.t("harnessEvalHintLowCache"))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.text2)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                }
                .padding(.top, 2)
            }
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }
}
