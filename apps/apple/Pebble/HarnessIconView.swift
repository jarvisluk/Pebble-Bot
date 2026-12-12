import SwiftUI

struct HarnessIconView: View {
    @Environment(\.palette) private var p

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
        if Self.knownIds.contains(key) {
            let asset = "HarnessIcon_\(key)"
            if Self.templateIds.contains(key) {
                Image(asset)
                    .renderingMode(.template)
                    .resizable()
                    .scaledToFit()
                    .foregroundStyle(p.text)
                    .frame(width: size, height: size)
                    .accessibilityHidden(true)
            } else {
                Image(asset)
                    .renderingMode(.original)
                    .resizable()
                    .scaledToFit()
                    .frame(width: size, height: size)
                    .clipShape(RoundedRectangle(cornerRadius: size * 0.22, style: .continuous))
                    .accessibilityHidden(true)
            }
        } else if !key.isEmpty {
            Text(String(key.prefix(1)).uppercased())
                .font(AppFont.font(.caption, weight: .semibold))
                .foregroundStyle(p.text2)
                .frame(width: size, height: size)
                .background(p.s1, in: RoundedRectangle(cornerRadius: size * 0.22, style: .continuous))
                .accessibilityHidden(true)
        }
    }
}
