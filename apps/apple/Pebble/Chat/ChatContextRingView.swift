import SwiftUI
struct ContextRingButton: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; @Environment(\.hubWindowVisible) private var windowVisible; @Environment(\.hubCompact) private var compact; @ScaledMetric(relativeTo: .subheadline) private var ringDiameter: CGFloat = 18; var fill: ContextFillState; var session: SessionRecord?; var botId: String; var inSidebar: Bool = false; var isBusyOverride: Bool? = nil; var onCustomCompact: (() async throws -> Void)? = nil; var allowRotate: Bool = true; @State private var showPopover = false; @State private var now = Date(); private var ringColor: Color { switch fill.level { case .normal: return p.text2; case .warn: return p.busyInk; case .high: return p.danger } }; private var showStats: Bool { hub.resolvedUIMode.chatFlag("contextCache") }; private var hasCacheTouch: Bool { !(session?.lastCacheTouchAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }; private var thermal: BotContextThermalState? { guard showStats, hasCacheTouch else { return nil }; return computeBotContextThermalState(session: session, fallbackTtlSec: hub.effectiveFallbackTtlSec(for: botId), now: now) }
    private var summaryTitle: String { let used = formatCompactTokens(fill.usedTokens); let window = formatCompactTokens(fill.windowTokens); let pct = "\(fill.pct)"; if let thermal { if thermal.isHot { return hub.t("ctxFillThermalHotTitle", ["used": used, "window": window, "pct": pct, "rem": formatContextDurationSec(thermal.remainingSec), "ttl": formatContextDurationSec(thermal.effectiveTtlSec)]) }; return hub.t("ctxFillThermalColdTitle", ["used": used, "window": window, "pct": pct, "ttl": formatContextDurationSec(thermal.effectiveTtlSec)]) }; return hub.t("ctxFillTitle", ["used": used, "window": window, "pct": pct]) }; private var thermalRefreshKey: String { "\(fill.usedTokens)|\(session?.lastCacheTouchAt ?? "")|\(thermal?.isHot ?? false)|\(thermal?.remainingSec ?? 0)|\(showStats)|\(windowVisible)" }
    var body: some View {
        let ratio = fill.fillRatio > 0 ? max(fill.fillRatio, 0.04) : 0; let title = summaryTitle; let ringSide = min(ringDiameter, 26)
        Button {
            now = Date()
            showPopover = true
        } label: {
            ZStack {
                Circle().stroke(p.s2, lineWidth: 2)
                Circle().trim(from: 0, to: ratio).stroke(ringColor, style: StrokeStyle(lineWidth: 2, lineCap: .round)).rotationEffect(.degrees(-90))
            }.frame(width: ringSide, height: ringSide).hubTouchTarget()
        }.composerInlineIconButton(onCard: inSidebar).fixedSize().help(title).accessibilityLabel(hub.t("ctxUsageLabel")).accessibilityValue(title).accessibilityHint(hub.t("ctxCurrentContext")).accessibilityIdentifier("chat.composer.contextRing")
        .popover(isPresented: $showPopover, arrowEdge: .bottom) {
            ContextFillPopoverContent(fill: fill, session: session, botId: botId, title: title, showStats: showStats, isBusyOverride: isBusyOverride, onCustomCompact: onCustomCompact, allowRotate: allowRotate, showPopover: $showPopover).environment(\.palette, p)
            .environment(\.colorScheme, p.dark ? .dark : .light).presentationCompactAdaptation(.popover)
        }
        .task(id: thermalRefreshKey) {
            guard windowVisible, let thermal, thermal.isHot else { return }; let wait = max(1, thermal.remainingSec + 1)
            try? await Task.sleep(for: .seconds(wait))
            if !Task.isCancelled { now = Date() }
        }
    }
}
private struct ContextFillPopoverContent: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; var fill: ContextFillState; var session: SessionRecord?; var botId: String; var title: String; var showStats: Bool; var isBusyOverride: Bool? = nil; var onCustomCompact: (() async throws -> Void)? = nil; var allowRotate: Bool = true; @Binding var showPopover: Bool
    @State private var isRotating = false
    var body: some View {
        let bot = hub.bot(for: botId)
        let isCompacting = isBusyOverride == nil && bot?.isCompacting == true
        let isBusy = isBusyOverride ?? (bot?.isBusy == true)
        let compactDisabled = fill.usedTokens <= 0 || isBusy || isCompacting || isRotating
        let rotateDisabled = fill.usedTokens <= 0 || isBusy || isCompacting || isRotating
        VStack(alignment: .leading, spacing: 10) {
            Text(title).font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(p.text).monospacedDigit().fixedSize(horizontal: false, vertical: true)
            ContextFillBarView(state: fill, height: 6)
            if showStats, !(session?.lastCacheTouchAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { ContextThermalStatusRow(session: session, botId: botId) }
            Divider()
            VStack(spacing: 6) {
                Button {
                    showPopover = false
                    let targetBotId = botId
                    let customCompact = onCustomCompact
                    Task {
                        do {
                            if let customCompact {
                                try await customCompact()
                            } else {
                                _ = try await hub.sendMessage(targetBotId, "/compact")
                            }
                        } catch {
                            hub.showToast(errText(error, hub.t("sendFailed")))
                        }
                    }
                } label: {
                    Label(hub.t(isCompacting ? "ctxCompactingStatus" : "ctxCompactNow"), systemImage: "arrow.down.right.and.arrow.up.left")
                        .frame(maxWidth: .infinity)
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(compactDisabled)
                .help(hub.t("ctxCompactNowHint"))
                .accessibilityIdentifier("chat.composer.contextRing.compactNow")

                if allowRotate {
                    Button {
                        guard !isRotating else { return }
                        isRotating = true
                        let targetBotId = botId
                        Task {
                            defer { isRotating = false }
                            do {
                                try await hub.rotateBot(targetBotId)
                                showPopover = false
                            } catch {
                                hub.showToast(errText(error, hub.t("ctxRotateFailed")))
                            }
                        }
                    } label: {
                        Label(hub.t(isRotating ? "ctxRotatingStatus" : "ctxRotateNow"), systemImage: "arrow.triangle.2.circlepath")
                            .frame(maxWidth: .infinity)
                    }
                    .buttonStyle(.bordered)
                    .tint(p.text2)
                    .controlSize(platformControlSize)
                    .disabled(rotateDisabled)
                    .help(hub.t("ctxRotateNowHint"))
                    .accessibilityIdentifier("chat.composer.contextRing.rotateNow")
                }
            }
        }.padding(14).frame(minWidth: 240, idealWidth: 280, maxWidth: 320, alignment: .leading)
    }
}
