import SwiftUI

enum TextAttachmentPreviewMode {
    case staged(
        PendingAttachment,
        currentDraftLength: Int,
        onRevert: () -> Void,
        onRemove: () -> Void
    )
    case sent(
        MessageMedia,
        onDownloadOrShare: (() -> Void)? = nil
    )
}

struct TextAttachmentPreviewSheet: View {
    private enum ViewMode: Hashable {
        case rendered
        case source
    }

    private struct SentLoadKey: Equatable {
        let url: String
        let reloadSeq: Int
    }

    @Environment(\.dismiss) private var dismiss
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    let mode: TextAttachmentPreviewMode

    @State private var viewMode: ViewMode = .rendered
    @State private var loadedText: String = ""
    @State private var loadedRawData: Data? = nil
    @State private var loading = false
    @State private var loadError: String? = nil
    @State private var reloadSeq = 0
    @State private var copied = false
    @State private var copyFeedbackSeq = 0
    @State private var showRevertTooLongWarning = false
    @State private var exporting = false
    @State private var exportError = ""
    @State private var shareItem: HubExportedFileItem? = nil

    private var displayName: String {
        switch mode {
        case let .staged(att, _, _, _):
            let n = att.name.trimmingCharacters(in: .whitespacesAndNewlines)
            return n.isEmpty ? hub.t("attachmentPreview") : n
        case let .sent(media, _):
            let n = (media.name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return n.isEmpty ? media.id : n
        }
    }

    private var isMarkdown: Bool {
        switch mode {
        case let .staged(att, _, _, _):
            return att.isMarkdownAttachment
        case let .sent(media, _):
            return media.isMarkdownAttachment
        }
    }

    private var formatBadge: String {
        if isMarkdown { return PastedTextFormat.markdown.badgeLabel }
        let ext = (displayName as NSString).pathExtension.trimmingCharacters(in: .whitespacesAndNewlines).uppercased()
        if !ext.isEmpty && ext.count <= 6 {
            return ext
        }
        return PastedTextFormat.plainText.badgeLabel
    }

    private var stagedRawText: String? {
        guard case let .staged(att, _, _, _) = mode else { return nil }
        if let pasted = att.pastedText { return pasted }
        if let data = att.uploadData {
            return String(data: data, encoding: .utf8) ?? String(decoding: data, as: UTF8.self)
        }
        return nil
    }

    private var activeFullText: String {
        switch mode {
        case .staged:
            return stagedRawText ?? ""
        case .sent:
            return loadedText
        }
    }

    private var activeCharCount: Int {
        switch mode {
        case let .staged(att, _, _, _):
            if let c = att.charCount, c >= 0 { return c }
            return activeFullText.count
        case .sent:
            return loadedText.count
        }
    }

    private var activeLineCount: Int {
        switch mode {
        case let .staged(att, _, _, _):
            if let l = att.lineCount, l >= 0 { return l }
            return PastedTextAttachmentPolicy.countTextLines(activeFullText)
        case .sent:
            return PastedTextAttachmentPolicy.countTextLines(loadedText)
        }
    }

    private var sentLoadKey: SentLoadKey? {
        guard case let .sent(media, _) = mode else { return nil }
        return SentLoadKey(url: media.url, reloadSeq: reloadSeq)
    }

    private var revertCombinedCharCount: Int {
        guard case let .staged(_, currentDraftLength, _, _) = mode else { return 0 }
        return max(0, currentDraftLength) + activeCharCount
    }

    private var canShowRevertButton: Bool {
        guard case let .staged(att, _, _, _) = mode else { return false }
        return att.pastedText != nil && !(att.pastedText ?? "").isEmpty
    }

    var body: some View {
        let fullText = activeFullText
        let slice = PastedTextAttachmentPolicy.previewSlice(fullText)
        let charCount = activeCharCount
        let lineCount = activeLineCount
        let effectiveMode: ViewMode = isMarkdown ? viewMode : .source

        HubSheetScaffold(
            title: displayName,
            closeTitle: hub.t("close"),
            onClose: { dismiss() }
        ) {
            VStack(spacing: 0) {
                headerMetaBar(fullText: fullText, charCount: charCount, lineCount: lineCount)

                if slice.isTruncated && !loading && loadError == nil {
                    truncationBanner(totalChars: slice.totalChars)
                }

                if showRevertTooLongWarning {
                    revertTooLongBanner
                }

                if !exportError.isEmpty {
                    HStack(spacing: 8) {
                        Image(systemName: "exclamationmark.triangle.fill")
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.danger)
                            .accessibilityHidden(true)
                        Text(exportError)
                            .font(AppFont.font(.caption))
                            .foregroundStyle(p.danger)
                            .lineLimit(2)
                        Spacer(minLength: 4)
                    }
                    .padding(.horizontal, 16)
                    .padding(.vertical, 8)
                    .background(p.pink)
                }

                Group {
                    if loading {
                        VStack(spacing: 10) {
                            ProgressView().controlSize(platformProgressControlSize)
                            Text(hub.t("loading"))
                                .font(AppFont.font(.secondary))
                                .foregroundStyle(p.mute)
                        }
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                    } else if let err = loadError {
                        HubEmptyState(
                            displayName,
                            systemImage: "doc.text",
                            description: err
                        ) {
                            Button(hub.t("retry")) {
                                reloadSeq += 1
                            }
                            .buttonStyle(.borderedProminent)
                            .tint(p.accent)
                            .hubProminentForeground()
                            .controlSize(platformControlSize)
                        }
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                    } else if effectiveMode == .rendered {
                        ScrollView {
                            MarkdownText(text: slice.text)
                                .frame(maxWidth: .infinity, alignment: .leading)
                                .padding(16)
                        }
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                    } else {
                        HubFreeSelectTextView(
                            text: slice.text,
                            selectedText: .constant(""),
                            monospaced: true
                        )
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                    }
                }

                footerActionBar
            }
            .background(p.page)
        }
        .hubSheetFrame(width: 680, height: 560)
        .hubFileShareSheet($shareItem)
        .sensoryFeedback(.success, trigger: copyFeedbackSeq)
        .onAppear {
            viewMode = isMarkdown ? .rendered : .source
        }
        .task(id: sentLoadKey) {
            await loadSentAttachmentIfNeeded()
        }
    }

