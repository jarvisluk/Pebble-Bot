import QuickLook
import SwiftUI

struct StageFilePreviewView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    var botId: String
    var filePath: String
    var inWideStage: Bool = false
    var onQuotePath: (String) -> Void
    var onOpenDir: ((String) -> Void)? = nil

    @State private var preview: WorkspaceFileContent?
    @State private var loading = false
    @State private var err = ""
    @State private var seq = 0
    @State private var imageURL: URL?
    @State private var quickLookURL: URL?
    @State private var downloading = false
    @State private var toastMsg = ""
    @State private var actionFeedback = 0

    var body: some View {
        let cardContent = VStack(spacing: 0) {
            HStack(spacing: 10) {
                VStack(alignment: .leading, spacing: 1) {
                    Text((filePath as NSString).lastPathComponent)
                        .font(AppFont.font(.cardTitle, weight: .semibold))
                        .foregroundStyle(p.text)
                        .lineLimit(1)
                    if filePath.contains("/") {
                        Text(filePath)
                            .font(AppFont.font(.caption, design: .monospaced))
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                            .truncationMode(.middle)
                    }
                }

                Spacer(minLength: 8)

                if compact {
                    HStack(spacing: 8) {
                        Button {
                            actionFeedback += 1
                            onQuotePath(filePath)
                        } label: {
                            Image(systemName: "quote.bubble")
                                .font(AppFont.font(.body, weight: .semibold))
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .accessibilityLabel(hub.t("insertToChat"))
                        .help(hub.t("insertToChat"))

                        Menu {
                            Button {
                                Task { await downloadAndPreview() }
                            } label: {
                                Label(hub.t("openQuickLook"), systemImage: "square.and.arrow.up")
                            }
                            .disabled(downloading)
                            Button {
                                actionFeedback += 1
                                Task { await loadFile() }
                            } label: {
                                Label(hub.t("refreshFiles"), systemImage: "arrow.clockwise")
                            }
                        } label: {
                            HubLoadingLabel(loading: downloading) {
                                Image(systemName: "ellipsis.circle")
                                    .font(AppFont.font(.body, weight: .semibold))
                            }
                        }
                        .buttonStyle(.bordered)
                        .controlSize(platformControlSize)
                        .accessibilityLabel(hub.t("moreActions"))
                        .help(hub.t("moreActions"))
                    }
                } else {
                    Button {
                        actionFeedback += 1
                        onQuotePath(filePath)
                    } label: {
                        if inWideStage {
                            Label(hub.t("insertToChat"), systemImage: "quote.bubble")
                                .font(AppFont.font(.secondary, weight: .semibold))
                                .lineLimit(1)
                        } else {
                            Image(systemName: "quote.bubble")
                                .font(AppFont.font(.body, weight: .semibold))
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .fixedSize()
                    .accessibilityLabel(hub.t("insertToChat"))
                    .help(hub.t("insertToChat"))

                    Button {
                        Task { await downloadAndPreview() }
                    } label: {
                        HubLoadingLabel(loading: downloading) {
                            Image(systemName: "square.and.arrow.up")
                                .font(AppFont.font(.body, weight: .semibold))
                        }
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .disabled(downloading)
                    .accessibilityLabel(hub.t("openQuickLook"))
                    .help(hub.t("openQuickLook"))

                    Button {
                        actionFeedback += 1
                        Task { await loadFile() }
                    } label: {
                        Image(systemName: "arrow.clockwise")
                            .font(AppFont.font(.body, weight: .semibold))
                    }
                    .buttonStyle(.bordered)
                    .controlSize(platformControlSize)
                    .accessibilityLabel(hub.t("refreshFiles"))
                    .help(hub.t("refreshFiles"))
                }
            }
            .padding(.horizontal, 16)
            .padding(.vertical, 12)
            .overlay(alignment: .bottom) {
                Rectangle().fill(p.s2).frame(height: 0.5)
            }

            if !toastMsg.isEmpty {
                StatusText(text: toastMsg, error: false)
                    .padding(.horizontal, 16)
                    .padding(.vertical, 8)
            }

            if loading {
                Spacer()
                ProgressView()
                Spacer()
            } else if !err.isEmpty {
                ContentUnavailableView {
                    Label(hub.t("workspaceFiles"), systemImage: "exclamationmark.triangle")
                } description: {
                    Text(err)
                } actions: {
                    Button(hub.t("retry")) {
                        Task { await loadFile() }
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground()
                    .controlSize(platformControlSize)
                }
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if let doc = preview {
                ScrollView {
                    VStack(alignment: .leading, spacing: 12) {
                        if doc.truncated == true {
                            Text(hub.t("fileTruncatedHint", ["size": formatByteSize(Int64(doc.content?.utf8.count ?? 0))]))
                                .font(AppFont.font(.secondary))
                                .padding(10)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .background(p.s1, in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                        }

                        if doc.kind == "image", let url = imageURL {
                            AsyncImage(url: url) { phase in
                                switch phase {
                                case let .success(img):
                                    img.resizable().scaledToFit()
                                        .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                                case .failure:
                                    Text(hub.t("downloadFailed")).foregroundStyle(p.pinkInk)
                                default:
                                    ProgressView().frame(maxWidth: .infinity, minHeight: 160)
                                }
                            }
                        } else if doc.kind == "markdown" {
                            MarkdownText(text: doc.content ?? "")
                                .hubMarkdownFileLinks(botId: botId, currentFilePath: doc.path.isEmpty ? filePath : doc.path)
                        } else if doc.kind == "text" {
                            Text(doc.content ?? "")
                                .font(AppFont.font(.secondary, design: .monospaced))
                                .textSelection(.enabled)
                                .frame(maxWidth: .infinity, alignment: .leading)
                        } else {
                            VStack(spacing: 12) {
                                Image(systemName: "doc.zipper")
                                    .font(AppFont.font(.hero))
                                    .foregroundStyle(.secondary)
                                Text(doc.name)
                                    .font(AppFont.font(.title, weight: .bold))
                                Text("\(doc.mimeType) · \(formatByteSize(doc.size))")
                                    .font(AppFont.font(.caption, design: .monospaced))
                                    .foregroundStyle(.secondary)
                                Text(hub.t("binaryFileHint"))
                                    .font(AppFont.font(.secondary))
                                    .foregroundStyle(.secondary)
                                    .multilineTextAlignment(.center)
                                Button(hub.t("openQuickLook")) {
                                    Task { await downloadAndPreview() }
                                }
                                .buttonStyle(.borderedProminent)
                                .tint(p.accent)
                                .hubProminentForeground()
                                .controlSize(platformControlSize)
                            }
                            .frame(maxWidth: .infinity)
                            .padding(.vertical, 32)
                        }
                    }
                    .padding(16)
                }
                .scrollDismissesKeyboard(.interactively)
                .refreshable {
                    await loadFile()
                }
            }
        }

        cardContent
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .background(inWideStage ? p.card : p.page)
            .sensoryFeedback(.selection, trigger: actionFeedback)
            .task(id: "\(botId)|\(filePath)") {
                preview = nil
                imageURL = nil
                toastMsg = ""
                err = ""
                await loadFile()
            }
        .quickLookPreview($quickLookURL)
    }

    private func loadFile() async {
        guard !botId.isEmpty, !filePath.isEmpty else {
            loading = false
            return
        }
        seq += 1
        let cur = seq
        loading = true
        err = ""
        imageURL = nil
        do {
            let doc = try await hub.readWorkspaceFile(botId: botId, path: filePath)
            guard cur == seq, !Task.isCancelled else { return }
            preview = doc
            if doc.kind == "image" {
                let url = try await hub.workspaceFileImageURL(botId: botId, path: filePath)
                guard cur == seq, !Task.isCancelled else { return }
                imageURL = url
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
        if cur == seq, !Task.isCancelled {
            loading = false
        }
    }

    private func downloadAndPreview() async {
        downloading = true
        defer { downloading = false }
        let name = preview?.name ?? (filePath as NSString).lastPathComponent
        do {
            quickLookURL = try await hub.downloadWorkspaceFileToTemp(botId: botId, path: filePath, fileName: name)
        } catch {
            toastMsg = error.localizedDescription
        }
    }

    private func formatByteSize(_ bytes: Int64) -> String {
        ByteCountFormatter.string(fromByteCount: bytes, countStyle: .file)
    }
}
