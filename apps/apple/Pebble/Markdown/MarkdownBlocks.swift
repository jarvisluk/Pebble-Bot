import SwiftUI
struct DetailsBlockView<Content: View>: View {
    @Environment(\.palette) private var p; var summary: String; @State private var expanded: Bool; @ViewBuilder var content: () -> Content
    init(summary: String, initiallyOpen: Bool, @ViewBuilder content: @escaping () -> Content) { self.summary = summary; _expanded = State(initialValue: initiallyOpen); self.content = content }
    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            Button {
                withAnimation(.easeOut(duration: 0.15)) { expanded.toggle() }
            } label: {
                HStack(spacing: 6) {
                    Image(systemName: expanded ? "chevron.down" : "chevron.right").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.mute).accessibilityHidden(true)
                    Text(summary).font(AppFont.font(.body, weight: .semibold)).foregroundStyle(p.text)
                    Spacer(minLength: 0)
                }.padding(.horizontal, 12).padding(.vertical, 9).frame(maxWidth: .infinity, minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .hubMacScrollSafeClick({ withAnimation(.easeOut(duration: 0.15)) { expanded.toggle() } })
            .sensoryFeedback(.selection, trigger: expanded).accessibilityHint(L.t(expanded ? "agentReplyCollapseHint" : "agentReplyExpandHint"))
            if expanded { Rectangle().fill(p.s2).frame(height: 0.5).padding(.bottom, 8); content().padding(.horizontal, 12).padding(.bottom, 9) }
        }.background(p.s1, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
        .environment(\.bubbleBodyPlainClickAction, nil)
    }
}
struct TableBlockView<Cell: View>: View {
    @Environment(\.palette) private var p
    var headers: [String]
    var aligns: [MarkdownText.TableAlign]
    var rows: [[String]]
    var inlineBuilder: (String, Bool, Bool) -> Cell
    private let accessibleTableSummary: String
    private let hasInteractiveLinks: Bool
    private let colCount: Int

    init(
        headers: [String],
        aligns: [MarkdownText.TableAlign],
        rows: [[String]],
        inlineBuilder: @escaping (String, Bool, Bool) -> Cell
    ) {
        self.headers = headers
        self.aligns = aligns
        self.rows = rows
        self.inlineBuilder = inlineBuilder
        self.colCount = max(headers.count, aligns.count)
        self.accessibleTableSummary = Self.buildAccessibleTableSummary(headers: headers, rows: rows)
        self.hasInteractiveLinks = headers.contains(where: markdownContainsInteractiveLink)
            || rows.contains { $0.contains(where: markdownContainsInteractiveLink) }
    }

    private static func buildAccessibleTableSummary(headers: [String], rows: [[String]]) -> String {
        var totalBytes = 0
        if !headers.isEmpty {
            for cell in headers { totalBytes += cell.utf8.count + 2 }
        }
        for row in rows {
            for cell in row { totalBytes += cell.utf8.count + 2 }
            totalBytes += 1
        }
        var out = ""
        out.reserveCapacity(totalBytes)
        var needNewline = false
        if !headers.isEmpty {
            for (i, cell) in headers.enumerated() {
                if i > 0 { out.append(", ") }
                out.append(cell)
            }
            needNewline = true
        }
        for row in rows {
            if needNewline { out.append("\n") }
            for (i, cell) in row.enumerated() {
                if i > 0 { out.append(", ") }
                out.append(cell)
            }
            needNewline = true
        }
        return out
    }