    @ViewBuilder
    private func headerMetaBar(fullText: String, charCount: Int, lineCount: Int) -> some View {
        let metaString = hub.t("attachmentTextMeta", [
            "chars": formatNumber(charCount),
            "lines": formatNumber(lineCount)
        ])
        VStack(spacing: 8) {
            HStack(spacing: 8) {
                Text(formatBadge)
                    .font(AppFont.font(.caption, weight: .semibold, design: .monospaced))
                    .foregroundStyle(isMarkdown ? p.lilacInk : p.text2)
                    .padding(.horizontal, 7)
                    .padding(.vertical, 3)
                    .background(isMarkdown ? p.lilac : p.s1, in: RoundedRectangle(cornerRadius: 6, style: .continuous))
                    .fixedSize()

                if !loading && loadError == nil {
                    Text(metaString)
                        .font(AppFont.font(.caption))
                        .foregroundStyle(p.mute)
                        .lineLimit(1)
                        .minimumScaleFactor(0.85)
                }

                Spacer(minLength: 4)

                if isMarkdown && !compact {
                    HubSegmentedPicker(
                        selection: $viewMode,
                        options: [
                            (ViewMode.rendered, hub.t("previewRendered")),
                            (ViewMode.source, hub.t("previewSource"))
                        ],
                        compactFallback: .menu
                    )
                    .frame(maxWidth: 200)
                }

                Button {
                    copyContent(fullText)
                } label: {
                    Label(hub.t(copied ? "contentCopied" : "copyContent"), systemImage: copied ? "checkmark" : "doc.on.doc")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .lineLimit(1)
                        .minimumScaleFactor(0.85)
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(fullText.isEmpty || loading)
                .accessibilityLabel(hub.t(copied ? "contentCopied" : "copyContent"))
                .help(hub.t(copied ? "contentCopied" : "copyContent"))
            }

            if isMarkdown && compact {
                HubSegmentedPicker(
                    selection: $viewMode,
                    options: [
                        (ViewMode.rendered, hub.t("previewRendered")),
                        (ViewMode.source, hub.t("previewSource"))
                    ],
                    compactFallback: .menu
                )
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
        .overlay(alignment: .bottom) {
            Rectangle().fill(p.s2).frame(height: 0.5)
        }
    }

    @ViewBuilder
    private func truncationBanner(totalChars: Int) -> some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: "info.circle")
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.busyInk)
                .accessibilityHidden(true)
            Text(hub.t("attachmentPreviewTruncated", [
                "shown": formatNumber(PastedTextAttachmentPolicy.maxTextPreviewChars),
                "total": formatNumber(totalChars)
            ]))
            .font(AppFont.font(.caption))
            .foregroundStyle(p.text2)
            .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
        .background(p.s1)
        .overlay(alignment: .bottom) {
            Rectangle().fill(p.s2).frame(height: 0.5)
        }
    }

