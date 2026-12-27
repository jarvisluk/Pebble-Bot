import SwiftUI

struct SettingsIPv6WarningsSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    let warnings: [IPv6DirectWarning]
    let onCopied: (String) -> Void

    var body: some View {
        if !warnings.isEmpty {
            Section {
                ForEach(warnings) { w in
                    let isWarn = (w.severity ?? "warn") != "info"
                    let fix = (w.fixCommand ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                    VStack(alignment: .leading, spacing: 6) {
                        Tag(
                            text: hub.t(isWarn ? "meshIpv6SeverityWarn" : "meshIpv6SeverityInfo"),
                            bg: isWarn ? p.pink : p.sage,
                            fg: isWarn ? p.pinkInk : p.sageInk
                        )
                        Text(w.summary)
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(p.text)
                            .fixedSize(horizontal: false, vertical: true)
                        if let detail = w.detail, !detail.isEmpty {
                            Text(detail)
                                .font(AppFont.font(.caption))
                                .foregroundStyle(.secondary)
                                .fixedSize(horizontal: false, vertical: true)
                        }
                        if !fix.isEmpty {
                            Text(fix)
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(p.text2)
                                .textSelection(.enabled)
                                .fixedSize(horizontal: false, vertical: true)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .padding(.horizontal, 10)
                                .padding(.vertical, 8)
                                .background(p.s1, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                            HStack {
                                Spacer()
                                Button(hub.t("meshIpv6CopyFix")) {
                                    copyToClipboard(fix)
                                    onCopied(hub.t("meshIpv6FixCopied"))
                                }
                                .buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                            }
                        }
                    }
                    .padding(.vertical, 2)
                }
            } header: {
                Text(hub.t("meshIpv6HintsTitle"))
            } footer: {
                Text(hub.t("meshIpv6HintsSub"))
            }
        }
    }
}
