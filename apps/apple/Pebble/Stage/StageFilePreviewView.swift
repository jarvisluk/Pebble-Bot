import QuickLook; import SwiftUI
struct StageFilePreviewView: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; @Environment(\.hubCompact) private var compact; var botId: String; var filePath: String; var mediaAttachmentURL: String? = nil; var mediaTitle: String? = nil; var inWideStage: Bool = false; var isFullscreen: Bool = false; var onToggleFullscreen: (() -> Void)? = nil; var onQuotePath: (String) -> Void; var onOpenDir: ((String) -> Void)? = nil
    @State private var preview: WorkspaceFileContent?
    @State private var loading = false; @State private var err = ""; @State private var seq = 0
    @State private var imageURL: URL?
    @State private var mediaURL: URL?
    @State private var pdfLocalURL: URL?
    @State private var loadingFull = false
    @State private var quickLookURL: URL?
    @State private var downloading = false; @State private var toastMsg = ""; @State private var actionFeedback = 0
    private var cleanMediaAttachmentURL: String { (mediaAttachmentURL ?? "").trimmingCharacters(in: .whitespacesAndNewlines) }
    private var isMediaAttachment: Bool { cleanMediaAttachmentURL.hasPrefix("/api/media/") }
    private var isXlsxMediaAttachment: Bool {
        let lowerTitle = displayTitle.lowercased()
        let lowerPath = (cleanMediaAttachmentURL.split(separator: "?", maxSplits: 1).first.map(String.init) ?? cleanMediaAttachmentURL).lowercased()
        return lowerTitle.hasSuffix(".xlsx") || lowerPath.hasSuffix(".xlsx")
    }
    private var isCurrentFilePinned: Bool {
        !isMediaAttachment && !filePath.isEmpty && hub.isArtifactPinned(botId: botId, path: filePath)
    }
    private var displayTitle: String {
        let mt = (mediaTitle ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !mt.isEmpty { return mt }
        return (filePath as NSString).lastPathComponent
    }
    var body: some View {
        let cardContent = VStack(spacing: 0) {
            if !isFullscreen {
                HStack(spacing: 10) {
                    VStack(alignment: .leading, spacing: 1) {
                        Text(displayTitle).font(AppFont.font(.cardTitle, weight: .semibold)).foregroundStyle(p.text).lineLimit(1)
                        if !isMediaAttachment && filePath.contains("/") { Text(filePath).font(AppFont.font(.caption, design: .monospaced)).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle) }
                    }
                    Spacer(minLength: 8)
                    if compact {
                        HStack(spacing: 8) {
                            if let onToggleFullscreen {
                                Button {
                                    actionFeedback += 1
                                    onToggleFullscreen()
                                } label: { Image(systemName: "arrow.up.left.and.arrow.down.right").font(AppFont.font(.body, weight: .semibold)) }
                                .buttonStyle(.bordered).controlSize(platformControlSize).accessibilityLabel(hub.t("fullscreen")).help(hub.t("fullscreen"))
                            }
                            if !isMediaAttachment {
                                Button {
                                    actionFeedback += 1
                                    onQuotePath(filePath)
                                } label: { Image(systemName: "quote.bubble").font(AppFont.font(.body, weight: .semibold)) }
                                .buttonStyle(.bordered).controlSize(platformControlSize).accessibilityLabel(hub.t("insertToChat")).help(hub.t("insertToChat"))
                            }
                            Menu {
                                if !isMediaAttachment {
                                    Button {
                                        Task { await togglePinCurrentFile() }
                                    } label: {
                                        Label(
                                            hub.t(isCurrentFilePinned ? "unpinArtifact" : "pinToWorkspace"),
                                            systemImage: isCurrentFilePinned ? "pin.slash" : "pin"
                                        )
                                    }
                                }
                                Button {
                                    Task { await downloadAndPreview() }
                                } label: { Label(hub.t("openQuickLook"), systemImage: "square.and.arrow.up") }.disabled(downloading)
                                Button {
                                    actionFeedback += 1
                                    Task { await loadFile() }
                                } label: { Label(hub.t("refreshFiles"), systemImage: "arrow.clockwise") }
                            } label: {
                                HubLoadingLabel(loading: downloading) { Image(systemName: "ellipsis.circle").font(AppFont.font(.body, weight: .semibold)) }
                            }
                            .buttonStyle(.bordered).controlSize(platformControlSize).accessibilityLabel(hub.t("moreActions")).help(hub.t("moreActions"))
                        }
                    } else {
                        if !isMediaAttachment {
                            Button {
                                Task { await togglePinCurrentFile() }
                            } label: {
                                Image(systemName: isCurrentFilePinned ? "pin.fill" : "pin")
                                    .font(AppFont.font(.body, weight: .semibold))
                            }
                            .buttonStyle(.bordered).controlSize(platformControlSize)
                            .accessibilityLabel(hub.t(isCurrentFilePinned ? "unpinArtifact" : "pinToWorkspace"))
                            .help(hub.t(isCurrentFilePinned ? "unpinArtifact" : "pinToWorkspace"))
                            Button {
                                actionFeedback += 1
                                onQuotePath(filePath)
                            } label: {
                                if inWideStage { Label(hub.t("insertToChat"), systemImage: "quote.bubble").font(AppFont.font(.secondary, weight: .semibold)).lineLimit(1) } else { Image(systemName: "quote.bubble").font(AppFont.font(.body, weight: .semibold)) }
                            }
                            .buttonStyle(.bordered).controlSize(platformControlSize).fixedSize().accessibilityLabel(hub.t("insertToChat")).help(hub.t("insertToChat"))
                        }
                        Button {
                            Task { await downloadAndPreview() }
                        } label: {
                            HubLoadingLabel(loading: downloading) { Image(systemName: "square.and.arrow.up").font(AppFont.font(.body, weight: .semibold)) }
                        }
                        .buttonStyle(.bordered).controlSize(platformControlSize).disabled(downloading).accessibilityLabel(hub.t("openQuickLook"))
                        .help(hub.t("openQuickLook"))
                        Button {
                            actionFeedback += 1
                            Task { await loadFile() }
                        } label: { Image(systemName: "arrow.clockwise").font(AppFont.font(.body, weight: .semibold)) }
                        .buttonStyle(.bordered).controlSize(platformControlSize).accessibilityLabel(hub.t("refreshFiles")).help(hub.t("refreshFiles"))
                        if let onToggleFullscreen {
                            Button {
                                actionFeedback += 1
                                onToggleFullscreen()
                            } label: { Image(systemName: "arrow.up.left.and.arrow.down.right").font(AppFont.font(.body, weight: .semibold)) }
                            .buttonStyle(.bordered).controlSize(platformControlSize).accessibilityLabel(hub.t("fullscreen")).help(hub.t("fullscreen"))
                        }
                    }
                }.padding(.horizontal, 16).padding(.vertical, 12).overlay(alignment: .bottom) { Rectangle().fill(p.s2).frame(height: 0.5) }
            }
            if !toastMsg.isEmpty { StatusText(text: toastMsg, error: false).padding(.horizontal, 16).padding(.vertical, 8) }
            if loading { Spacer(); ProgressView(); Spacer() } else if !err.isEmpty {
                HubEmptyState(hub.t("workspaceFiles"), systemImage: "exclamationmark.triangle", description: err) {
                    Button(hub.t("retry")) {
                        Task { await loadFile() }
                    }
                    .buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground().controlSize(platformControlSize)
                }.frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if let doc = preview {
                RichFilePreviewContent(
                    botId: botId,
                    filePath: filePath,
                    doc: doc,
                    imageURL: imageURL,
                    mediaURL: mediaURL,
                    pdfLocalURL: pdfLocalURL,
                    loadingFull: loadingFull,
                    downloading: downloading,
                    onLoadFullFile: { Task { await loadFullFile() } },
                    onDownloadAndPreview: { Task { await downloadAndPreview() } },
                    onRefresh: { Task { await loadFile() } },
                    onToast: { msg in toastMsg = msg }
                )
            }
        }
        cardContent
            .frame(maxWidth: .infinity, maxHeight: .infinity).background(inWideStage ? p.card : p.page).sensoryFeedback(.selection, trigger: actionFeedback)
            .overlay(alignment: .topTrailing) {
                if isFullscreen, let onToggleFullscreen {
                    Button {
                        actionFeedback += 1
                        onToggleFullscreen()
                    } label: { Image(systemName: "arrow.down.right.and.arrow.up.left").font(AppFont.font(.body, weight: .semibold)) }
                    .buttonStyle(.bordered).buttonBorderShape(.circle).controlSize(platformControlSize)
                    .accessibilityLabel(hub.t("deskExitFullscreen")).help(hub.t("deskExitFullscreen"))
                    .padding(12)
                }
            }
            .task(id: "\(botId)|\(filePath)|\(cleanMediaAttachmentURL)") {
                preview = nil; imageURL = nil; mediaURL = nil; pdfLocalURL = nil; toastMsg = ""; err = ""
                await loadFile()
            }.quickLookPreview($quickLookURL)
    }
    private func loadFile() async {
        if isMediaAttachment {
            seq += 1
            let cur = seq
            loading = true
            err = ""
            imageURL = nil
            mediaURL = nil
            pdfLocalURL = nil
            do {
                if isXlsxMediaAttachment {
                    let doc = try await hub.readMediaPreview(mediaURL: cleanMediaAttachmentURL, name: displayTitle, full: false)
                    guard cur == seq, !Task.isCancelled else { return }
                    preview = doc
                } else {
                    let data = try await hub.fetchMediaData(cleanMediaAttachmentURL)
                    guard cur == seq, !Task.isCancelled else { return }
                    let text = String(data: data, encoding: .utf8) ?? String(decoding: data, as: UTF8.self)
                    let name = displayTitle.isEmpty ? "preview.html" : displayTitle
                    let inferredKind = SyntaxHighlighter.inferPreviewKind(kind: "", path: name, name: name, mimeType: "text/html")
                    preview = WorkspaceFileContent(botId: botId, path: name, name: name, size: Int64(data.count), modTime: "", mimeType: inferredKind == "html" ? "text/html; charset=utf-8" : "text/plain; charset=utf-8", kind: inferredKind, language: nil, content: text, truncated: false)
                }
            } catch is CancellationError {
                return
            } catch let urlErr as URLError where urlErr.code == .cancelled {
                return
            } catch {
                guard cur == seq, !Task.isCancelled else { return }
                preview = nil
                err = errText(error, hub.t("downloadFailed"))
            }
            if cur == seq, !Task.isCancelled { loading = false }
            return
        }
        guard !botId.isEmpty, !filePath.isEmpty else { loading = false; return }
        seq += 1
        let cur = seq
        loading = true
        err = ""
        imageURL = nil
        mediaURL = nil
        pdfLocalURL = nil
        do {
            let doc = try await hub.readWorkspaceFile(botId: botId, path: filePath)
            guard cur == seq, !Task.isCancelled else { return }
            preview = doc
            let kind = SyntaxHighlighter.inferPreviewKind(
                kind: doc.kind,
                path: doc.path.isEmpty ? filePath : doc.path,
                name: doc.name,
                mimeType: doc.mimeType
            )
            if kind == "image" {
                let url = try await hub.workspaceFileImageURL(botId: botId, path: filePath)
                guard cur == seq, !Task.isCancelled else { return }
                imageURL = url
            } else if kind == "audio" || kind == "video" {
                let url = try await hub.workspaceFileRawURL(botId: botId, path: filePath, download: false)
                guard cur == seq, !Task.isCancelled else { return }
                mediaURL = url
            } else if kind == "pdf" {
                let name = doc.name.isEmpty ? (filePath as NSString).lastPathComponent : doc.name
                let local = try await hub.downloadWorkspaceFileToTemp(botId: botId, path: filePath, fileName: name)
                guard cur == seq, !Task.isCancelled else { return }
                pdfLocalURL = local
            }
        } catch is CancellationError {
            return
        } catch let urlErr as URLError where urlErr.code == .cancelled {
            return
        } catch {
            guard cur == seq, !Task.isCancelled else { return }
            let msg = error.localizedDescription
            if let onOpenDir, msg.localizedCaseInsensitiveContains("path is a directory") {
                onOpenDir(filePath)
                return
            }
            preview = nil
            err = msg
        }
        if cur == seq, !Task.isCancelled { loading = false }
    }
    private func loadFullFile() async {
        guard !loadingFull else { return }
        let cur = seq
        loadingFull = true
        defer { loadingFull = false }
        do {
            if isMediaAttachment && isXlsxMediaAttachment {
                let doc = try await hub.readMediaPreview(mediaURL: cleanMediaAttachmentURL, name: displayTitle, full: true)
                guard cur == seq, !Task.isCancelled else { return }
                preview = doc
                return
            }
            guard !botId.isEmpty, !filePath.isEmpty else { return }
            let doc = try await hub.readWorkspaceFile(botId: botId, path: filePath, maxBytes: 4 * 1024 * 1024)
            guard cur == seq, !Task.isCancelled else { return }
            preview = doc
        } catch {
            guard cur == seq, !Task.isCancelled else { return }
            toastMsg = error.localizedDescription
        }
    }
    private func togglePinCurrentFile() async {
        guard !botId.isEmpty, !filePath.isEmpty else { return }
        actionFeedback += 1
        do {
            if isCurrentFilePinned {
                try await hub.unpinArtifact(botId: botId, path: filePath)
                toastMsg = hub.t("artifactUnpinned")
            } else {
                _ = try await hub.pinArtifact(botId: botId, path: filePath, title: displayTitle)
                toastMsg = hub.t("artifactPinned")
            }
        } catch {
            toastMsg = errText(error, hub.t("opFailed"))
        }
    }
    private func downloadAndPreview() async {
        downloading = true
        defer { downloading = false }
        let name = preview?.name ?? (displayTitle.isEmpty ? (filePath as NSString).lastPathComponent : displayTitle)
        do {
            if isMediaAttachment {
                let data = try await hub.fetchMediaData(cleanMediaAttachmentURL)
                let rawId = cleanMediaAttachmentURL.split(separator: "?", maxSplits: 1).first.map(String.init) ?? cleanMediaAttachmentURL
                let safeId = sanitizeTempFileName((rawId as NSString).lastPathComponent, fallback: UUID().uuidString)
                let fname = sanitizeTempFileName(name, fallback: safeId)
                let dir = FileManager.default.temporaryDirectory.appendingPathComponent("pebble-files-\(safeId)", isDirectory: true)
                try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
                let dst = dir.appendingPathComponent(fname, isDirectory: false)
                guard dst.standardizedFileURL.path.hasPrefix(dir.standardizedFileURL.path + "/") else { throw HubError(message: hub.t("downloadFailed")) }
                try data.write(to: dst, options: .atomic)
                quickLookURL = dst
            } else {
                quickLookURL = try await hub.downloadWorkspaceFileToTemp(botId: botId, path: filePath, fileName: name)
            }
        } catch {
            toastMsg = errText(error, hub.t("downloadFailed"))
        }
    }
    private func formatByteSize(_ bytes: Int64) -> String { fastFormatByteCount(bytes) }
}
