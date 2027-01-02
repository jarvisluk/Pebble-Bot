import SwiftUI

private let sharedXlsxDecoderLock = NSLock()
private let sharedXlsxDecoder = JSONDecoder()

private func decodeSharedXlsxWorkbook(from source: String) -> XlsxWorkbook? {
    guard let data = source.data(using: .utf8) else { return nil }
    sharedXlsxDecoderLock.lock()
    defer { sharedXlsxDecoderLock.unlock() }
    return try? sharedXlsxDecoder.decode(XlsxWorkbook.self, from: data)
}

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

    private struct ContentTaskKey: Hashable {
        var path: String
        var byteCount: Int
        var kind: String
        var language: String
        var prettyJSON: Bool
    }

    private struct FindTaskKey: Hashable {
        var query: String
        var enabled: Bool
        var revision: Int
    }

    private static let asyncThresholdBytes = 64 * 1024
    private static let asyncFindLineThreshold = 1000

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

    // Cached derived content (updated via .task(id:), never computed eagerly in body)
    @State private var cachedFormattedJSON: String?
    @State private var cachedLines: [String] = []
    @State private var cachedLinesRevision: Int = 0
    @State private var cachedHighlightEnabled: Bool = true
    @State private var cachedCSVHeader: [String] = []
    @State private var cachedCSVBodyRows: [[String]] = []
    @State private var cachedCSVColCount: Int = 0
    @State private var cachedCSVEmpty: Bool = true
    @State private var cachedXlsxWorkbook: XlsxWorkbook?
    @State private var xlsxSheetIndex: Int = 0
    @State private var findMatchLines: [Int] = []
    @State private var findMatchSet: Set<Int> = []

    private var resolvedPath: String {
        doc.path.isEmpty ? filePath : doc.path
    }

    private var resolvedKind: String {
        SyntaxHighlighter.inferPreviewKind(
            kind: doc.kind,
            path: resolvedPath,
            name: doc.name,
            mimeType: doc.mimeType
        )
    }

    private var resolvedLanguage: String {
        SyntaxHighlighter.inferLanguage(
            explicit: doc.language,
            path: resolvedPath,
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
        (isJSON && prettyJSON) ? (cachedFormattedJSON ?? rawText) : rawText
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

    private var safeActiveMatchLine: Int? {
        guard !findMatchLines.isEmpty else { return nil }
        let safeIdx = ((activeMatchIndex % findMatchLines.count) + findMatchLines.count) % findMatchLines.count
        return findMatchLines[safeIdx]
    }

    private var modeLabelRendered: String {
        resolvedKind == "csv" ? hub.t("previewTable") : hub.t("previewRendered")
    }

    private var contentTaskKey: ContentTaskKey {
        ContentTaskKey(
            path: doc.path,
            byteCount: rawText.utf8.count,
            kind: resolvedKind,
            language: resolvedLanguage,
            prettyJSON: isJSON && prettyJSON
        )
    }

    private var findTaskKey: FindTaskKey {
        FindTaskKey(
            query: findQuery,
            enabled: showFindBar && isShowingSource,
            revision: cachedLinesRevision
        )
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
            cachedFormattedJSON = nil
            cachedXlsxWorkbook = nil
            xlsxSheetIndex = 0
            findMatchLines = []
            findMatchSet = []
        }
        .onChange(of: findQuery) { _, _ in
            activeMatchIndex = 0
        }
        .task(id: contentTaskKey) {
            await rebuildCaches()
        }
        .task(id: findTaskKey) {
            await updateFindMatches()
        }
        .sensoryFeedback(.success, trigger: copyFeedback)
    }

    // MARK: - Async Cache Builders

    @MainActor
    private func rebuildCaches() async {
        let source = rawText
        let kind = resolvedKind
        let wantPretty = isJSON && prettyJSON
        let isLarge = source.utf8.count > Self.asyncThresholdBytes

        // 1. JSON pretty-print (cached separately so toggling raw/format is instant on repeat)
        var effectiveText = source
        if wantPretty {
            if let existing = cachedFormattedJSON {
                effectiveText = existing
            } else if isLarge {
                let formatted = await Task.detached(priority: .userInitiated) {
                    SyntaxHighlighter.prettyPrintJSON(source)
                }.value
                guard !Task.isCancelled else { return }
                cachedFormattedJSON = formatted
                if let formatted { effectiveText = formatted }
            } else {
                let formatted = SyntaxHighlighter.prettyPrintJSON(source)
                cachedFormattedJSON = formatted
                if let formatted { effectiveText = formatted }
            }
        }

        // 2. Pre-split lines for code/diff/source-capable views
        let needsLines = kind == "code" || kind == "text" || kind == "diff" || supportsModeToggle
        if needsLines {
            let textToSplit = (kind == "diff") ? source : effectiveText
            let byteCount = textToSplit.utf8.count
            let newLines: [String]
            if byteCount == 0 {
                newLines = []
            } else if isLarge {
                newLines = await Task.detached(priority: .userInitiated) {
                    textToSplit.split(separator: "\n", omittingEmptySubsequences: false).map(String.init)
                }.value
                guard !Task.isCancelled else { return }
            } else {
                newLines = textToSplit.split(separator: "\n", omittingEmptySubsequences: false).map(String.init)
            }
            cachedLines = newLines
            cachedHighlightEnabled = byteCount <= SyntaxHighlighter.maxHighlightBytes
            cachedLinesRevision &+= 1
        }

        // 3. Parse CSV off-main when large
        if kind == "csv" {
            let delimiter: Character = (resolvedLanguage == "tsv" || filePath.lowercased().hasSuffix(".tsv")) ? "\t" : ","
            let parsed: [[String]]
            if isLarge {
                parsed = await Task.detached(priority: .userInitiated) {
                    SyntaxHighlighter.parseCSV(source, delimiter: delimiter)
                }.value
                guard !Task.isCancelled else { return }
            } else {
                parsed = SyntaxHighlighter.parseCSV(source, delimiter: delimiter)
            }
            let header = parsed.first ?? []
            let bodyRows = parsed.count > 1 ? Array(parsed.dropFirst().prefix(500)) : []
            let colCount = max(header.count, bodyRows.map(\.count).max() ?? 0)
            cachedCSVHeader = header
            cachedCSVBodyRows = bodyRows
            cachedCSVColCount = colCount
            cachedCSVEmpty = parsed.isEmpty || colCount == 0
        }

        // 4. Decode XLSX JSON workbook off-main when large
        if kind == "xlsx" {
            let decoded: XlsxWorkbook?
            if isLarge {
                decoded = await Task.detached(priority: .userInitiated) {
                    decodeSharedXlsxWorkbook(from: source)
                }.value
                guard !Task.isCancelled else { return }
            } else {
                decoded = decodeSharedXlsxWorkbook(from: source)
            }
            cachedXlsxWorkbook = decoded
            if let sheets = decoded?.sheets, xlsxSheetIndex >= sheets.count {
                xlsxSheetIndex = 0
            }
        }
    }

    static func findMatchingLines(in lines: [String], query q: String) -> [Int] {
        guard !q.isEmpty, !lines.isEmpty else { return [] }
        var qLower: [UInt8] = []
        qLower.reserveCapacity(q.utf8.count)
        var qIsASCII = true
        for b in q.utf8 {
            if b >= 0x80 { qIsASCII = false; break }
            qLower.append((b >= 0x41 && b <= 0x5A) ? (b &+ 0x20) : b)
        }
        var result: [Int] = []
        result.reserveCapacity(64)
        if !qIsASCII {
            for i in lines.indices where lines[i].localizedCaseInsensitiveContains(q) {
                result.append(i)
            }
            return result
        }
        let m = qLower.count
        let first = qLower[0]
        func matchesASCII(_ buf: UnsafeBufferPointer<UInt8>) -> Bool {
            let n = buf.count
            guard n >= m, let base = buf.baseAddress else { return false }
            let limit = n - m
            var i = 0
            while i <= limit {
                var b = base[i]
                if b >= 0x41 && b <= 0x5A { b &+= 0x20 }
                if b == first {
                    var k = 1
                    while k < m {
                        var hb = base[i &+ k]
                        if hb >= 0x41 && hb <= 0x5A { hb &+= 0x20 }
                        if hb != qLower[k] { break }
                        k &+= 1
                    }
                    if k == m { return true }
                }
                i &+= 1
            }
            return false
        }
        for i in lines.indices {
            let line = lines[i]
            guard line.utf8.count >= m else { continue }
            let hit: Bool
            if let r = line.utf8.withContiguousStorageIfAvailable(matchesASCII) {
                hit = r
            } else {
                hit = Array(line.utf8).withUnsafeBufferPointer(matchesASCII)
            }
            if hit { result.append(i) }
        }
        return result
    }

    @MainActor
    private func updateFindMatches() async {
        let q = findQuery.trimmingCharacters(in: .whitespacesAndNewlines)
        guard showFindBar, isShowingSource, !q.isEmpty else {
            if !findMatchLines.isEmpty {
                findMatchLines = []
                findMatchSet = []
            }
            return
        }

        try? await Task.sleep(for: .milliseconds(120))
        guard !Task.isCancelled else { return }

        let lines = cachedLines
        let hits: [Int]
        if lines.count > Self.asyncFindLineThreshold {
            hits = await Task.detached(priority: .userInitiated) {
                Self.findMatchingLines(in: lines, query: q)
            }.value
            guard !Task.isCancelled else { return }
        } else {
            hits = Self.findMatchingLines(in: lines, query: q)
        }

        findMatchLines = hits
        findMatchSet = Set(hits)
    }

    // MARK: - Toolbar & Find Bar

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
                .frame(maxWidth: compact ? 210 : 250)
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
                            .minimumScaleFactor(0.85)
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
                            .minimumScaleFactor(0.85)
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .accessibilityLabel(prettyJSON ? hub.t("rawJson") : hub.t("formatJson"))
                    .help(prettyJSON ? hub.t("rawJson") : hub.t("formatJson"))
                }

                toolbarIconButton(systemImage: "magnifyingglass", labelKey: "findInFile", tint: showFindBar ? p.accent : nil) {
                    withAnimation(.easeOut(duration: 0.15)) {
                        showFindBar.toggle()
                    }
                }

                toolbarIconButton(systemImage: "doc.on.doc", labelKey: "copyContent") {
                    copyToClipboard(displayedText)
                    copyFeedback += 1
                    onToast(hub.t("contentCopied"))
                }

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

    private func toolbarIconButton(
        systemImage: String,
        labelKey: String,
        tint: Color? = nil,
        action: @escaping () -> Void
    ) -> some View {
        Button(action: action) {
            Image(systemName: systemImage)
                .font(AppFont.font(.body, weight: .medium))
        }
        .buttonStyle(.bordered)
        .tint(tint)
        .controlSize(platformControlSize)
        .accessibilityLabel(hub.t(labelKey))
        .help(hub.t(labelKey))
    }

    private var findBar: some View {
        let count = findMatchLines.count
        let trimmed = findQuery.trimmingCharacters(in: .whitespacesAndNewlines)
        let matchText: String = {
            if trimmed.isEmpty { return "" }
            if count == 0 { return hub.t("findNoMatch") }
            let idx = ((activeMatchIndex % count) + count) % count
            return hub.t("findMatches", ["current": "\(idx + 1)", "total": "\(count)"])
        }()
        return HStack(spacing: 8) {
            TextField(hub.t("findInFilePh"), text: $findQuery)
                .font(AppFont.font(.secondary))
                .textFieldStyle(.roundedBorder)
                .submitLabel(.search)
                .onSubmit {
                    if count > 0 { activeMatchIndex = (activeMatchIndex + 1) % count }
                }
            if !matchText.isEmpty {
                Text(matchText)
                    .font(AppFont.font(.caption, design: .monospaced))
                    .foregroundStyle(count == 0 ? p.pinkInk : .secondary)
                    .lineLimit(1)
            }
            findNavButton(systemImage: "chevron.up", delta: -1, total: count)
            findNavButton(systemImage: "chevron.down", delta: 1, total: count)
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

    private func findNavButton(systemImage: String, delta: Int, total: Int) -> some View {
        Button {
            if total > 0 {
                activeMatchIndex = (activeMatchIndex + delta + total) % total
            }
        } label: {
            Image(systemName: systemImage)
                .font(AppFont.font(.caption, weight: .semibold))
        }
        .buttonStyle(.bordered)
        .controlSize(platformControlSize)
        .disabled(total == 0)
        .accessibilityLabel(hub.t("findInFile"))
        .help(hub.t("findInFile"))
    }

    private var truncatedBanner: some View {
        let hintText: String = {
            if resolvedKind == "xlsx", let wb = cachedXlsxWorkbook, !wb.sheets.isEmpty {
                let safeIdx = min(max(0, xlsxSheetIndex), wb.sheets.count - 1)
                let sh = wb.sheets[safeIdx]
                let cols = sh.rows.map(\.count).max() ?? 0
                return hub.t("xlsxTruncatedHint", ["rows": "\(sh.rows.count)", "cols": "\(cols)"])
            }
            return hub.t("fileTruncatedHint", ["size": fastFormatByteCount(Int64(rawText.utf8.count))])
        }()
        return HStack(spacing: 10) {
            Text(hintText)
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.text2)
                .frame(maxWidth: .infinity, alignment: .leading)
            if resolvedKind == "xlsx" || (doc.size > Int64(rawText.utf8.count) && doc.size <= 4 * 1024 * 1024) {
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

    // MARK: - Content Routing

    @ViewBuilder
    private var contentArea: some View {
        switch resolvedKind {
        case "image":
            imageRenderer
        case "html":
            if mode == .rendered {
                PlatformHTMLPreviewView(html: rawText, allowScripts: true)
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
                        .hubMarkdownFileLinks(botId: botId, currentFilePath: resolvedPath)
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
        case "xlsx":
            xlsxRenderer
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

    // MARK: - Image Renderer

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
                                        let next: CGFloat = zoomScale > 1.2 ? 1.0 : 2.5
                                        zoomScale = next
                                        lastZoomScale = next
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

    // MARK: - Code & Diff Renderers (Shared Gutter & LazyVStack)

    private var sourceCodeRenderer: some View {
        let lines = cachedLines
        let gutterDigits = max(2, String(lines.count).count)
        let activeLine = safeActiveMatchLine
        let matchSet = findMatchSet
        let lang = resolvedLanguage
        let highlightEnabled = cachedHighlightEnabled

        return ScrollViewReader { proxy in
            ScrollView(wordWrap ? .vertical : [.vertical, .horizontal]) {
                LazyVStack(alignment: .leading, spacing: 0) {
                    ForEach(lines.indices, id: \.self) { idx in
                        let line = lines[idx]
                        let attributed: AttributedString = {
                            if line.isEmpty { return AttributedString(" ") }
                            return highlightEnabled
                                ? SyntaxHighlighter.highlightLine(line, language: lang, palette: p)
                                : AttributedString(line)
                        }()
                        codeLineRow(
                            idx: idx,
                            text: attributed,
                            gutterDigits: gutterDigits,
                            isActiveMatch: activeLine == idx,
                            isMatch: matchSet.contains(idx)
                        )
                        .id(idx)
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

    private func lineNumberGutter(idx: Int, gutterDigits: Int) -> some View {
        Text(String(idx + 1))
            .font(AppFont.font(.caption, design: .monospaced))
            .foregroundStyle(p.mute)
            .monospacedDigit()
            .frame(minWidth: CGFloat(gutterDigits) * 8 + 4, alignment: .trailing)
            .accessibilityHidden(true)
    }

    private func codeLineRow(idx: Int, text: AttributedString, gutterDigits: Int, isActiveMatch: Bool, isMatch: Bool) -> some View {
        let bg: Color = isActiveMatch ? p.busy.opacity(0.28) : (isMatch ? p.busy.opacity(0.12) : .clear)
        return HStack(alignment: .top, spacing: 10) {
            if showLineNumbers {
                lineNumberGutter(idx: idx, gutterDigits: gutterDigits)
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
        let lines = cachedLines
        let gutterDigits = max(2, String(lines.count).count)
        let activeLine = safeActiveMatchLine
        let matchSet = findMatchSet

        return ScrollViewReader { proxy in
            ScrollView(wordWrap ? .vertical : [.vertical, .horizontal]) {
                LazyVStack(alignment: .leading, spacing: 0) {
                    ForEach(lines.indices, id: \.self) { idx in
                        let line = lines[idx]
                        let rowStyle = diffLineStyle(line)
                        HStack(alignment: .top, spacing: 10) {
                            if showLineNumbers {
                                lineNumberGutter(idx: idx, gutterDigits: gutterDigits)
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

    // MARK: - XLSX Spreadsheet Renderer

    @ViewBuilder
    private var xlsxRenderer: some View {
        if let wb = cachedXlsxWorkbook, !wb.sheets.isEmpty {
            let safeIdx = min(max(0, xlsxSheetIndex), wb.sheets.count - 1)
            let sheet = wb.sheets[safeIdx]
            let header = sheet.rows.first ?? []
            let bodyRows = sheet.rows.count > 1 ? Array(sheet.rows.dropFirst()) : []
            let colCount = max(header.count, bodyRows.prefix(50).map(\.count).max() ?? 0)
            VStack(spacing: 0) {
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 6) {
                        ForEach(Array(wb.sheets.enumerated()), id: \.offset) { idx, sh in
                            if idx == safeIdx {
                                Button(sh.name) {
                                    xlsxSheetIndex = idx
                                }
                                .buttonStyle(.borderedProminent)
                                .tint(p.accent)
                                .hubProminentForeground()
                                .controlSize(platformControlSize)
                            } else {
                                Button(sh.name) {
                                    xlsxSheetIndex = idx
                                }
                                .buttonStyle(.bordered)
                                .controlSize(platformControlSize)
                            }
                        }
                        if sheet.totalRows > 0 {
                            Text("\(sheet.totalRows)×\(sheet.totalCols)")
                                .font(AppFont.font(.caption, design: .monospaced))
                                .foregroundStyle(p.mute)
                                .padding(.leading, 4)
                        }
                    }
                    .padding(.horizontal, 14)
                    .padding(.vertical, 8)
                }
                .overlay(alignment: .bottom) {
                    Rectangle().fill(p.s2).frame(height: 0.5)
                }

                if sheet.rows.isEmpty || colCount == 0 {
                    HubEmptyState(hub.t("xlsxEmptySheet"), systemImage: "tablecells")
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                } else {
                    spreadsheetTableView(header: header, bodyRows: bodyRows, colCount: colCount)
                }
            }
        } else {
            binaryFallbackView(messageKey: "binaryFileHint")
        }
    }

    private func spreadsheetTableView(header: [String], bodyRows: [[String]], colCount: Int) -> some View {
        ScrollView([.horizontal, .vertical]) {
            LazyVStack(alignment: .leading, spacing: 0, pinnedViews: [.sectionHeaders]) {
                Section {
                    ForEach(bodyRows.indices, id: \.self) { rIdx in
                        let row = bodyRows[rIdx]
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
        .refreshable { onRefresh() }
    }

    // MARK: - CSV Table Renderer

    private var csvTableRenderer: some View {
        let header = cachedCSVHeader
        let bodyRows = cachedCSVBodyRows
        let colCount = cachedCSVColCount

        return ScrollView([.horizontal, .vertical]) {
            if cachedCSVEmpty || colCount == 0 {
                Text(rawText)
                    .font(AppFont.font(.secondary, design: .monospaced))
                    .padding(16)
            } else {
                LazyVStack(alignment: .leading, spacing: 0, pinnedViews: [.sectionHeaders]) {
                    Section {
                        ForEach(bodyRows.indices, id: \.self) { rIdx in
                            let row = bodyRows[rIdx]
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

    // MARK: - Binary Fallback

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
