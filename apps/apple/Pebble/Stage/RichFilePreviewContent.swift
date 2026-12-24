import SwiftUI

struct RichFilePreviewContent: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    var botId: String
    var filePath: String
    var doc: WorkspaceFileContent
    var imageURL: URL?
    var mediaURL: URL?
    var pdfLocalURL: URL?
    var loadingFull: Bool = false
    var downloading: Bool = false
    var onLoadFullFile: () -> Void
    var onDownloadAndPreview: () -> Void
    var onRefresh: () -> Void
    var onToast: (String) -> Void

    enum ViewMode: Hashable {
        case rendered
        case source
    }

    @State private var mode: ViewMode = .rendered
    @State private var wordWrap: Bool = false
    @State private var showLineNumbers: Bool = true
    @State private var prettyJSON: Bool = false
    @State private var showFindBar: Bool = false
    @State private var findQuery: String = ""
    @State private var activeMatchIndex: Int = 0
    @State private var zoomScale: CGFloat = 1.0
    @State private var lastZoomScale: CGFloat = 1.0
    @State private var copyFeedback: Int = 0

    private var resolvedKind: String {
        SyntaxHighlighter.inferPreviewKind(
            kind: doc.kind,
            path: doc.path.isEmpty ? filePath : doc.path,
            name: doc.name,
            mimeType: doc.mimeType
        )
    }

    private var resolvedLanguage: String {
        SyntaxHighlighter.inferLanguage(
            explicit: doc.language,
            path: doc.path.isEmpty ? filePath : doc.path,
            name: doc.name,
            kind: resolvedKind
        )
    }

    private var isJSON: Bool {
        resolvedLanguage == "json" || resolvedLanguage == "jsonc"
    }

    private var supportsModeToggle: Bool {
        switch resolvedKind {
        case "html", "svg", "markdown", "csv": return true
        default: return false
        }
    }

    private var rawText: String {
        doc.content ?? ""
    }

    private var displayedText: String {
        if isJSON && prettyJSON, let formatted = SyntaxHighlighter.prettyPrintJSON(rawText) {
            return formatted
        }
        return rawText
    }

    private var isShowingSource: Bool {
        switch resolvedKind {
        case "code", "text", "diff":
            return true
        case "html", "svg", "markdown", "csv":
            return mode == .source
        default:
            return false
        }
    }

    private var textLines: [String] {
        let s = displayedText
        if s.isEmpty { return [] }
        return s.split(separator: "\n", omittingEmptySubsequences: false).map(String.init)
    }

    private var findMatchLines: [Int] {
        let q = findQuery.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !q.isEmpty, isShowingSource else { return [] }
        var hits: [Int] = []
        for (idx, line) in textLines.enumerated() {
            if line.localizedCaseInsensitiveContains(q) {
                hits.append(idx)
            }
        }
        return hits
    }

    private var safeActiveMatchLine: Int? {
        let hits = findMatchLines
        guard !hits.isEmpty else { return nil }
        let safeIdx = ((activeMatchIndex % hits.count) + hits.count) % hits.count
        return hits[safeIdx]
    }

    private var modeLabelRendered: String {
        resolvedKind == "csv" ? hub.t("previewTable") : hub.t("previewRendered")
    }

    var body: some View {
        VStack(spacing: 0) {
            if showsToolbar {
                toolbarBar
            }
            if showFindBar && isShowingSource {
                findBar
            }
            if doc.truncated == true {
                truncatedBanner
                    .padding(.horizontal, 16)
                    .padding(.top, 10)
            }
            contentArea
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .onChange(of: doc.path) { _, _ in
            mode = .rendered
            prettyJSON = false
            findQuery = ""
            showFindBar = false
            activeMatchIndex = 0
            zoomScale = 1.0
            lastZoomScale = 1.0
        }
        .onChange(of: findQuery) { _, _ in
            activeMatchIndex = 0
        }
        .sensoryFeedback(.success, trigger: copyFeedback)
    }

    private var showsToolbar: Bool {
        supportsModeToggle || isShowingSource || resolvedKind == "image"
    }

    private var toolbarBar: some View {
        HStack(spacing: 8) {
            if supportsModeToggle {
                HubSegmentedPicker(
                    selection: $mode,
                    options: [
                        (value: ViewMode.rendered, label: modeLabelRendered),
                        (value: ViewMode.source, label: hub.t("previewSource"))
                    ]
                )
                .frame(maxWidth: compact ? 180 : 210)
            } else if !resolvedLanguage.isEmpty && isShowingSource {
                Text(resolvedLanguage.uppercased())
                    .font(AppFont.font(.caption, weight: .semibold, design: .monospaced))
                    .foregroundStyle(.secondary)
                    .padding(.horizontal, 8)
                    .padding(.vertical, 4)
                    .background(p.s1, in: RoundedRectangle(cornerRadius: 6, style: .continuous))
            }

            Spacer(minLength: 4)

            if resolvedKind == "image" {
                if abs(zoomScale - 1.0) > 0.01 {
                    Button {
                        withAnimation(.easeOut(duration: 0.16)) {
                            zoomScale = 1.0
                            lastZoomScale = 1.0
                        }
                    } label: {
                        Label(hub.t("zoomReset"), systemImage: "arrow.counterclockwise")
                            .font(AppFont.font(.caption, weight: .semibold))
                            .lineLimit(1)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .accessibilityLabel(hub.t("zoomReset"))
                    .help(hub.t("zoomReset"))
                }
            } else if isShowingSource {
                if isJSON {
                    Button {
                        prettyJSON.toggle()
                    } label: {
                        Text(prettyJSON ? hub.t("rawJson") : hub.t("formatJson"))
                            .font(AppFont.font(.caption, weight: .semibold))
                            .lineLimit(1)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .accessibilityLabel(prettyJSON ? hub.t("rawJson") : hub.t("formatJson"))
                    .help(prettyJSON ? hub.t("rawJson") : hub.t("formatJson"))
                }

                Button {
                    withAnimation(.easeOut(duration: 0.15)) {
                        showFindBar.toggle()
                    }
                } label: {
                    Image(systemName: "magnifyingglass")
                        .font(AppFont.font(.body, weight: .medium))
                }
                .buttonStyle(.bordered)
                .tint(showFindBar ? p.accent : nil)
                .controlSize(platformControlSize)
                .accessibilityLabel(hub.t("findInFile"))
                .help(hub.t("findInFile"))

                Button {
                    copyToClipboard(displayedText)
                    copyFeedback += 1
                    onToast(hub.t("contentCopied"))
                } label: {
                    Image(systemName: "doc.on.doc")
                        .font(AppFont.font(.body, weight: .medium))
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .accessibilityLabel(hub.t("copyContent"))
                .help(hub.t("copyContent"))

                Menu {
                    Toggle(hub.t("lineNumbers"), isOn: $showLineNumbers)
                    Toggle(hub.t("wordWrap"), isOn: $wordWrap)
                } label: {
                    Image(systemName: "text.alignleft")
                        .font(AppFont.font(.body, weight: .medium))
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .accessibilityLabel(hub.t("moreActions"))
                .help(hub.t("moreActions"))
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
        .overlay(alignment: .bottom) {
            Rectangle().fill(p.s2).frame(height: 0.5)
        }
    }

    private var findBar: some View {
        let hits = findMatchLines
        let matchText: String = {
            if findQuery.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { return "" }
            if hits.isEmpty { return hub.t("findNoMatch") }
            let idx = ((activeMatchIndex % hits.count) + hits.count) % hits.count
            return hub.t("findMatches", ["current": "\(idx + 1)", "total": "\(hits.count)"])
        }()
        return HStack(spacing: 8) {
            TextField(hub.t("findInFilePh"), text: $findQuery)
                .font(AppFont.font(.secondary))
                .textFieldStyle(.roundedBorder)
                .submitLabel(.search)
                .onSubmit {
                    if !hits.isEmpty { activeMatchIndex = (activeMatchIndex + 1) % hits.count }
                }
            if !matchText.isEmpty {
                Text(matchText)
                    .font(AppFont.font(.caption, design: .monospaced))
                    .foregroundStyle(hits.isEmpty ? p.pinkInk : .secondary)
                    .lineLimit(1)
            }
            Button {
                if !hits.isEmpty { activeMatchIndex = (activeMatchIndex - 1 + hits.count) % hits.count }
            } label: {
                Image(systemName: "chevron.up")
                    .font(AppFont.font(.caption, weight: .semibold))
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .disabled(hits.isEmpty)
            .accessibilityLabel(hub.t("findInFile"))
            .help(hub.t("findInFile"))

            Button {
                if !hits.isEmpty { activeMatchIndex = (activeMatchIndex + 1) % hits.count }
            } label: {
                Image(systemName: "chevron.down")
                    .font(AppFont.font(.caption, weight: .semibold))
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .disabled(hits.isEmpty)
            .accessibilityLabel(hub.t("findInFile"))
            .help(hub.t("findInFile"))

            Button {
                withAnimation(.easeOut(duration: 0.15)) {
                    showFindBar = false
                    findQuery = ""
                }
            } label: {
                Image(systemName: "xmark")
                    .font(AppFont.font(.caption, weight: .semibold))
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .accessibilityLabel(hub.t("close"))
            .help(hub.t("close"))
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
        .background(p.s1)
        .overlay(alignment: .bottom) {
            Rectangle().fill(p.s2).frame(height: 0.5)
        }
    }

    private var truncatedBanner: some View {
        HStack(spacing: 10) {
            Text(hub.t("fileTruncatedHint", ["size": fastFormatByteCount(Int64(rawText.utf8.count))]))
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.text2)
                .frame(maxWidth: .infinity, alignment: .leading)
            if doc.size > Int64(rawText.utf8.count) && doc.size <= 4 * 1024 * 1024 {
                Button {
                    onLoadFullFile()
                } label: {
                    HubLoadingLabel(loading: loadingFull) {
                        Text(hub.t("loadFullFile"))
                            .font(AppFont.font(.caption, weight: .semibold))
                            .lineLimit(1)
                    }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(loadingFull)
            }
        }
        .padding(10)
        .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
    }

    @ViewBuilder
    private var contentArea: some View {
        switch resolvedKind {
        case "image":
            imageRenderer
        case "html":
            if mode == .rendered {
                PlatformHTMLPreviewView(html: rawText, allowScripts: false)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                sourceCodeRenderer
            }
        case "svg":
            if mode == .rendered {
                PlatformHTMLPreviewView(html: SyntaxHighlighter.wrapSVGInHTML(rawText, dark: p.dark), allowScripts: false)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                sourceCodeRenderer
            }
        case "markdown":
            if mode == .rendered {
                ScrollView {
                    MarkdownText(text: rawText)
                        .hubMarkdownFileLinks(botId: botId, currentFilePath: doc.path.isEmpty ? filePath : doc.path)
                        .padding(16)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
                .scrollDismissesKeyboard(.interactively)
                .refreshable { onRefresh() }
            } else {
                sourceCodeRenderer
            }
        case "csv":
            if mode == .rendered {
                csvTableRenderer
            } else {
                sourceCodeRenderer
            }
        case "diff":
            diffRenderer
        case "pdf":
            if let pdfLocalURL {
                PlatformPDFPreviewView(url: pdfLocalURL)
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                VStack(spacing: 12) {
                    ProgressView()
                    Text(doc.name).font(AppFont.font(.secondary)).foregroundStyle(.secondary)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        case "audio", "video":
            if let mediaURL {
                ScrollView {
                    VStack(spacing: 16) {
                        PlatformMediaPreviewView(url: mediaURL, isAudio: resolvedKind == "audio")
                        Text("\(doc.name) · \(fastFormatByteCount(doc.size))")
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(.secondary)
                    }
                    .padding(16)
                }
            } else {
                binaryFallbackView(messageKey: "previewUnsupportedMedia")
            }
        case "code", "text":
            sourceCodeRenderer
        default:
            binaryFallbackView(messageKey: "binaryFileHint")
        }
    }

    private var imageRenderer: some View {
        ScrollView([.horizontal, .vertical]) {
            Group {
                if let url = imageURL {
                    AsyncImage(url: url) { phase in
                        switch phase {
                        case let .success(img):
                            img.resizable()
                                .scaledToFit()
                                .scaleEffect(zoomScale)
                                .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                                .gesture(
                                    MagnifyGesture()
                                        .onChanged { value in
                                            zoomScale = max(0.5, min(5.0, lastZoomScale * value.magnification))
                                        }
                                        .onEnded { _ in
                                            lastZoomScale = zoomScale
                                        }
                                )
                                .onTapGesture(count: 2) {
                                    withAnimation(.easeOut(duration: 0.18)) {
                                        if zoomScale > 1.2 {
                                            zoomScale = 1.0
                                            lastZoomScale = 1.0
                                        } else {
                                            zoomScale = 2.5
                                            lastZoomScale = 2.5
                                        }
                                    }
                                }
                        case .failure:
                            Text(hub.t("downloadFailed")).foregroundStyle(p.pinkInk)
                        default:
                            ProgressView().frame(maxWidth: .infinity, minHeight: 160)
                        }
                    }
                } else {
                    ProgressView().frame(maxWidth: .infinity, minHeight: 160)
                }
            }
            .padding(16)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .refreshable { onRefresh() }
    }

    private var sourceCodeRenderer: some View {
        let lines = textLines
        let gutterDigits = max(2, String(lines.count).count)
        let activeLine = safeActiveMatchLine
        let matchSet = Set(findMatchLines)
        let lang = resolvedLanguage
        let highlightEnabled = displayedText.utf8.count <= SyntaxHighlighter.maxHighlightBytes

        return ScrollViewReader { proxy in
            ScrollView(wordWrap ? .vertical : [.vertical, .horizontal]) {
                LazyVStack(alignment: .leading, spacing: 0) {
                    if !highlightEnabled && !lines.isEmpty {
                        ForEach(Array(lines.enumerated()), id: \.offset) { idx, line in
                            codeLineRow(
                                idx: idx,
                                text: AttributedString(line.isEmpty ? " " : line),
                                gutterDigits: gutterDigits,
                                isActiveMatch: activeLine == idx,
                                isMatch: matchSet.contains(idx)
                            )
                            .id(idx)
                        }
                    } else {
                        ForEach(Array(lines.enumerated()), id: \.offset) { idx, line in
                            codeLineRow(
                                idx: idx,
                                text: line.isEmpty ? AttributedString(" ") : SyntaxHighlighter.highlightLine(line, language: lang, palette: p),
                                gutterDigits: gutterDigits,
                                isActiveMatch: activeLine == idx,
                                isMatch: matchSet.contains(idx)
                            )
                            .id(idx)
                        }
                    }
                }
                .padding(.vertical, 12)
                .padding(.horizontal, 12)
                .frame(maxWidth: wordWrap ? .infinity : nil, alignment: .leading)
            }
            .scrollDismissesKeyboard(.interactively)
            .onChange(of: activeMatchIndex) { _, _ in
                if let target = safeActiveMatchLine {
                    withAnimation(.easeOut(duration: 0.16)) {
                        proxy.scrollTo(target, anchor: .center)
                    }
                }
            }
        }
    }

    private func codeLineRow(idx: Int, text: AttributedString, gutterDigits: Int, isActiveMatch: Bool, isMatch: Bool) -> some View {
        let bg: Color = isActiveMatch ? p.busy.opacity(0.28) : (isMatch ? p.busy.opacity(0.12) : .clear)
        return HStack(alignment: .top, spacing: 10) {
            if showLineNumbers {
                Text(String(idx + 1))
                    .font(AppFont.font(.caption, design: .monospaced))
                    .foregroundStyle(p.mute)
                    .monospacedDigit()
                    .frame(minWidth: CGFloat(gutterDigits) * 8 + 4, alignment: .trailing)
                    .accessibilityHidden(true)
            }
            Text(text)
                .font(AppFont.font(.secondary, design: .monospaced))
                .textSelection(.enabled)
                .lineLimit(wordWrap ? nil : 1)
                .fixedSize(horizontal: !wordWrap, vertical: true)
                .frame(maxWidth: wordWrap ? .infinity : nil, alignment: .leading)
        }
        .padding(.horizontal, 6)
        .padding(.vertical, 1)
        .background(bg, in: RoundedRectangle(cornerRadius: 4, style: .continuous))
    }

    private var diffRenderer: some View {
        let lines = rawText.split(separator: "\n", omittingEmptySubsequences: false).map(String.init)
        let gutterDigits = max(2, String(lines.count).count)
        let activeLine = safeActiveMatchLine
        let matchSet = Set(findMatchLines)

        return ScrollViewReader { proxy in
            ScrollView(wordWrap ? .vertical : [.vertical, .horizontal]) {
                LazyVStack(alignment: .leading, spacing: 0) {
                    ForEach(Array(lines.enumerated()), id: \.offset) { idx, line in
                        let rowStyle = diffLineStyle(line)
                        HStack(alignment: .top, spacing: 10) {
                            if showLineNumbers {
                                Text(String(idx + 1))
                                    .font(AppFont.font(.caption, design: .monospaced))
                                    .foregroundStyle(p.mute)
                                    .monospacedDigit()
                                    .frame(minWidth: CGFloat(gutterDigits) * 8 + 4, alignment: .trailing)
                                    .accessibilityHidden(true)
                            }
                            Text(line.isEmpty ? " " : line)
                                .font(AppFont.font(.secondary, design: .monospaced))
                                .foregroundStyle(rowStyle.fg)
                                .textSelection(.enabled)
                                .lineLimit(wordWrap ? nil : 1)
                                .fixedSize(horizontal: !wordWrap, vertical: true)
                                .frame(maxWidth: wordWrap ? .infinity : nil, alignment: .leading)
                        }
                        .padding(.horizontal, 8)
                        .padding(.vertical, 1.5)
                        .background(activeLine == idx ? p.busy.opacity(0.32) : (matchSet.contains(idx) ? p.busy.opacity(0.16) : rowStyle.bg))
                        .id(idx)
                    }
                }
                .padding(.vertical, 10)
            }
            .onChange(of: activeMatchIndex) { _, _ in
                if let target = safeActiveMatchLine {
                    withAnimation(.easeOut(duration: 0.16)) {
                        proxy.scrollTo(target, anchor: .center)
                    }
                }
            }
        }
    }

    private func diffLineStyle(_ line: String) -> (fg: Color, bg: Color) {
        if line.hasPrefix("@@") {
            return (p.synFunc, p.diffHunkBg)
        }
        if line.hasPrefix("+++") || line.hasPrefix("---") || line.hasPrefix("diff ") || line.hasPrefix("index ") {
            return (p.synComment, p.s1.opacity(0.6))
        }
        if line.hasPrefix("+") {
            return (p.synString, p.diffAddBg)
        }
        if line.hasPrefix("-") {
            return (p.pinkInk, p.diffDelBg)
        }
        return (p.text, .clear)
    }

    private var csvTableRenderer: some View {
        let delimiter: Character = resolvedLanguage == "tsv" || filePath.lowercased().hasSuffix(".tsv") ? "\t" : ","
        let allRows = SyntaxHighlighter.parseCSV(rawText, delimiter: delimiter)
        let header = allRows.first ?? []
        let bodyRows = allRows.count > 1 ? Array(allRows.dropFirst().prefix(500)) : []
        let colCount = max(header.count, bodyRows.map(\.count).max() ?? 0)

        return ScrollView([.horizontal, .vertical]) {
            if allRows.isEmpty || colCount == 0 {
                Text(rawText)
                    .font(AppFont.font(.secondary, design: .monospaced))
                    .padding(16)
            } else {
                LazyVStack(alignment: .leading, spacing: 0, pinnedViews: [.sectionHeaders]) {
                    Section {
                        ForEach(Array(bodyRows.enumerated()), id: \.offset) { rIdx, row in
                            HStack(spacing: 0) {
                                ForEach(0..<colCount, id: \.self) { cIdx in
                                    let cell = cIdx < row.count ? row[cIdx] : ""
                                    Text(cell)
                                        .font(AppFont.font(.caption, design: .monospaced))
                                        .foregroundStyle(p.text)
                                        .lineLimit(2)
                                        .frame(width: 148, alignment: .leading)
                                        .padding(.horizontal, 10)
                                        .padding(.vertical, 6)
                                        .overlay(alignment: .trailing) {
                                            Rectangle().fill(p.s2).frame(width: 0.5)
                                        }
                                }
                            }
                            .background(rIdx % 2 == 1 ? p.s1.opacity(0.45) : .clear)
                            .overlay(alignment: .bottom) {
                                Rectangle().fill(p.s2).frame(height: 0.5)
                            }
                        }
                    } header: {
                        HStack(spacing: 0) {
                            ForEach(0..<colCount, id: \.self) { cIdx in
                                let cell = cIdx < header.count ? header[cIdx] : ""
                                Text(cell)
                                    .font(AppFont.font(.caption, weight: .semibold, design: .monospaced))
                                    .foregroundStyle(p.text)
                                    .lineLimit(1)
                                    .frame(width: 148, alignment: .leading)
                                    .padding(.horizontal, 10)
                                    .padding(.vertical, 8)
                                    .overlay(alignment: .trailing) {
                                        Rectangle().fill(p.s2).frame(width: 0.5)
                                    }
                            }
                        }
                        .background(p.s1)
                        .overlay(alignment: .bottom) {
                            Rectangle().fill(p.s2).frame(height: 1)
                        }
                    }
                }
                .overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).stroke(p.s2, lineWidth: 0.5))
                .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                .padding(16)
            }
        }
        .refreshable { onRefresh() }
    }

    private func binaryFallbackView(messageKey: String) -> some View {
        ScrollView {
            VStack(spacing: 12) {
                HubEmptyIcon("doc.zipper").foregroundStyle(.secondary)
                Text(doc.name).font(AppFont.font(.title, weight: .bold))
                Text("\(doc.mimeType) · \(fastFormatByteCount(doc.size))")
                    .font(AppFont.font(.caption, design: .monospaced))
                    .foregroundStyle(.secondary)
                Text(hub.t(messageKey))
                    .font(AppFont.font(.secondary))
                    .foregroundStyle(.secondary)
                    .multilineTextAlignment(.center)
                Button {
                    onDownloadAndPreview()
                } label: {
                    HubLoadingLabel(loading: downloading) {
                        Text(hub.t("openQuickLook"))
                    }
                }
                .buttonStyle(.borderedProminent)
                .tint(p.accent)
                .hubProminentForeground()
                .controlSize(platformControlSize)
                .disabled(downloading)
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, 32)
            .padding(.horizontal, 16)
        }
    }
}
