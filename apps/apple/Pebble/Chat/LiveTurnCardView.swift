import SwiftUI

/// 主聊天与 Stage 侧聊天共用的「进行中一轮」折叠卡片：
/// 折叠形态对齐 AgentReplyBubble（胶囊 + 工具调用数 + 时长 + chevron），
/// 展开后按时间顺序展示工具步骤与实时流式文本。
struct LiveTurnCardView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var botId: String
    var avatarSeed: String? = nil
    var avatarColor: String? = nil
    var subBot: Bool = false
    var inSidebar: Bool = false

    @State private var expanded = false
    @State private var userCollapsed = false

    private var live: LiveTurn? { hub.liveTurns[botId] }

    private var statusText: String {
        guard let live else { return hub.t("processing") }
        if let last = live.lastTool, !last.isEmpty {
            return hub.t("callingTool", ["tool": last])
        }
        return hub.t("processing")
    }

    private var metaText: String {
        guard let live else { return "" }
        var parts: [String] = []
        let toolCalls = live.toolCount ?? countToolCalls(live.tools)
        if toolCalls > 0 {
            parts.append(hub.t("msgToolCalls", ["count": "\(toolCalls)"]))
        }
        if let started = parseISO(live.startedAt) {
            let elapsed = Date().timeIntervalSince(started) * 1000
            if elapsed >= 1000 {
                parts.append(formatDurationMs(elapsed))
            }
        }
        return parts.joined(separator: " · ")
    }

    private var showExpanded: Bool {
        expanded && !userCollapsed
    }

    var body: some View {
        if let live {
            let surface = inSidebar ? p.s2 : p.s1
            let steps = live.sortedSteps
            let liveText = (live.text ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            VStack(alignment: .leading, spacing: 6) {
                Button {
                    withAnimation(.easeOut(duration: 0.18)) {
                        expanded.toggle()
                        userCollapsed = false
                    }
                } label: {
                    HStack(spacing: 5) {
                        BotAvatar(id: avatarSeed ?? botId, size: 18, color: avatarColor, busy: true, subBot: subBot)
                            .fixedSize()
                        ProgressView()
                            .controlSize(.mini)
                            .fixedSize()
                        Text(statusText)
                            .font(.system(size: AppFont.caption, weight: .medium))
                            .foregroundStyle(p.busy)
                            .lineLimit(1)
                        if !metaText.isEmpty {
                            Text("·")
                                .font(.system(size: AppFont.caption))
                                .foregroundStyle(p.mute)
                                .fixedSize()
                            Text(metaText)
                                .font(.system(size: AppFont.caption))
                                .monospacedDigit()
                                .foregroundStyle(p.mute)
                                .lineLimit(1)
                                .truncationMode(.tail)
                        }
                        Image(systemName: "chevron.right")
                            .font(.system(size: AppFont.caption, weight: .semibold))
                            .foregroundStyle(p.mute)
                            .rotationEffect(.degrees(showExpanded ? 90 : 0))
                            .fixedSize()
                    }
                    .padding(.horizontal, 10)
                    .padding(.vertical, 5)
                    .background(surface, in: Capsule())
                    .contentShape(Capsule())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("\(statusText)\(metaText.isEmpty ? "" : ", \(metaText)")")
                .accessibilityIdentifier("chat.liveTurn.card")

                if showExpanded {
                    VStack(alignment: .leading, spacing: 6) {
                        ForEach(steps) { step in
                            HStack(alignment: .firstTextBaseline, spacing: 8) {
                                Text("\(hub.t("taskEvent_tool_use")): \(step.tool ?? "")")
                                    .font(.system(size: AppFont.caption))
                                    .foregroundStyle(p.text2)
                                    .frame(maxWidth: .infinity, alignment: .leading)
                                if let ts = step.createdAt, !ts.isEmpty {
                                    Text(formatShortTime(ts))
                                        .font(.system(size: AppFont.caption, design: .monospaced))
                                        .foregroundStyle(p.mute)
                                }
                            }
                        }
                        if !liveText.isEmpty {
                            MarkdownText(text: liveText)
                        }
                    }
                    .padding(.horizontal, 13)
                    .padding(.vertical, 9)
                    .background(surface, in: RoundedRectangle(cornerRadius: 20, style: .continuous))
                    .transition(.opacity)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            // 活动指示更新（时长计时）每秒驱动一次重绘
            .task(id: live.turnId) {
                while !Task.isCancelled {
                    try? await Task.sleep(for: .seconds(1))
                    if hub.liveTurns[botId] == nil { break }
                }
            }
        }
    }
}
