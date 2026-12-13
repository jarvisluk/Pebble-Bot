import SwiftUI

struct StageJumpCard: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize
    @ScaledMetric(relativeTo: .body) private var iconBoxSize: CGFloat = 32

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
        Button {
            onOpen()
        } label: {
            HStack(spacing: 10) {
                let box = min(iconBoxSize, 44)
                Image(systemName: StageStateOps.symbolName(for: kind, rawKind: ref.kind))
                    .font(AppFont.font(.body, weight: .medium))
                    .dynamicTypeSize(...DynamicTypeSize.xLarge)
                    .foregroundStyle(p.text)
                    .frame(width: box, height: box)
                    .background(inSidebar ? p.card : p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: 1) {
                    Text(titleText)
                        .font(AppFont.font(.body, weight: .semibold))
                        .foregroundStyle(p.text)
                        .lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1)
                    Text(subtitleText)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                        .truncationMode(.middle)
                }

                Spacer(minLength: 8)

                HStack(spacing: 3) {
                    Text(hub.t("stageOpenAction"))
                        .font(AppFont.font(.caption, weight: .semibold))
                        .lineLimit(1)
                    Image(systemName: "chevron.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .imageScale(.small)
                        .accessibilityHidden(true)
                }
                .fixedSize(horizontal: true, vertical: false)
                .foregroundStyle(p.text2)
            }
            .padding(.horizontal, 12)
            .padding(.vertical, 10)
            .frame(maxWidth: 360, alignment: .leading)
            .background(inSidebar ? p.s1 : p.card, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
            .contentShape(RoundedRectangle(cornerRadius: 16, style: .continuous))
        }
        .buttonStyle(PressStyle())
    }
}
