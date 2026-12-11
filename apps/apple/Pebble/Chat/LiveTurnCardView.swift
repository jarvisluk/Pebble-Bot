import SwiftUI

/// 主聊天与 Stage 侧聊天共用的「进行中一轮」折叠卡片：
/// 折叠形态对齐 AgentReplyBubble（胶囊 + 当前工具/进度 + 工具调用数 + 实时时长 + chevron），
/// 展开后按时间顺序展示工具步骤与实时流式文本，并在结束后平滑迁移展开态到最终 AgentReplyBubble。
struct LiveTurnCardView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubWindowVisible) private var windowVisible

    var botId: String
    var avatarIndex: Int = -1
    var avatar: String? = nil
    var avatarColor: String? = nil
    var inSidebar: Bool = false

    @State private var tick = Date()

    private var live: LiveTurn? { hub.liveTurns[botId] }

    private var activeTool: String {
        let fromLive = (live?.lastTool ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !fromLive.isEmpty { return fromLive }
        return (hub.tools[botId] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    private var statusText: String {
        if !activeTool.isEmpty {
            return hub.t("callingTool", ["tool": activeTool])
        }
        return hub.t("processing")
    }

    private var metaText: String {
        guard let live else { return "" }
        var parts: [String] = []
        let toolCalls = live.toolCount ?? max(countToolCalls(live.tools), live.steps?.count ?? 0)
        if toolCalls > 0 {
            parts.append(hub.t("msgToolCalls", ["count": "\(toolCalls)"]))
        }
        if let started = live.startedDate {
            let elapsed = max(0, tick.timeIntervalSince(started) * 1000)
            if elapsed >= 1000 {
                parts.append(formatDurationMs(elapsed))
            }
        }
        return parts.joined(separator: " · ")
    }

    private func isExpanded(for live: LiveTurn) -> Bool {
        let key = live.turnId.isEmpty ? "bot:\(botId)" : live.turnId
        return hub.expandedLiveTurnIds.contains(key)
    }

    private func toggleExpanded(for live: LiveTurn) {
        let key = live.turnId.isEmpty ? "bot:\(botId)" : live.turnId
        if hub.expandedLiveTurnIds.contains(key) {
            hub.expandedLiveTurnIds.remove(key)
        } else {
            hub.expandedLiveTurnIds.insert(key)
        }
    }

    var body: some View {
        let surface = inSidebar ? p.s2 : p.s1
        let radius: CGFloat = inSidebar ? 16 : 20

        if let live {
            let expanded = isExpanded(for: live)
            let steps = live.sortedSteps
            let liveText = (live.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            let meta = metaText

            HStack(alignment: .top, spacing: 0) {
                VStack(alignment: .leading, spacing: 6) {
                    Button {
                        withAnimation(.easeOut(duration: 0.18)) {
                            toggleExpanded(for: live)
                        }
                    } label: {
                        HStack(spacing: 5) {
                            Image(systemName: "chevron.right")
                                .font(.system(size: AppFont.caption, weight: .semibold))
                                .foregroundStyle(p.mute)
                                .rotationEffect(.degrees(expanded ? 90 : 0))
                                .fixedSize()
                            BotAvatar(id: botId, size: 18, index: avatarIndex, avatar: avatar, color: avatarColor, busy: true)
                                .fixedSize()
                            ProgressView()
                                .controlSize(.mini)
                                .fixedSize()
                            Text(statusText)
                                .font(.system(size: AppFont.caption, weight: .medium))
                                .foregroundStyle(p.busy)
                                .lineLimit(1)
                            if !meta.isEmpty {
                                Text("·")
                                    .font(.system(size: AppFont.caption))
                                    .foregroundStyle(p.mute)
                                    .fixedSize()
                                Text(meta)
                                    .font(.system(size: AppFont.caption))
                                    .monospacedDigit()
                                    .foregroundStyle(p.mute)
                                    .lineLimit(1)
                                    .truncationMode(.tail)
                            }
                        }
                        .padding(.horizontal, 10)
                        .padding(.vertical, 5)
                        .background(surface, in: Capsule())
                        .contentShape(Capsule())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("\(statusText)\(meta.isEmpty ? "" : ", \(meta)")")
                    .accessibilityHint(hub.t(expanded ? "agentReplyCollapseHint" : "agentReplyExpandHint"))
                    .accessibilityIdentifier("chat.liveTurn.card")

                    if expanded {
                        let toolChips = (live.tools ?? []).filter { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
                        VStack(alignment: .leading, spacing: 8) {
                            if !steps.isEmpty {
                                VStack(alignment: .leading, spacing: 4) {
                                    ForEach(steps) { step in
                                        HStack(alignment: .firstTextBaseline, spacing: 8) {
                                            Text("\(hub.t("taskEvent_tool_use")): \(step.tool ?? "")")
                                                .font(.system(size: AppFont.caption, design: .monospaced))
                                                .foregroundStyle(p.text2)
                                                .frame(maxWidth: .infinity, alignment: .leading)
                                            if let ts = step.createdDate {
                                                Text(formatShortTime(ts))
                                                    .font(.system(size: AppFont.caption, design: .monospaced))
                                                    .foregroundStyle(p.mute)
                                            }
                                        }
                                    }
                                }
                            } else if !toolChips.isEmpty {
                                FlowLayout(spacing: 6) {
                                    ForEach(Array(toolChips.enumerated()), id: \.offset) { _, tool in
                                        Text(tool)
                                            .font(.system(size: AppFont.caption, design: .monospaced))
                                            .foregroundStyle(p.text2)
                                            .padding(.horizontal, 8)
                                            .padding(.vertical, 3)
                                            .background(inSidebar ? p.s1 : p.card, in: Capsule())
                                    }
                                }
                            }
                            if !liveText.isEmpty {
                                MarkdownText(text: liveText)
                            } else if steps.isEmpty && toolChips.isEmpty {
                                Text(hub.t("thinking"))
                                    .font(.system(size: AppFont.caption))
                                    .foregroundStyle(p.mute)
                            }
                        }
                        .padding(.horizontal, 13)
                        .padding(.vertical, 9)
                        .background(surface, in: RoundedRectangle(cornerRadius: radius, style: .continuous))
                        .transition(.opacity)
                    }
                }
                .layoutPriority(1)
                Spacer(minLength: inSidebar ? 8 : 36)
            }
            .task(id: "\(live.turnId)|\(live.startedAt ?? 0)|\(windowVisible)") {
                guard windowVisible, live.startedAt != nil else { return }
                tick = Date()
                while !Task.isCancelled {
                    try? await Task.sleep(for: .seconds(1))
                    if Task.isCancelled || hub.liveTurns[botId] == nil { break }
                    tick = Date()
                }
            }
        } else {
            // 兜底：bot.isBusy 但 liveTurn 尚未到达（或旧版服务端 / 非用户直发轮次）仍显示进行中胶囊，避免空白。
            HStack(spacing: 6) {
                BotAvatar(id: botId, size: 18, index: avatarIndex, avatar: avatar, color: avatarColor, busy: true)
                    .fixedSize()
                ProgressView()
                    .controlSize(.mini)
                    .fixedSize()
                Text(statusText)
                    .font(.system(size: AppFont.caption, weight: .medium))
                    .foregroundStyle(p.busy)
                    .lineLimit(1)
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 5)
            .background(surface, in: Capsule())
            .accessibilityIdentifier("chat.liveTurn.card")
        }
    }
}