    var body: some View {
        let useScrollBridge = !hasInteractiveLinks
        ScrollView(.horizontal, showsIndicators: false) {
            Grid(alignment: .leading, horizontalSpacing: 0, verticalSpacing: 0) {
                GridRow {
                    ForEach(0..<colCount, id: \.self) { col in
                        let align = col < aligns.count ? aligns[col] : .left
                        inlineBuilder(col < headers.count ? headers[col] : "", true, true).multilineTextAlignment(align.swiftUI).frame(maxWidth: 240, alignment: align.frameAlign).padding(.horizontal, 10).padding(.vertical, 7).background(p.s1)
                            .overlay(alignment: .trailing) {
                                if col < colCount - 1 { Rectangle().fill(p.s2).frame(width: 0.5) }
                            }
                    }
                }
                Rectangle().fill(p.s2).frame(height: 0.5)
                ForEach(rows.indices, id: \.self) { rIdx in
                    let row = rows[rIdx]
                    let rowStable = rIdx < rows.count - 1
                    GridRow {
                        ForEach(0..<colCount, id: \.self) { col in
                            let align = col < aligns.count ? aligns[col] : .left
                            inlineBuilder(col < row.count ? row[col] : "", false, rowStable).multilineTextAlignment(align.swiftUI).frame(maxWidth: 240, alignment: align.frameAlign).padding(.horizontal, 10).padding(.vertical, 7)
                                .overlay(alignment: .trailing) {
                                    if col < colCount - 1 { Rectangle().fill(p.s2).frame(width: 0.5) }
                                }
                        }
                    }
                    if rIdx < rows.count - 1 { Rectangle().fill(p.s2).frame(height: 0.5) }
                }
            }
            .hubCollapsibleWidgetTap(inScrollView: useScrollBridge)
            .overlay(RoundedRectangle(cornerRadius: 12, style: .continuous).stroke(p.s2, lineWidth: 0.5)).clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
        }.fixedSize(horizontal: false, vertical: true)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibleTableSummary)
    }
}
struct MarkdownImageView: View {
    @Environment(\.palette) private var p
    @Environment(\.markdownImagePreviewHandler) private var onPreviewImage
    var alt: String
    var urlString: String
    private var isMediaPath: Bool {
        let trimmed = urlString.trimmingCharacters(in: .whitespacesAndNewlines)
        return trimmed.hasPrefix("/api/media/") && !trimmed.contains("..")
    }
    var body: some View {
        let cleanURL = urlString.trimmingCharacters(in: .whitespacesAndNewlines)
        let accessLabel = alt.isEmpty ? L.t("imageAltFallback") : alt
        if isMediaPath {
            let thumbPath = "\(cleanURL)\(cleanURL.contains("?") ? "&" : "?")thumb=640"
            if let onPreviewImage {
                Button { onPreviewImage(cleanURL, alt) } label: {
                    AuthMediaImage(path: thumbPath, placeholderHeight: 140, contentMode: .fit)
                        .frame(maxWidth: 420, maxHeight: 280)
                        .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                }
                .buttonStyle(PressStyle())
                .accessibilityLabel(accessLabel)
                .help(L.t("imgPreviewTitle"))
            } else {
                AuthMediaImage(path: thumbPath, placeholderHeight: 140, contentMode: .fit)
                    .frame(maxWidth: 420, maxHeight: 280)
                    .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                    .accessibilityLabel(accessLabel)
            }
        } else if markdownHasHTTPPrefix(cleanURL), let url = URL(string: cleanURL) {
            AsyncImage(url: url) { phase in
                switch phase {
                case let .success(image):
                    if let onPreviewImage {
                        Button { onPreviewImage(cleanURL, alt) } label: {
                            image
                                .resizable().scaledToFit().frame(maxHeight: 280)
                                .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                        }
                        .buttonStyle(PressStyle())
                        .accessibilityLabel(accessLabel)
                        .help(L.t("imgPreviewTitle"))
                    } else {
                        image
                            .resizable().scaledToFit().frame(maxHeight: 280)
                            .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                            .accessibilityLabel(accessLabel)
                    }
                case .failure: fallbackChip(link: url, rawURL: cleanURL)
                default: RoundedRectangle(cornerRadius: 12, style: .continuous).fill(p.s1).frame(width: 180, height: 110).overlay(ProgressView())
                }
            }
        } else { fallbackChip(link: nil, rawURL: cleanURL) }
    }
    @ViewBuilder private func fallbackChip(link: URL?, rawURL: String) -> some View {
        let label = alt.isEmpty ? L.t("mdImageFallback") : L.t("mdImageFallbackAlt", ["alt": alt])
        if let onPreviewImage, ImageGalleryBuilder.isSafeMarkdownImageURL(rawURL) {
            Button { onPreviewImage(rawURL, alt) } label: {
                Text(label).font(AppFont.font(.secondary)).foregroundStyle(p.accent)
                    .padding(.horizontal, 10).padding(.vertical, 5)
                    .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                    .contentShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
            }
            .buttonStyle(PressStyle())
            .accessibilityLabel(label)
            .help(L.t("imgPreviewTitle"))
        } else if let link {
            Link(destination: link) {
                Text(label).font(AppFont.font(.secondary)).foregroundStyle(p.accent)
                    .padding(.horizontal, 10).padding(.vertical, 5)
                    .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                    .contentShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
            }
        } else {
            Text(label).font(AppFont.font(.secondary)).foregroundStyle(p.text2)
                .padding(.horizontal, 10).padding(.vertical, 5)
                .background(p.s1, in: RoundedRectangle(cornerRadius: 8, style: .continuous))
        }
    }
}
struct RunCodeBlockHandler: Equatable {
    let id: String
    let targets: [TerminalTarget]
    let run: (String, String?) -> Void
    init(id: String, targets: [TerminalTarget] = [], run: @escaping (String, String?) -> Void) {
        self.id = id
        self.targets = targets
        self.run = run
    }
    static func == (lhs: RunCodeBlockHandler, rhs: RunCodeBlockHandler) -> Bool {
        lhs.id == rhs.id && lhs.targets == rhs.targets
    }
    func callAsFunction(_ code: String, target: String? = nil) { run(code, target) }
}
private struct RunCodeBlockActionKey: EnvironmentKey { static let defaultValue: RunCodeBlockHandler? = nil }
extension EnvironmentValues {
    var runCodeBlock: RunCodeBlockHandler? {
        get { self[RunCodeBlockActionKey.self] }
        set { self[RunCodeBlockActionKey.self] = newValue }
    }
}
private let runnableShellLangs: Set<String> = ["bash", "sh", "zsh", "shell", "console", "fish", "powershell", "pwsh", "cmd"]
@inline(__always) private func shellAsciiLower(_ b: UInt8) -> UInt8 { (b >= 0x41 && b <= 0x5A) ? (b &+ 0x20) : b }
@inline(__always) private func shellIsASCIIWS(_ b: UInt8) -> Bool { b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D || b == 0x0C || b == 0x0B }
func isRunnableShellLang(_ lang: String) -> Bool {
    let utf8 = lang.utf8
    guard !utf8.isEmpty else { return false }
    var idx = utf8.startIndex
    let end = utf8.endIndex
    while idx < end {
        let b = utf8[idx]
        if b >= 0x80 {
            let token = lang.trimmingCharacters(in: .whitespacesAndNewlines).split(whereSeparator: { $0.isWhitespace }).first.map { String($0).lowercased() } ?? ""
            return runnableShellLangs.contains(token)
        }
        if !shellIsASCIIWS(b) { break }
        idx = utf8.index(after: idx)
    }
    let start = idx
    var count = 0
    while idx < end {
        let b = utf8[idx]
        if b >= 0x80 {
            let token = lang.trimmingCharacters(in: .whitespacesAndNewlines).split(whereSeparator: { $0.isWhitespace }).first.map { String($0).lowercased() } ?? ""
            return runnableShellLangs.contains(token)
        }
        if shellIsASCIIWS(b) { break }
        count += 1
        if count > 10 { return false }
        idx = utf8.index(after: idx)
    }
    @inline(__always) func byteAt(_ offset: Int) -> UInt8 {
        shellAsciiLower(utf8[utf8.index(start, offsetBy: offset)])
    }
    switch count {
    case 2: // sh
        return byteAt(0) == 0x73 && byteAt(1) == 0x68
    case 3: // zsh, cmd
        let b0 = byteAt(0), b1 = byteAt(1), b2 = byteAt(2)
        return (b0 == 0x7A && b1 == 0x73 && b2 == 0x68) || (b0 == 0x63 && b1 == 0x6D && b2 == 0x64)
    case 4: // bash, fish, pwsh
        let b0 = byteAt(0), b1 = byteAt(1), b2 = byteAt(2), b3 = byteAt(3)
        return (b0 == 0x62 && b1 == 0x61 && b2 == 0x73 && b3 == 0x68)
            || (b0 == 0x66 && b1 == 0x69 && b2 == 0x73 && b3 == 0x68)
            || (b0 == 0x70 && b1 == 0x77 && b2 == 0x73 && b3 == 0x68)
    case 5: // shell
        return byteAt(0) == 0x73 && byteAt(1) == 0x68 && byteAt(2) == 0x65 && byteAt(3) == 0x6C && byteAt(4) == 0x6C
    case 7: // console
        return byteAt(0) == 0x63 && byteAt(1) == 0x6F && byteAt(2) == 0x6E && byteAt(3) == 0x73 && byteAt(4) == 0x6F && byteAt(5) == 0x6C && byteAt(6) == 0x65
    case 10: // powershell
        return byteAt(0) == 0x70 && byteAt(1) == 0x6F && byteAt(2) == 0x77 && byteAt(3) == 0x65 && byteAt(4) == 0x72 && byteAt(5) == 0x73 && byteAt(6) == 0x68 && byteAt(7) == 0x65 && byteAt(8) == 0x6C && byteAt(9) == 0x6C
    default:
        return false
    }
}
struct CodeCard: View, Equatable {
    @Environment(\.palette) private var p; @Environment(\.runCodeBlock) private var runCodeBlock; @Environment(\.accessibilityReduceMotion) private var reduceMotion; var lang: String; var code: String; @State private var copied = false; @State private var copyFeedbackSeq = 0; @State private var runFeedbackSeq = 0
    static func == (lhs: Self, rhs: Self) -> Bool {
        lhs.lang == rhs.lang && lhs.code == rhs.code
    }
    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack(spacing: 4) {
                HStack(spacing: 4) {
                    Text(lang.isEmpty ? "code" : lang).font(AppFont.font(.caption)).foregroundStyle(p.mute)
                    Spacer(minLength: 4)
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .hubCollapsibleWidgetTap(inScrollView: true)
                if let runCodeBlock, isRunnableShellLang(lang) {
                    if runCodeBlock.targets.count > 1 {
                        Menu {
                            Section(L.t("terminalTargetLabel")) {
                                ForEach(runCodeBlock.targets) { item in
                                    Button {
                                        runFeedbackSeq += 1
                                        runCodeBlock(code, target: item.id)
                                    } label: {
                                        Text(item.local == true ? "\(item.name) · \(L.t("terminalTargetLocal"))" : item.name)
                                    }
                                }
                            }
                        } label: {
                            HStack(spacing: 3) {
                                Text(L.t("terminalRun"))
                                Image(systemName: "chevron.down")
                                    .font(AppFont.font(.caption, weight: .semibold))
                                    .accessibilityHidden(true)
                            }
                            .font(AppFont.font(.caption, weight: .semibold))
                            .foregroundStyle(p.text2)
                            .padding(.horizontal, 8)
                            .frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget)
                            .contentShape(Rectangle())
                        }
                        .hubBorderlessMenu()
                        .menuIndicator(.hidden)
                        .fixedSize()
                        .padding(.vertical, platformIsTouch ? -8 : -4)
                        .accessibilityLabel(L.t("terminalTargetLabel"))
                        .sensoryFeedback(.impact(flexibility: .soft), trigger: runFeedbackSeq)
                    } else {
                        Button {
                            runFeedbackSeq += 1
                            runCodeBlock(code, target: runCodeBlock.targets.first?.id)
                        } label: { Text(L.t("terminalRun")).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.text2).padding(.horizontal, 8).frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget).contentShape(Rectangle()) }
                        .buttonStyle(.plain)
                        .padding(.vertical, platformIsTouch ? -8 : -4).sensoryFeedback(.impact(flexibility: .soft), trigger: runFeedbackSeq)
                    }
                }
                Button {
                    copyToClipboard(code)
                    copyFeedbackSeq += 1
                    PebbleMotion.withMotion(PebbleMotion.fast, reduceMotion: reduceMotion) { copied = true }
                    DispatchQueue.main.asyncAfter(deadline: .now() + 1.5) {
                        PebbleMotion.withMotion(PebbleMotion.fast, reduceMotion: reduceMotion) { copied = false }
                    }
                } label: { Text(copied ? L.t("copied") : L.t("copy")).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.text2).padding(.horizontal, 8).frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget).contentShape(Rectangle()) }
                .buttonStyle(.plain)
                .padding(.vertical, platformIsTouch ? -8 : -4).sensoryFeedback(.success, trigger: copyFeedbackSeq)
            }.padding(.horizontal, 12).padding(.top, 8)
            ScrollView(.horizontal, showsIndicators: false) {
                Text(SyntaxHighlighter.highlight(code, language: lang, palette: p))
                    .font(AppFont.font(.secondary, design: .monospaced))
                    .textSelection(.enabled)
                    .padding(12)
            }
            .fixedSize(horizontal: false, vertical: true)
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(code)
            .accessibilityAddTraits(.isStaticText)
        }.background(p.s2.opacity(p.dark ? 0.6 : 0.7), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
    }
}
