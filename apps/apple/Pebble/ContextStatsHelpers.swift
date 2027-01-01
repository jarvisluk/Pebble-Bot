import SwiftUI; let defaultContextWindowTokens = 200_000; let minContextWindowTokens = 16_000; let maxContextWindowTokens = 4_000_000; let defaultAutoCompactThresholdPct = 75; let minAutoCompactThresholdPct = 50; let maxAutoCompactThresholdPct = 95; enum ContextFillLevel: Equatable { case normal; case warn; case high }; struct ContextFillState: Equatable { let usedTokens: Int; let windowTokens: Int; let pct: Int; let fillRatio: Double; let level: ContextFillLevel }; func computeContextFillState(usedTokens: Int?, windowTokens: Int?, fallbackWindowTokens: Int = defaultContextWindowTokens) -> ContextFillState? { guard let used = usedTokens, used > 0 else { return nil }; let window: Int; if let w = windowTokens, w > 0 { window = w } else if fallbackWindowTokens > 0 { window = fallbackWindowTokens } else { window = defaultContextWindowTokens }; let ratio = Double(used) / Double(window); let pct = Int((ratio * 100.0).rounded()); let fillRatio = min(max(ratio, 0), 1); let level: ContextFillLevel; if pct >= 80 { level = .high } else if pct >= 65 { level = .warn } else { level = .normal }; return ContextFillState(usedTokens: used, windowTokens: window, pct: pct, fillRatio: fillRatio, level: level) }; func computeContextFillState(session: SessionRecord?, fallbackWindowTokens: Int = defaultContextWindowTokens) -> ContextFillState? { guard let session else { return nil }; return computeContextFillState(usedTokens: session.lastContextTokens, windowTokens: session.contextWindowTokens, fallbackWindowTokens: fallbackWindowTokens) }
func formatCompactTokens(_ n: Int?) -> String { guard let n, n > 0 else { return "0" }; if n < 1000 { return "\(n)" }; if n < 100_000 { let k = Double(n) / 1000.0; let raw = String(format: "%.1f", k); let clean = raw.hasSuffix(".0") ? String(raw.dropLast(2)) : raw; return "\(clean)K" }; if n < 1_000_000 { return "\(Int((Double(n) / 1000.0).rounded()))K" }; let m = Double(n) / 1_000_000.0; let raw = String(format: "%.1f", m); let clean = raw.hasSuffix(".0") ? String(raw.dropLast(2)) : raw; return "\(clean)M" }; func formatCompactChars(_ n: Int) -> String { guard n > 0 else { return "0" }; return formatCompactTokens(n) }; func formatHitRatePercent(_ rate: Double?) -> String { guard let rate, rate.isFinite else { return "—" }; let pct: Int; if rate > 1.0 && rate <= 100.0 { pct = Int(rate.rounded()) } else { pct = Int((max(0.0, min(1.0, rate)) * 100.0).rounded()) }; return "\(pct)%" }
func formatContextDurationSec(_ sec: Int) -> String { let clamped = max(0, sec); if clamped < 60 { return "\(clamped)s" }; if clamped < 3600 { let m = clamped / 60; let rem = clamped % 60; return rem == 0 ? "\(m)m" : "\(m)m\(rem)s" }; let h = clamped / 3600; let m = (clamped % 3600) / 60; return m == 0 ? "\(h)h" : "\(h)h\(m)m" }; @MainActor func contextRotationReasonLabel(_ reason: String, hub: HubStore) -> String { let clean = reason.trimmingCharacters(in: .whitespacesAndNewlines); switch clean { case "cache_expired", "cost_optimal_uncertain_zone", "manual", "auto_compact", "warm_bloat_cost", "warm_window_limit", "context_limit_fallback", "checkpoint_session", "pebble_compact", "cold_turn_compact", "model_switched", "harness_switched", "cross_host_superseded": return hub.t("ctxRotationReason_\(clean)"); case "cost_saving": return hub.t("ctxRotationReason_cost_optimal_uncertain_zone"); case "": return hub.t("ctxRotationCleanStart"); default: return clean.replacingOccurrences(of: "_", with: " ") } }; @MainActor func contextTTLSourceLabel(_ source: String?, hub: HubStore) -> String? { guard let raw = source?.trimmingCharacters(in: .whitespacesAndNewlines), !raw.isEmpty else { return nil }; switch raw { case "response_1h": return hub.t("ctxTtlSourceResponse1h"); case "manual": return hub.t("ctxTtlSourceManual"); case "probed": return hub.t("ctxTtlSourceProbed"); case "learned": return hub.t("ctxTtlSourceLearned"); case "prior": return hub.t("ctxTtlSourcePrior"); case "fallback": return hub.t("ctxTtlSourceFallback"); default: return nil } }
@MainActor func contextDiagnosticMessage(_ diag: ContextRotationDiagnostic, hub: HubStore) -> String { let pct = Int((max(0.0, min(1.0, diag.rate)) * 100.0).rounded()); switch diag.code { case "warm_too_late": return hub.t("ctxDiagWarmTooLate", ["count": diag.count, "pct": pct]); case "premature_rotations": return hub.t("ctxDiagPremature", ["count": diag.count]); case "missed_cold_turns": return hub.t("ctxDiagMissedCold", ["count": diag.count, "tokens": formatCompactTokens(diag.tokens)]); case "negative_savings": return hub.t("ctxDiagNegativeSavings", ["count": diag.count]); case "high_recall_after_rotate": return hub.t("ctxDiagHighRecall", ["count": diag.count, "pct": pct]); case "healthy": return hub.t("ctxDiagHealthy"); default: return diag.code } }; func formatRotationTransition(_ rot: ContextRotationRecord) -> String { let prev = formatCompactTokens(rot.prevContextTokens); if rot.reason == "auto_compact" && rot.actualFirstTurnContextTokens <= 0 { return rot.prevContextTokens > 0 ? prev : "" }; if rot.actualFirstTurnContextTokens > 0 { let next = formatCompactTokens(rot.actualFirstTurnContextTokens); return rot.prevContextTokens > 0 ? "\(prev) → \(next)" : next }; if rot.reason != "manual", rot.estSeedTokens > 0 { let est = "~\(formatCompactTokens(rot.estSeedTokens))"; return rot.prevContextTokens > 0 ? "\(prev) → \(est)" : est }; return rot.prevContextTokens > 0 ? "\(prev) → —" : "" }
func formatManualRotationTransition(_ rot: ContextRotationRecord) -> String { let prev = formatCompactTokens(rot.prevContextTokens); let next = rot.actualFirstTurnContextTokens > 0 ? formatCompactTokens(rot.actualFirstTurnContextTokens) : "—"; return "\(prev) → \(next)" }
func manualRotationSavedTokens(_ rot: ContextRotationRecord) -> Int { guard rot.actualFirstTurnContextTokens > 0 else { return 0 }; return max(0, rot.prevContextTokens - rot.actualFirstTurnContextTokens) }
struct BotContextThermalState: Equatable { var tokens: Int; var isHot: Bool; var remainingSec: Int; var effectiveTtlSec: Int }; func computeBotContextThermalState(session: SessionRecord?, fallbackTtlSec: Int?, now: Date = Date()) -> BotContextThermalState? { guard let session, let tokens = session.lastContextTokens, tokens > 0 else { return nil }; let ttl = max(1, session.effectiveTtlSec ?? fallbackTtlSec ?? 300); let isHot: Bool; let remaining: Int; if let touchDate = parseISO(session.lastCacheTouchAt) { let elapsed = now.timeIntervalSince(touchDate); let rem = Double(ttl) - elapsed; isHot = rem > 0; remaining = max(0, Int(rem.rounded())) } else { isHot = false; remaining = 0 }; return BotContextThermalState(tokens: tokens, isHot: isHot, remainingSec: remaining, effectiveTtlSec: ttl) }
@MainActor func contextColdReasonLabel(_ reason: String?, hub: HubStore) -> String? { guard let clean = reason?.trimmingCharacters(in: .whitespacesAndNewlines), !clean.isEmpty else { return nil }; switch clean { case "new_session", "implicit_cache_miss", "provider_ttl_expired", "cross_host_superseded", "harness_switched", "model_switched", "auto_rotated", "auto_compacted", "resume_failed_fallback", "pool_env_digest_changed", "proc_idle_reaped", "missing_runtime_session", "context_overflow_reset": return hub.t("ctxColdReason_\(clean)"); default: return clean.replacingOccurrences(of: "_", with: " ") } }
enum ChatDetailVisibility {
    static func showContextCache(uiMode: ResolvedUIMode) -> Bool {
        uiMode.chatFlag("contextCache")
    }

