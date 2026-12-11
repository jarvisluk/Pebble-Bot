import SwiftUI

/// 输入栏上下文占用圆环：18pt 圆环 + 桌面悬停提示 + 原生锚定 popover 展示占用与缓存详情。
struct ContextRingButton: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubWindowVisible) private var windowVisible
    var fill: ContextFillState
    var session: SessionRecord?
    var botId: String
    var inSidebar: Bool = false

    @State private var showPopover = false
    @State private var now = Date()

    private var ringColor: Color {
        switch fill.level {
        case .normal: return p.text2
        case .warn: return p.busy
        case .high: return p.danger
        }
    }

    private var showStats: Bool {
        hub.showContextStatsInChat(for: botId)
    }

    private var thermal: BotContextThermalState? {
        guard showStats else { return nil }
        return computeBotContextThermalState(
            session: session,
            fallbackTtlSec: hub.effectiveFallbackTtlSec(for: botId),
            now: now
        )
    }

    private var summaryTitle: String {
        let used = formatCompactTokens(fill.usedTokens)
        let window = formatCompactTokens(fill.windowTokens)
        let pct = "\(fill.pct)"
        if let thermal {
            if thermal.isHot {
                return hub.t("ctxFillThermalHotTitle", [
                    "used": used, "window": window, "pct": pct,
                    "rem": formatContextDurationSec(thermal.remainingSec),
                    "ttl": formatContextDurationSec(thermal.effectiveTtlSec),
                ])
            }
            return hub.t("ctxFillThermalColdTitle", [
                "used": used, "window": window, "pct": pct,
                "ttl": formatContextDurationSec(thermal.effectiveTtlSec),
            ])
        }
        return hub.t("ctxFillTitle", ["used": used, "window": window, "pct": pct])
    }

    private var thermalRefreshKey: String {
        "\(fill.usedTokens)|\(session?.lastCacheTouchAt ?? "")|\(thermal?.isHot ?? false)|\(thermal?.remainingSec ?? 0)|\(showStats)|\(windowVisible)"
    }

    var body: some View {
        let ratio = fill.fillRatio > 0 ? max(fill.fillRatio, 0.04) : 0
        let title = summaryTitle
        Button {
            now = Date()
            showPopover = true
        } label: {
            ZStack {
                Circle()
                    .stroke(p.s2, lineWidth: 2)
                Circle()
                    .trim(from: 0, to: ratio)
                    .stroke(ringColor, style: StrokeStyle(lineWidth: 2, lineCap: .round))
                    .rotationEffect(.degrees(-90))
            }
            .frame(width: 18, height: 18)
            .frame(width: composerInlineActionSize, height: composerInlineActionSize)
            .contentShape(Circle())
        }
        .composerInlineIconButton(onCard: inSidebar)
        .fixedSize()
        .help(title)
        .accessibilityLabel(hub.t("ctxUsageLabel"))
        .accessibilityValue(title)
        .accessibilityIdentifier("chat.composer.contextRing")
        .popover(isPresented: $showPopover, arrowEdge: .bottom) {
            ContextFillPopoverContent(
                fill: fill,
                session: session,
                botId: botId,
                title: title,
                showStats: showStats
            )
            .environment(\.palette, p)
            .environment(\.colorScheme, p.dark ? .dark : .light)
            .presentationCompactAdaptation(.popover)
        }
        .task(id: thermalRefreshKey) {
            guard windowVisible, let thermal, thermal.isHot else { return }
            let wait = max(1, thermal.remainingSec + 1)
            try? await Task.sleep(for: .seconds(wait))
            if !Task.isCancelled {
                now = Date()
            }
        }
    }
}

private struct ContextFillPopoverContent: View {
    @Environment(\.palette) private var p
    var fill: ContextFillState
    var session: SessionRecord?
    var botId: String
    var title: String
    var showStats: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Text(title)
                .font(.system(size: AppFont.secondary, weight: .medium))
                .foregroundStyle(p.text)
                .monospacedDigit()
                .fixedSize(horizontal: false, vertical: true)
            ContextFillBarView(state: fill, height: 6)
            if showStats {
                ContextThermalStatusRow(session: session, botId: botId)
            }
        }
        .padding(14)
        .frame(width: 280, alignment: .leading)
    }
}
