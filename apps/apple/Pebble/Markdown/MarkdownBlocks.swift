import SwiftUI

struct DetailsBlockView<Content: View>: View {
    @Environment(\.palette) private var p
    var summary: String
    @State private var expanded: Bool
    @ViewBuilder var content: () -> Content

    init(summary: String, initiallyOpen: Bool, @ViewBuilder content: @escaping () -> Content) {
        self.summary = summary
        _expanded = State(initialValue: initiallyOpen)
        self.content = content
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Button {
                withAnimation(.easeOut(duration: 0.15)) { expanded.toggle() }
            } label: {
                HStack(spacing: 6) {
                    Image(systemName: expanded ? "chevron.down" : "chevron.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                        .accessibilityHidden(true)
                    Text(summary)
                        .font(AppFont.font(.body, weight: .semibold))
                        .foregroundStyle(p.text)
                    Spacer(minLength: 0)
                }
                .padding(.horizontal, 12)
                .padding(.vertical, 9)
                .frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .sensoryFeedback(.selection, trigger: expanded)
            .accessibilityHint(L.t(expanded ? "agentReplyCollapseHint" : "agentReplyExpandHint"))

            if expanded {
                Rectangle().fill(p.s2).frame(height: 0.5).padding(.bottom, 8)
                content()
                    .padding(.horizontal, 12)
                    .padding(.bottom, 9)
            }
        }
        .background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }
}

struct TableBlockView<Cell: View>: View {
    @Environment(\.palette) private var p
    var headers: [String]
    var aligns: [MarkdownText.TableAlign]
    var rows: [[String]]
    var inlineBuilder: (String, Bool) -> Cell

    var body: some View {
        let colCount = max(headers.count, aligns.count)
        ScrollView(.horizontal, showsIndicators: false) {
            Grid(alignment: .leading, horizontalSpacing: 0, verticalSpacing: 0) {
                GridRow {
                    ForEach(0..<colCount, id: \.self) { col in
                        let align = col < aligns.count ? aligns[col] : .left
                        inlineBuilder(col < headers.count ? headers[col] : "", true)
                            .multilineTextAlignment(align.swiftUI)
                            .frame(maxWidth: 240, alignment: align.frameAlign)
                            .padding(.horizontal, 10)
                            .padding(.vertical, 7)
                            .background(p.s1)
                            .overlay(alignment: .trailing) {
                                if col < colCount - 1 {
                                    Rectangle().fill(p.s2).frame(width: 0.5)
                                }
                            }
                    }
                }
                Rectangle().fill(p.s2).frame(height: 0.5)
                ForEach(Array(rows.enumerated()), id: \.offset) { rIdx, row in
                    GridRow {
                        ForEach(0..<colCount, id: \.self) { col in
                            let align = col < aligns.count ? aligns[col] : .left
                            inlineBuilder(col < row.count ? row[col] : "", false)
                                .multilineTextAlignment(align.swiftUI)
                                .frame(maxWidth: 240, alignment: align.frameAlign)
                                .padding(.horizontal, 10)
                                .padding(.vertical, 7)
                                .overlay(alignment: .trailing) {
                                    if col < colCount - 1 {
                                        Rectangle().fill(p.s2).frame(width: 0.5)
                                    }
                                }
                        }
                    }
                    if rIdx < rows.count - 1 {
                        Rectangle().fill(p.s2).frame(height: 0.5)
                    }
                }
            }
            .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).stroke(p.s2, lineWidth: 0.5))
            .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
        }
    }
}

struct MarkdownImageView: View {
    @Environment(\.palette) private var p
    var alt: String
    var urlString: String

    var body: some View {
        let lower = urlString.lowercased()
        if (lower.hasPrefix("http://") || lower.hasPrefix("https://")), let url = URL(string: urlString) {
            AsyncImage(url: url) { phase in
                switch phase {
                case let .success(image):
                    image
                        .resizable()
                        .scaledToFit()
                        .frame(maxHeight: 280)
                        .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                        .accessibilityLabel(alt.isEmpty ? L.t("mdImageFallback") : alt)
                case .failure:
                    fallbackChip(link: url)
                default:
                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .fill(p.s1)
                        .frame(width: 180, height: 110)
                        .overlay(ProgressView())
                }
            }
        } else {
            fallbackChip(link: nil)
        }
    }

    @ViewBuilder
    private func fallbackChip(link: URL?) -> some View {
        let label = alt.isEmpty ? L.t("mdImageFallback") : L.t("mdImageFallbackAlt", ["alt": alt])
        if let link {
            Link(destination: link) {
                Text(label)
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(p.accent)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 5)
                    .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                    .contentShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
            }
        } else {
            Text(label)
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.text2)
                .padding(.horizontal, 10)
                .padding(.vertical, 5)
                .background(p.s1, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
        }
    }
}

struct RunCodeBlockHandler: Equatable {
    let id: String
    let run: (String) -> Void

    static func == (lhs: RunCodeBlockHandler, rhs: RunCodeBlockHandler) -> Bool {
        lhs.id == rhs.id
    }

    func callAsFunction(_ code: String) {
        run(code)
    }
}

private struct RunCodeBlockActionKey: EnvironmentKey {
    static let defaultValue: RunCodeBlockHandler? = nil
}

extension EnvironmentValues {
    var runCodeBlock: RunCodeBlockHandler? {
        get { self[RunCodeBlockActionKey.self] }
        set { self[RunCodeBlockActionKey.self] = newValue }
    }
}

private let runnableShellLangs: Set<String> = [
    "bash", "sh", "zsh", "shell", "console", "fish", "powershell", "pwsh", "cmd",
]

func isRunnableShellLang(_ lang: String) -> Bool {
    let token = lang.trimmingCharacters(in: .whitespacesAndNewlines)
        .split(whereSeparator: { $0.isWhitespace })
        .first
        .map { String($0).lowercased() } ?? ""
    return runnableShellLangs.contains(token)
}

struct CodeCard: View {
    @Environment(\.palette) private var p
    @Environment(\.runCodeBlock) private var runCodeBlock
    var lang: String
    var code: String
    @State private var copied = false
    @State private var copyFeedbackSeq = 0
    @State private var runFeedbackSeq = 0

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 4) {
                Text(lang.isEmpty ? "code" : lang).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                Spacer()
                if let runCodeBlock, isRunnableShellLang(lang) {
                    Button {
                        runFeedbackSeq += 1
                        runCodeBlock(code)
                    } label: {
                        Text(L.t("terminalRun"))
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.text2)
                            .padding(.horizontal, 8)
                            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .padding(.vertical, platformIsTouch ? -8 : -4)
                    .sensoryFeedback(.impact(flexibility: .soft), trigger: runFeedbackSeq)
                }
                Button {
                    copyToClipboard(code)
                    copyFeedbackSeq += 1
                    copied = true
                    DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) { copied = false }
                } label: {
                    Text(copied ? L.t("copied") : L.t("copy"))
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.text2)
                        .padding(.horizontal, 8)
                        .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .padding(.vertical, platformIsTouch ? -8 : -4)
                .sensoryFeedback(.success, trigger: copyFeedbackSeq)
            }
            .padding(.horizontal, 12)
            .padding(.top, 8)
            ScrollView(.horizontal, showsIndicators: false) {
                Text(code)
                    .font(AppFont.font(.secondary, design: .monospaced))
                    .foregroundStyle(p.text)
                    .padding(12)
            }
        }
        .background(p.s2.opacity(p.dark ? 0.6 : 0.7), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }
}