    static func showRotationDividerMetrics(uiMode: ResolvedUIMode) -> Bool {
        uiMode.chatFlag("contextCache")
    }

    static func showRotationDebugTelemetry(uiMode: ResolvedUIMode) -> Bool {
        uiMode.chatFlag("devChips")
    }

    static func showThinking(uiMode: ResolvedUIMode) -> Bool {
        uiMode.chatFlag("thinking")
    }
}
@MainActor func formatAssistantContextFooter(msg: ChatMessage, hub: HubStore) -> String? { let ctx = msg.contextTokens ?? 0; let hasRate = msg.cacheHitRate != nil; guard ctx > 0 || hasRate else { return nil }; let showDevChips = hub.resolvedUIMode.chatFlag("devChips"); var parts: [String] = []; if ctx > 0 { parts.append(hub.t("ctxMsgTokens", ["tokens": formatCompactTokens(ctx)])) }; if let rate = msg.cacheHitRate, rate.isFinite { let normalized = rate > 1.0 && rate <= 100.0 ? rate / 100.0 : rate; if normalized > 0.005 { parts.append(hub.t("ctxMsgCached", ["pct": formatHitRatePercent(rate)])) } else if showDevChips, let coldLabel = contextColdReasonLabel(msg.coldReason, hub: hub) { parts.append("\(hub.t("ctxMsgCold")) · \(coldLabel)") } else { parts.append(hub.t("ctxMsgCold")) } }; return parts.isEmpty ? nil : parts.joined(separator: " · ") }
struct ContextFillBarView: View {
    @Environment(\.palette) private var p; var state: ContextFillState; var height: CGFloat = 4; private var fillColor: Color { switch state.level { case .normal: return p.text2; case .warn: return p.busy; case .high: return p.danger } }
    var body: some View {
        GeometryReader { geo in
            let clamped = max(0.0, min(1.0, state.fillRatio)); let barWidth = clamped > 0 ? min(geo.size.width, max(height, geo.size.width * clamped)) : 0
            ZStack(alignment: .leading) {
                Capsule().fill(p.s2)
                Capsule().fill(fillColor).frame(width: barWidth)
            }
        }.frame(height: height).accessibilityLabel("\(state.pct)%")
    }
}
struct ContextFillBadgeView: View {
    private struct ThermalBadgeTaskKey: Equatable { let lastCacheTouchAt: String; let effectiveTtlSec: Int; let isHot: Bool; let showStats: Bool; let windowVisible: Bool }
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; @Environment(\.hubWindowVisible) private var windowVisible; var session: SessionRecord?; var botId: String? = nil; var sessionContextOverride: SessionContextConfig? = nil; var compactMode: Bool = false; var showThermalDot: Bool = true; @State private var now = Date(); private var fillState: ContextFillState? { computeContextFillState(session: session, fallbackWindowTokens: hub.effectiveContextWindowTokens(for: botId, override: sessionContextOverride)) }; private var showStats: Bool { ChatDetailVisibility.showContextCache(uiMode: hub.resolvedUIMode) }; private var thermalState: BotContextThermalState? { guard showStats else { return nil }; return computeBotContextThermalState(session: session, fallbackTtlSec: hub.effectiveFallbackTtlSec(for: botId, override: sessionContextOverride), now: now) }; private func colors(for level: ContextFillLevel) -> (fg: Color, bg: Color) { switch level { case .normal: return (p.text2, p.s1); case .warn: return (p.busy, p.busy.opacity(0.16)); case .high: return (p.pinkInk, p.pink) } }
    var body: some View {
        if let fill = fillState {
            let palette = colors(for: fill.level); let fullText = "\(formatCompactTokens(fill.usedTokens)) / \(formatCompactTokens(fill.windowTokens)) · \(fill.pct)%"
            let displayText = compactMode
                ? "\(formatCompactTokens(fill.usedTokens)) · \(fill.pct)%"
                : fullText
            let thermal = thermalState
            let tooltip: String = {
                guard let thermal else { return fullText }; let thermalLabel = hub.t(thermal.isHot ? "ctxThermalHot" : "ctxThermalCold")
                return "\(fullText) · \(thermalLabel)"
            }()
            HStack(spacing: 4) {
                if showThermalDot, let thermal { Circle().fill(thermal.isHot ? p.sageInk : p.mute.opacity(0.55)).frame(width: 6, height: 6) }
                Text(displayText).font(AppFont.font(.caption, weight: .semibold)).monospacedDigit().foregroundStyle(palette.fg).lineLimit(1)
            }.padding(.horizontal, compactMode ? 6 : 7).padding(.vertical, compactMode ? 1 : 2).background(palette.bg, in: Capsule()).fixedSize().help(tooltip).accessibilityLabel(tooltip)
            .task(id: ThermalBadgeTaskKey(lastCacheTouchAt: session?.lastCacheTouchAt ?? "", effectiveTtlSec: thermal?.effectiveTtlSec ?? 0, isHot: thermal?.isHot ?? false, showStats: showStats, windowVisible: windowVisible)) {
                guard windowVisible, let thermal, thermal.isHot else { return }; let wait = max(1, thermal.remainingSec + 1)
                try? await Task.sleep(for: .seconds(wait))
                if !Task.isCancelled { now = Date() }
            }
        }
    }
}
struct ContextThermalStatusRow: View {
    private struct ThermalRowTaskKey: Equatable { let lastCacheTouchAt: String; let effectiveTtlSec: Int; let isHot: Bool; let windowVisible: Bool }
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; @Environment(\.hubWindowVisible) private var windowVisible; var session: SessionRecord?; var botId: String? = nil; var sessionContextOverride: SessionContextConfig? = nil; @State private var now = Date(); private var thermalState: BotContextThermalState? { computeBotContextThermalState(session: session, fallbackTtlSec: hub.effectiveFallbackTtlSec(for: botId, override: sessionContextOverride), now: now) }
    var body: some View {
        if let st = thermalState {
            let thermalLabel = hub.t(st.isHot ? "ctxThermalHot" : "ctxThermalCold"); let ttlLabel = hub.t("ctxEffectiveTtl", ["ttl": formatContextDurationSec(st.effectiveTtlSec)])
            HStack(spacing: 6) {
                Circle().fill(st.isHot ? p.sageInk : p.mute.opacity(0.55)).frame(width: 6, height: 6)
                Text(thermalLabel).font(AppFont.font(.caption, weight: .medium)).foregroundStyle(st.isHot ? p.sageInk : p.mute)
                Text("·").font(AppFont.font(.caption)).foregroundStyle(p.mute)
                Text(ttlLabel).font(AppFont.font(.caption)).foregroundStyle(p.mute)
            }
            .task(id: ThermalRowTaskKey(lastCacheTouchAt: session?.lastCacheTouchAt ?? "", effectiveTtlSec: st.effectiveTtlSec, isHot: st.isHot, windowVisible: windowVisible)) {
                guard windowVisible, st.isHot else { return }; let wait = max(1, st.remainingSec + 1)
                try? await Task.sleep(for: .seconds(wait))
                if !Task.isCancelled { now = Date() }
            }
        }
    }
}
struct ContextRotationDivider: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; var msg: ChatMessage; var botId: String? = nil; var inSidebar: Bool = false; @State private var expanded = false; private var isAutoCompact: Bool { msg.rotation?.reason == "auto_compact" }; private var isManualRotate: Bool { msg.rotation?.reason == "manual" }; private var isHarnessSwitch: Bool { msg.rotation?.reason == "harness_switched" }; private var isModelSwitch: Bool { msg.rotation?.reason == "model_switched" }; private var isCrossHostHandoff: Bool { msg.rotation?.reason == "cross_host_superseded" }; private var isCompactHandoff: Bool { let r = msg.rotation?.reason.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""; return r == "checkpoint_session" || r == "pebble_compact" || r == "cold_turn_compact" }; private var showDividerMetrics: Bool { ChatDetailVisibility.showRotationDividerMetrics(uiMode: hub.resolvedUIMode) }; private var showDebugTelemetry: Bool { ChatDetailVisibility.showRotationDebugTelemetry(uiMode: hub.resolvedUIMode) }; private var savedBadgeTokens: Int? { guard showDividerMetrics, let rot = msg.rotation, rot.prevContextTokens > 0 else { return nil }; if isManualRotate { let diff = manualRotationSavedTokens(rot); return diff > 0 ? diff : nil }; let saved = rot.effectiveSavedTokens; return saved > 0 ? saved : nil }; private var pillSummary: String { guard let rot = msg.rotation else { let trimmed = msg.body.trimmingCharacters(in: .whitespacesAndNewlines); return trimmed.isEmpty ? hub.t("ctxRotationCleanStart") : trimmed }; let title: String = isAutoCompact ? hub.t("ctxRotationAutoCompact") : (isManualRotate ? hub.t("ctxRotationManual") : ((isCompactHandoff || isHarnessSwitch || isModelSwitch || isCrossHostHandoff) ? contextRotationReasonLabel(rot.reason, hub: hub) : hub.t("ctxRotationCleanStart"))); var parts: [String] = [title]; if isHarnessSwitch, let h = rot.harness?.trimmingCharacters(in: .whitespacesAndNewlines), !h.isEmpty { parts.append(h) } else if isModelSwitch, let m = rot.model?.trimmingCharacters(in: .whitespacesAndNewlines), !m.isEmpty { parts.append(m) }; if showDividerMetrics { if isManualRotate { if rot.prevContextTokens > 0 { parts.append(formatManualRotationTransition(rot)) } } else { let transition = formatRotationTransition(rot); if !transition.isEmpty && rot.prevContextTokens > 0 { parts.append(transition) } } }; return parts.joined(separator: " · ") }
    var body: some View {
        VStack(spacing: 8) {
            HStack(spacing: 8) {
                Rectangle().fill(p.s2).frame(minWidth: 10, maxWidth: .infinity).frame(height: 0.5).layoutPriority(0)
                Button {
                    guard msg.rotation != nil else { return }
                    withAnimation(.easeOut(duration: 0.18)) { expanded.toggle() }
                } label: {
                    HStack(spacing: 5) {
                        Image(systemName: (isAutoCompact || isCompactHandoff) ? "arrow.down.right.and.arrow.up.left" : "arrow.2.circlepath").font(AppFont.font(.caption, weight: .medium)).fixedSize()
                        Text(pillSummary).font(AppFont.font(.caption, weight: .medium)).monospacedDigit().lineLimit(1).minimumScaleFactor(0.85)
                        if let saved = savedBadgeTokens { Text(hub.t("ctxStatsSavedBadge", ["tokens": formatCompactTokens(saved)])).font(AppFont.font(.caption, weight: .semibold)).monospacedDigit().lineLimit(1).foregroundStyle(p.sageInk).padding(.horizontal, 5).padding(.vertical, 1).background(p.sage, in: Capsule()).fixedSize(horizontal: true, vertical: false) }
                        if msg.rotation != nil { Image(systemName: "chevron.down").font(AppFont.font(.caption, weight: .semibold)).rotationEffect(.degrees(expanded ? 180 : 0)).fixedSize() }
                    }.foregroundStyle(p.text2).padding(.horizontal, 10).padding(.vertical, 4).background(p.s1, in: Capsule()).hubCompactPillHitTarget()
                }.buttonStyle(PressStyle()).hubMacScrollSafeClick(msg.rotation != nil ? { withAnimation(.easeOut(duration: 0.18)) { expanded.toggle() } } : nil).disabled(msg.rotation == nil).layoutPriority(1)
                Rectangle().fill(p.s2).frame(minWidth: 10, maxWidth: .infinity).frame(height: 0.5).layoutPriority(0)
            }
            if expanded, let rot = msg.rotation { rotationDetailCard(rot).transition(.opacity) }
        }.padding(.vertical, 2).frame(maxWidth: .infinity)
    }
    @ViewBuilder private func rotationDetailCard(_ rot: ContextRotationRecord) -> some View {
        let compactEvent = rot.reason == "auto_compact"
        let manualEvent = rot.reason == "manual"
        VStack(alignment: .leading, spacing: 6) {
            detailRow(label: hub.t("ctxRotationDetailReason")) { Tag(text: contextRotationReasonLabel(rot.reason, hub: hub), bg: p.s1, fg: p.text2) }
            if rot.prevContextTokens > 0 || rot.effectiveNewTokens > 0 {
                detailRow(label: hub.t("ctxRotationDetailContext")) {
                    HStack(spacing: 6) {
                        Text(manualEvent ? formatManualRotationTransition(rot) : formatRotationTransition(rot)).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text)
                        let badgeTokens = manualEvent ? manualRotationSavedTokens(rot) : rot.effectiveSavedTokens
                        if badgeTokens > 0 { Tag(text: hub.t("ctxStatsSavedBadge", ["tokens": formatCompactTokens(badgeTokens)]), bg: p.sage, fg: p.sageInk) }
                    }
                }
            }
            if showDebugTelemetry && !compactEvent, rot.idleSec > 0 || rot.effectiveTtlSec > 0 {
                detailRow(label: hub.t("ctxRotationDetailIdleTtl")) {
                    Text("\(formatContextDurationSec(rot.idleSec)) / \(formatContextDurationSec(rot.effectiveTtlSec))").font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text2)
                }
            }
            if showDebugTelemetry && !compactEvent && !manualEvent && (rot.hitProb > 0 || rot.idleSec > 0 || rot.effectiveTtlSec > 0) { detailRow(label: hub.t("ctxRotationDetailHitProb")) { Text(formatHitRatePercent(rot.hitProb)).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text2) } }
            if showDebugTelemetry && !compactEvent && !manualEvent, rot.seedMessages > 0 || rot.seedChars > 0 { detailRow(label: hub.t("ctxRotationDetailSeed")) { Text(hub.t("ctxStatsSeedSummary", ["msgs": rot.seedMessages, "chars": formatCompactChars(rot.seedChars)])).font(AppFont.font(.caption)).foregroundStyle(p.text2) } }
            if showDebugTelemetry && !compactEvent && !manualEvent, rot.memorySnapshotChars > 0 { detailRow(label: hub.t("ctxRotationDetailMemory")) { Text(hub.t("ctxStatsMemSummary", ["chars": formatCompactChars(rot.memorySnapshotChars)])).font(AppFont.font(.caption)).foregroundStyle(p.text2) } }
            let modelText = [rot.harness, rot.provider, rot.model]
                .compactMap { $0?.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }.joined(separator: " / ")
            if !modelText.isEmpty { detailRow(label: hub.t("ctxRotationDetailModel")) { Text(modelText).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(p.text2).lineLimit(1).truncationMode(.middle) } }
        }.padding(12).frame(maxWidth: 440, alignment: .leading).background(p.card, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
    }
    @ViewBuilder private func detailRow<Content: View>(label: String, @ViewBuilder value: () -> Content) -> some View {
        HStack(alignment: .center, spacing: 10) {
            Text(label).font(AppFont.font(.caption)).foregroundStyle(p.mute)
            Spacer(minLength: 8)
            value()
        }
    }
}
