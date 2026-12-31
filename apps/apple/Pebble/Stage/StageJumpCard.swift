import SwiftUI

struct StageJumpCard: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @ScaledMetric(relativeTo: .body) private var iconBoxSize: CGFloat = 30

    var ref: StageRef
    var inSidebar: Bool = false
    var onOpen: () -> Void

    private var kind: StageKind { ref.resolvedKind }

    private var titleText: String {
        let raw = (ref.title ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !raw.isEmpty { return raw }
        switch kind {
        case .files: return hub.t("stageFilesTab")
        case .desktop: return hub.t("stageDesktopTab")
        case .desktopGrid: return hub.t("stageAllScreens")
        case .task: return hub.t("stageTaskTab")
        case .ripple: return hub.t("stageRippleTab")
        case .terminal: return hub.t("stageTerminalTab")
        default:
            let base = StageStateOps.basename(of: ref.path)
            return base.isEmpty ? ref.kind : base
        }
    }

    private var subtitleText: String {
        let raw = (ref.subtitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !raw.isEmpty { return raw }
        if let path = ref.path, !path.isEmpty { return path }
        if let url = ref.url, !url.isEmpty { return url }
        if let uri = ref.resourceUri, !uri.isEmpty { return uri }
        if let rid = ref.rippleId, !rid.isEmpty { return rid }
        if let termId = ref.terminalId, !termId.isEmpty { return termId }
        if let tid = ref.taskId, !tid.isEmpty { return tid }
        if let target = ref.target, !target.isEmpty, target != "local" { return target }
        return hub.t("stageCardSubmitted")
    }

    var body: some View {
        let cardShape = RoundedRectangle(cornerRadius: ChatStreamMetrics.l3CornerRadius, style: .continuous)
        let box = min(iconBoxSize, 40)
        Button { onOpen() } label: {
            HStack(spacing: 10) {
                Image(systemName: StageStateOps.symbolName(for: kind, rawKind: ref.kind))
                    .font(AppFont.font(.secondary, weight: .medium))
                    .dynamicTypeSize(...DynamicTypeSize.xLarge)
                    .foregroundStyle(p.text2)
                    .frame(width: box, height: box)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    Text(titleText)
                        .font(AppFont.font(.secondary, weight: .semibold))
                        .foregroundStyle(p.text)
                        .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                        .truncationMode(.tail)
                    Text(subtitleText)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }
                Spacer(minLength: 8)
                HStack(spacing: 2) {
                    Text(hub.t("stageOpenAction"))
                        .font(AppFont.font(.caption, weight: .medium))
                        .lineLimit(1)
                        .minimumScaleFactor(0.85)
                    Image(systemName: "chevron.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .imageScale(.small)
                        .accessibilityHidden(true)
                }
                .fixedSize(horizontal: true, vertical: false)
                .foregroundStyle(p.mute)
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 9)
            .frame(maxWidth: inSidebar ? .infinity : ChatStreamMetrics.l3MaxWidth, minHeight: platformMinHitTarget, alignment: .leading)
            .background(ChatStreamMetrics.l3Fill(p), in: cardShape)
            .overlay(cardShape.stroke(ChatStreamMetrics.l3Border(p), lineWidth: 1))
            .contentShape(cardShape)
        }
        .buttonStyle(PressStyle())
    }
}