    @ViewBuilder
    private var revertTooLongBanner: some View {
        HStack(alignment: .top, spacing: 8) {
            Image(systemName: "exclamationmark.triangle.fill")
                .font(AppFont.font(.secondary))
                .foregroundStyle(p.busyInk)
                .accessibilityHidden(true)
            Text(hub.t("attachmentRevertTooLong", [
                "count": formatNumber(revertCombinedCharCount),
                "limit": formatNumber(PastedTextAttachmentPolicy.composerRevertMaxChars)
            ]))
            .font(AppFont.font(.caption))
            .foregroundStyle(p.busyInk)
            .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 8)
        .background(p.busy.opacity(0.14))
        .overlay(alignment: .bottom) {
            Rectangle().fill(p.busy.opacity(0.35)).frame(height: 0.5)
        }
    }

    @ViewBuilder
    private var footerActionBar: some View {
        HStack(spacing: 10) {
            switch mode {
            case let .staged(_, _, _, onRemove):
                Button(role: .destructive) {
                    onRemove()
                } label: {
                    Label(hub.t("attachmentRemove"), systemImage: "trash")
                        .font(AppFont.font(.secondary, weight: .medium))
                        .lineLimit(1)
                        .minimumScaleFactor(0.85)
                }
                .buttonStyle(.bordered)
                .tint(p.danger)
                .controlSize(platformControlSize)

                Spacer(minLength: 8)

                if canShowRevertButton {
                    Button {
                        attemptRevert()
                    } label: {
                        Label(hub.t("attachmentRevertToText"), systemImage: "text.alignleft")
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .lineLimit(1)
                            .minimumScaleFactor(0.85)
                    }
                    .buttonStyle(.borderedProminent)
                    .tint(p.accent)
                    .hubProminentForeground()
                    .controlSize(platformControlSize)
                }

            case let .sent(_, onDownloadOrShare):
                Spacer(minLength: 8)

                Button {
                    if let onDownloadOrShare {
                        onDownloadOrShare()
                    } else {
                        exportOrShareSentFile()
                    }
                } label: {
                    HubLoadingLabel(loading: exporting) {
                        Label(hub.t("attachmentShareOrSave"), systemImage: "square.and.arrow.up")
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .lineLimit(1)
                            .minimumScaleFactor(0.85)
                    }
                }
                .buttonStyle(.bordered)
                .controlSize(platformControlSize)
                .disabled(exporting)
            }
        }
        .padding(.horizontal, 16)
        .padding(.vertical, 10)
        .overlay(alignment: .top) {
            Rectangle().fill(p.s2).frame(height: 0.5)
        }
    }

    private func formatNumber(_ value: Int) -> String {
        value.formatted(.number)
    }

    private func copyContent(_ text: String) {
        guard !text.isEmpty else { return }
        copyToClipboard(text)
        copied = true
        copyFeedbackSeq += 1
        Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(1600))
            copied = false
        }
    }

    private func attemptRevert() {
        guard case let .staged(_, currentDraftLength, onRevert, _) = mode else { return }
        if PastedTextAttachmentPolicy.canRevertPastedTextToDraft(
            pastedTextLength: activeCharCount,
            currentDraftLength: currentDraftLength
        ) {
            showRevertTooLongWarning = false
            onRevert()
        } else {
            showRevertTooLongWarning = true
        }
    }

    @MainActor
    private func loadSentAttachmentIfNeeded() async {
        guard case let .sent(media, _) = mode else { return }
        loading = true
        loadError = nil
        loadedText = ""
        loadedRawData = nil
        do {
            let data = try await hub.fetchMediaData(media.url)
            guard !Task.isCancelled else { return }
            loadedRawData = data
            loadedText = String(data: data, encoding: .utf8) ?? String(decoding: data, as: UTF8.self)
            loading = false
        } catch is CancellationError {
            return
        } catch let urlErr as URLError where urlErr.code == .cancelled {
            return
        } catch {
            guard !Task.isCancelled else { return }
            loading = false
            loadError = hub.t("attachmentLoadFailed")
        }
    }

    private func exportOrShareSentFile() {
        guard case let .sent(media, _) = mode, !exporting else { return }
        exporting = true
        exportError = ""
        Task {
            do {
                let data: Data
                if let cached = loadedRawData {
                    data = cached
                } else {
                    data = try await hub.fetchMediaData(media.url)
                }
                if let item = try hubExportOrPrepareFileShare(data: data, fileId: media.id, filename: displayName) {
                    shareItem = item
                }
            } catch {
                exportError = hub.t("downloadFailed")
            }
            exporting = false
        }
    }
}
