import SwiftUI

struct HarnessIconView: View {
    @Environment(\.palette) private var p
    @ScaledMetric(relativeTo: .subheadline) private var scaleRef: CGFloat = 16

    var id: String
    var size: CGFloat = 16

    private static let knownIds: Set<String> = [
        "agy", "claude", "codebuddy", "codex", "dsh",
        "grok", "opencode", "pi", "qoder", "trae",
    ]

    private static let templateIds: Set<String> = [
        "grok", "opencode", "pi",
    ]

    var body: some View {
        let key = id.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let scaled = min(size * (scaleRef / 16.0), size * 1.45)
        if Self.knownIds.contains(key) {
            let asset = "HarnessIcon_\(key)"
            if Self.templateIds.contains(key) {
                Image(asset)
                    .renderingMode(.template)
                    .resizable()
                    .scaledToFit()
                    .foregroundStyle(p.text)
                    .frame(width: scaled, height: scaled)
                    .accessibilityHidden(true)
            } else {
                Image(asset)
                    .renderingMode(.original)
                    .resizable()
                    .scaledToFit()
                    .frame(width: scaled, height: scaled)
                    .clipShape(RoundedRectangle(cornerRadius: scaled * 0.22, style: .continuous))
                    .accessibilityHidden(true)
            }
        } else if !key.isEmpty {
            Text(String(key.prefix(1)).uppercased())
                .font(AppFont.font(.caption, weight: .semibold))
                .dynamicTypeSize(...DynamicTypeSize.xLarge)
                .lineLimit(1)
                .minimumScaleFactor(0.5)
                .foregroundStyle(p.text2)
                .frame(width: scaled, height: scaled)
                .background(p.s1, in: RoundedRectangle(cornerRadius: scaled * 0.22, style: .continuous))
                .accessibilityHidden(true)
        }
    }
}
