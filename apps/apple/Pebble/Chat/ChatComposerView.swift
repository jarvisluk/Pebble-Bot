import SwiftUI
#if os(iOS)
import PhotosUI
#endif
import UniformTypeIdentifiers

/// 独立输入框与联想状态容器，避免打字时触发聊天记录区重建。
struct ChatComposerView: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    @Environment(\.hubCompact) private var compact

    var botId: String
    var name: String
    var isBusy: Bool
    var inDesktopSidebar: Bool
    var pal: (accent: Color, text: Color, soft: Color)
    var commands: [SlashCommandItem]
    var pendingDrop: (seq: Int, urls: [URL])?
    @Binding var sendErr: String
    var runtimeOverride: ChatRuntimeOverride? = nil
    var placeholderOverride: String? = nil
    var openSettingsTrigger: Int = 0
    var onCustomSend: ((String, [String]) async throws -> Void)? = nil
    var onCustomStop: (() async throws -> Void)? = nil
    var onCustomUpdateRuntime: (([String: Any]) async throws -> Void)? = nil

    @State private var input = ""
    @State private var sending = false
    @State private var mentions: [MentionCandidate] = []
    @State private var mentionTask: Task<Void, Never>?
    @State private var acDismissed = false
    @State private var pendingAttachments: [PendingAttachment] = []
    @State private var showPhotoPicker = false
    #if os(iOS)
    @State private var selectedPhotoItems: [PhotosPickerItem] = []
    #endif
    @State private var showFileImporter = false
    @State private var showChatSettings = false
    @State private var composerDropTargeted = false
    @State private var clipboardHasAttachments = false
    @FocusState private var focused: Bool

    private var currentBot: BotStatus? {
        hub.bots.first(where: { $0.id == botId })
    }

    private var effectiveHarnessId: String {
        let ovHarness = (runtimeOverride?.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !ovHarness.isEmpty { return ovHarness }
        let botHarness = (currentBot?.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return botHarness.isEmpty
            ? (hub.settings?.defaultHarness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            : botHarness
    }

    private var effectiveRawModel: String {
        if let ov = runtimeOverride {
            let explicit = (ov.modelInherited ? "" : (ov.model ?? "")).trimmingCharacters(in: .whitespacesAndNewlines)
            if !explicit.isEmpty { return explicit }
            let inherited = (ov.model ?? currentBot?.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !inherited.isEmpty { return inherited }
            return resolveHarnessDefaultModel(effectiveHarnessId, settings: hub.settings)
        }
        guard let bot = currentBot else { return "" }
        return resolveEffectiveBotModel(bot, settings: hub.settings)
    }

    private var compactModelDisplay: (label: String, thinkingLevel: String?) {
        let fallback = hub.t("defaultModelLabel")
        guard currentBot != nil || runtimeOverride != nil else { return (fallback, nil) }
        return splitCompactModelDisplay(
            effectiveRawModel,
            catalogModels: hub.models[effectiveHarnessId],
            displayNames: hub.modelNames[effectiveHarnessId],
            fallback: fallback
        )
    }

    private var ringFillState: ContextFillState? {
        guard runtimeOverride == nil, currentBot != nil else { return nil }
        guard hub.showContextStatsInChat(for: botId) else { return nil }
        return computeContextFillState(
            session: currentBot?.session,
            fallbackWindowTokens: hub.effectiveContextWindowTokens(for: botId)
        )
    }

    private var showStop: Bool {
        isBusy
            && input.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            && pendingAttachments.isEmpty
    }

    private var slashQuery: String? {
        guard !acDismissed, input.hasPrefix("/") else { return nil }
        let rest = String(input.dropFirst())
        if rest.contains(where: { $0.isWhitespace }) { return nil }
        return rest
    }

    private var filteredCommands: [SlashCommandItem] {
        guard let q = slashQuery?.lowercased() else { return [] }
        if q.isEmpty { return commands }
        return commands.filter {
            $0.name.lowercased().contains(q) || ($0.description?.lowercased().contains(q) ?? false)
        }
    }

    private var activeMentionRange: (range: Range<String.Index>, query: String)? {
        guard !acDismissed, slashQuery == nil else { return nil }
        guard let atIdx = input.lastIndex(of: "@") else { return nil }
        if atIdx != input.startIndex {
            let prev = input[input.index(before: atIdx)]
            if !prev.isWhitespace { return nil }
        }
        let after = input[input.index(after: atIdx)...]
        if after.contains(where: { $0.isWhitespace }) { return nil }
        return (atIdx..<input.endIndex, String(after))
    }

    var body: some View {
        let readyMediaIds = pendingAttachments.compactMap { (!$0.uploading && $0.error == nil) ? $0.media?.id : nil }
        let hasUploading = pendingAttachments.contains { $0.uploading }
        let hasText = !input.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        let hasContent = hasText || !readyMediaIds.isEmpty
        let showSlashAC = slashQuery != nil && !filteredCommands.isEmpty
        let showMentionAC = activeMentionRange != nil && !mentions.isEmpty

        VStack(spacing: 8) {
            if showSlashAC || showMentionAC {
                ScrollView {
                    LazyVStack(spacing: 2) {
                        if showSlashAC {
                            ForEach(filteredCommands.prefix(12)) { cmd in
                                Button {
                                    let immediate: Set<String> = ["status", "bots", "reset", "compact", "clear", "cost", "context"]
                                    acDismissed = true
                                    input = (immediate.contains(cmd.name) && (cmd.argumentHint ?? "").isEmpty) ? "/\(cmd.name)" : "/\(cmd.name) "
                                    focused = true
                                } label: {
                                    HStack(spacing: 10) {
                                        VStack(alignment: .leading, spacing: 2) {
                                            Text("/\(cmd.name)" + ((cmd.argumentHint ?? "").isEmpty ? "" : " \(cmd.argumentHint!)"))
                                                .font(.system(size: AppFont.body, weight: .medium, design: .monospaced))
                                                .foregroundStyle(p.text)
                                            if let d = cmd.description, !d.isEmpty {
                                                Text(d).font(.system(size: AppFont.caption)).foregroundStyle(p.mute).lineLimit(1)
                                            }
                                        }
                                        Spacer()
                                        Text(sourceLabel(cmd.source))
                                            .font(.system(size: AppFont.caption, weight: .semibold))
                                            .foregroundStyle(p.text2)
                                            .padding(.horizontal, 8).padding(.vertical, 3)
                                            .background(p.s1, in: Capsule())
                                    }
                                    .padding(.horizontal, 12).padding(.vertical, 8)
                                }
                                .buttonStyle(.plain)
                            }
                        } else if let mRange = activeMentionRange {
                            ForEach(mentions.prefix(12)) { item in
                                Button {
                                    acDismissed = true
                                    input.replaceSubrange(mRange.range, with: "@\(item.value) ")
                                    focused = true
                                } label: {
                                    HStack(spacing: 10) {
                                        VStack(alignment: .leading, spacing: 2) {
                                            Text(item.kind == "file" ? item.value : "@\(item.value)")
                                                .font(.system(size: AppFont.body, weight: .medium, design: .monospaced))
                                                .foregroundStyle(p.text)
                                                .lineLimit(1)
                                            if let d = item.description, !d.isEmpty, d != item.value {
                                                Text(d).font(.system(size: AppFont.caption)).foregroundStyle(p.mute).lineLimit(1)
                                            }
                                        }
                                        Spacer()
                                        Text(mentionLabel(item.kind))
                                            .font(.system(size: AppFont.caption, weight: .semibold))
                                            .foregroundStyle(p.text2)
                                            .padding(.horizontal, 8).padding(.vertical, 3)
                                            .background(p.s1, in: Capsule())
                                    }
                                    .padding(.horizontal, 12).padding(.vertical, 8)
                                }
                                .buttonStyle(.plain)
                            }
                        }
                    }
                    .padding(6)
                }
                .frame(maxHeight: 220)
                .background(p.card, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                .shadow(color: .black.opacity(0.12), radius: 12, y: 4)
            }

            if !pendingAttachments.isEmpty {
                let imageIds = pendingAttachments.filter(\.isImage).map(\.id)
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 8) {
                        ForEach(pendingAttachments) { att in
                            let imgIdx = att.isImage ? ((imageIds.firstIndex(of: att.id) ?? -1) + 1) : 0
                            ZStack(alignment: .topTrailing) {
                                Group {
                                    if att.isImage, let img = att.previewImage {
                                        ZStack(alignment: .bottomLeading) {
                                            Image(platform: img)
                                                .resizable()
                                                .scaledToFill()
                                                .frame(width: 52, height: 52)
                                                .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                                                .overlay {
                                                    if att.uploading {
                                                        ProgressView().controlSize(.mini)
                                                    }
                                                }
                                            if imgIdx > 0 {
                                                Text("#\(imgIdx)")
                                                    .font(.system(size: AppFont.caption, weight: .semibold))
                                                    .foregroundStyle(Color.white)
                                                    .padding(.horizontal, 4)
                                                    .padding(.vertical, 1)
                                                    .background(Color.black.opacity(0.64), in: RoundedRectangle(cornerRadius: 5, style: .continuous))
                                                    .padding(3)
                                            }
                                        }
                                    } else {
                                        HStack(spacing: 6) {
                                            Image(systemName: "doc")
                                                .font(.system(size: AppFont.secondary))
                                                .foregroundStyle(p.text2)
                                            Text(att.name)
                                                .font(.system(size: AppFont.secondary))
                                                .foregroundStyle(p.text)
                                                .lineLimit(1)
                                            if att.uploading {
                                                ProgressView().controlSize(.mini)
                                            }
                                        }
                                        .padding(.horizontal, 10).padding(.vertical, 8)
                                        .frame(maxWidth: 180)
                                        .background(p.card, in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                                    }
                                }
                                .overlay(
                                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                                        .stroke(att.error != nil ? p.danger : p.s2, lineWidth: 1)
                                )
                                Button {
                                    if imgIdx > 0 {
                                        input = removeImageTokenFromDraft(input, removedIndex: imgIdx)
                                    }
                                    pendingAttachments.removeAll { $0.id == att.id }
                                } label: {
                                    Image(systemName: "xmark.circle.fill")
                                        .font(.system(size: AppFont.cardTitle))
                                        .foregroundStyle(p.text, p.card)
                                }
                                .offset(x: 5, y: -5)
                            }
                            .padding(.top, 5)
                            .padding(.trailing, 5)
                        }
                    }
                }
            }

            composerInputBar(hasContent: hasContent, hasUploading: hasUploading)
        }
        .frame(maxWidth: 840)
        .padding(.horizontal, inDesktopSidebar ? 12 : (compact ? 10 : 14))
        .padding(.top, inDesktopSidebar ? 8 : 6)
        .padding(.bottom, inDesktopSidebar ? 10 : 8)
        .frame(maxWidth: .infinity)
        .task(id: runtimeOverride?.id ?? botId) {
            pendingAttachments = []
            mentions = []
            acDismissed = false
            showChatSettings = false
        }
        .onChange(of: openSettingsTrigger) { _, n in
            if n > 0 {
                acDismissed = true
                showChatSettings = true
            }
        }
        .onChange(of: hub.pendingChatInsert?.seq, initial: true) { _, seq in
            guard onCustomSend == nil else { return }
            guard seq != nil, let insert = hub.pendingChatInsert, !insert.text.isEmpty else { return }
            if let targetBot = insert.botId, !targetBot.isEmpty, targetBot != botId { return }
            let needsSpace = !input.isEmpty && !(input.last?.isWhitespace ?? false)
            input += (needsSpace ? " " : "") + insert.text
            focused = true
            hub.consumePendingChatInsert(seq: insert.seq)
        }
        .onChange(of: pendingDrop?.seq) { _, _ in
            if let urls = pendingDrop?.urls {
                importFileURLs(urls)
            }
        }
        #if os(iOS)
        .photosPicker(isPresented: $showPhotoPicker, selection: $selectedPhotoItems, maxSelectionCount: 5, matching: .images)
        .onChange(of: selectedPhotoItems) { _, items in
            guard !items.isEmpty else { return }
            let picked = items
            selectedPhotoItems = []
            for (idx, item) in picked.enumerated() {
                Task {
                    if let data = try? await item.loadTransferable(type: Data.self) {
                        await uploadData(data: data, filename: "photo_\(Int(Date().timeIntervalSince1970))_\(idx).jpg", mimeType: "image/jpeg", isImage: true)
                    }
                }
            }
        }
        #endif
        .fileImporter(isPresented: $showFileImporter, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            guard case .success(let urls) = result else { return }
            importFileURLs(urls)
        }
    }

    @ViewBuilder
    private func composerInputBar(hasContent: Bool, hasUploading: Bool) -> some View {
        let effectiveHarness = effectiveHarnessId
        let botPerm = hub.clampPermissionMode(runtimeOverride?.permissionMode ?? currentBot?.permissionMode, harnessId: effectiveHarness)

        VStack(spacing: 6) {
            HubComposerTextView(
                text: $input,
                placeholder: placeholderOverride ?? hub.t("msgBotPh", ["name": name]),
                focus: $focused,
                canSubmit: { showStop || !hasUploading },
                onSubmit: {
                    if showStop {
                        interrupt()
                    } else {
                        submit()
                    }
                },
                onPasteAttachments: { urls, images, cursor in
                    if !urls.isEmpty { importFileURLs(urls) }
                    let ts = Int(Date().timeIntervalSince1970)
                    for (idx, data) in images.enumerated() {
                        let filename = "clipboard-\(ts)\(idx > 0 ? "-\(idx)" : "").png"
                        Task {
                            await uploadData(data: data, filename: filename, mimeType: "image/png", isImage: true, atOffset: idx == 0 ? cursor : nil)
                        }
                    }
                }
            )
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 16)
            .onChange(of: input) { _, v in
                    acDismissed = false
                    if v.count > 8000 { input = String(v.prefix(8000)) }
                    mentionTask?.cancel()
                    if let m = activeMentionRange {
                        let q = m.query
                        mentionTask = Task {
                            try? await Task.sleep(nanoseconds: 120_000_000)
                            guard !Task.isCancelled else { return }
                            if let items = try? await hub.fetchMentions(botId, query: q) {
                                await MainActor.run { mentions = items }
                            }
                        }
                    } else {
                        mentions = []
                    }
                }

            HStack(alignment: .center, spacing: 6) {
                #if os(iOS)
                Menu {
                    Button { showPhotoPicker = true } label: { Label(hub.t("photoLibrary"), systemImage: "photo") }
                    Button { showFileImporter = true } label: { Label(hub.t("chooseFile"), systemImage: "doc") }
                    if clipboardHasAttachments {
                        Button { pasteFromClipboard() } label: { Label(hub.t("pasteClipboard"), systemImage: "doc.on.clipboard") }
                    }
                } label: {
                    Image(systemName: "plus")
                        .font(.system(size: AppFont.cardTitle, weight: .semibold))
                        .frame(width: composerInlineActionSize, height: composerInlineActionSize)
                        .contentShape(Circle())
                }
                .composerInlineIconButton(onCard: inDesktopSidebar)
                .accessibilityLabel(hub.t("attachFile"))
                #else
                Menu {
                    Button { showFileImporter = true } label: { Label(hub.t("chooseFile"), systemImage: "doc") }
                    if clipboardHasAttachments {
                        Button { pasteFromClipboard() } label: { Label(hub.t("pasteClipboard"), systemImage: "doc.on.clipboard") }
                    }
                } label: {
                    Image(systemName: "plus")
                        .font(.system(size: AppFont.cardTitle, weight: .semibold))
                        .frame(width: composerInlineActionSize, height: composerInlineActionSize)
                        .contentShape(Circle())
                }
                .hubBorderlessMenu()
                .composerInlineIconButton(onCard: inDesktopSidebar)
                .help(hub.t("macChooseFileOrImage"))
                .accessibilityLabel(hub.t("attachFile"))
                #endif

                Spacer(minLength: 6)

                if let fill = ringFillState {
                    ContextRingButton(fill: fill, session: currentBot?.session, botId: botId, inSidebar: inDesktopSidebar)
                }

                Button {
                    showChatSettings = true
                } label: {
                    let display = compactModelDisplay
                    HStack(spacing: 6) {
                        if !effectiveHarness.isEmpty {
                            HarnessIconView(id: effectiveHarness, size: 16)
                        }
                        Text(display.label)
                            .font(.system(size: AppFont.secondary, weight: .medium))
                            .foregroundStyle(p.text)
                            .lineLimit(1)
                            .truncationMode(.tail)
                        if let lvl = display.thinkingLevel {
                            Text(hub.t("thinkingLevel_\(lvl)"))
                                .font(.system(size: AppFont.caption, weight: .medium))
                                .foregroundStyle(p.mute)
                                .fixedSize()
                        }
                        if botPerm == "plan" {
                            Text(hub.t("permMode_plan"))
                                .font(.system(size: AppFont.caption, weight: .medium))
                                .foregroundStyle(p.lilacInk)
                                .padding(.horizontal, 6)
                                .padding(.vertical, 2)
                                .background(p.lilac, in: Capsule())
                                .fixedSize()
                        }
                        Image(systemName: "chevron.down")
                            .font(.system(size: AppFont.caption, weight: .medium))
                            .foregroundStyle(p.mute)
                    }
                }
                .composerModelTriggerButton(onCard: inDesktopSidebar)
                .help(hub.t("chatSettings"))
                .accessibilityLabel(hub.t("chatSettings"))
                .accessibilityValue(compactModelDisplay.label)
                .accessibilityIdentifier("chat.composer.modelTrigger")
                .task(id: "\(effectiveHarness)|\(effectiveRawModel)") {
                    guard hub.isConnected,
                          !effectiveHarness.isEmpty,
                          !effectiveRawModel.isEmpty,
                          (hub.models[effectiveHarness] ?? []).isEmpty else { return }
                    _ = try? await hub.loadModels(effectiveHarness)
                }
                .popover(isPresented: $showChatSettings, arrowEdge: .bottom) {
                    ChatSettingsSheet(
                        botId: botId,
                        sendErr: $sendErr,
                        runtimeOverride: runtimeOverride,
                        onCustomSave: onCustomUpdateRuntime
                    )
                        .environment(\.palette, p)
                        .environment(\.colorScheme, p.dark ? .dark : .light)
                        .environment(\.hubCompact, compact)
                }

                Button {
                    showStop ? interrupt() : submit()
                } label: {
                    Image(systemName: showStop ? "stop.fill" : "arrow.up")
                        .font(.system(size: showStop ? AppFont.secondary : AppFont.cardTitle, weight: .bold))
                        .frame(width: composerInlineActionSize, height: composerInlineActionSize)
                        .contentShape(Circle())
                }
                .composerInlineSendButton(accent: showStop ? p.danger : pal.accent)
                .disabled(!showStop && (!hasContent || hasUploading || sending))
                .keyboardShortcut(.return, modifiers: .command)
                .accessibilityLabel(showStop ? hub.t("stopOutput") : hub.t("sendMsg"))
                .accessibilityIdentifier("chat.composer.send")
            }
            .padding(.horizontal, 10)
            .padding(.bottom, 8)
            .contentShape(Rectangle())
            .onTapGesture { focused = true }
        }
        .composerCardSurface(onCard: inDesktopSidebar)
        .hubDropAttachments(isTargeted: $composerDropTargeted) { urls in
            importFileURLs(urls)
        }
        .overlay {
            if composerDropTargeted {
                ZStack {
                    RoundedRectangle(cornerRadius: 24, style: .continuous)
                        .fill(p.card.opacity(0.94))
                    RoundedRectangle(cornerRadius: 24, style: .continuous)
                        .stroke(pal.accent, lineWidth: 1.5)
                    Text(hub.t("dropFilesHint"))
                        .font(.system(size: AppFont.body, weight: .medium))
                        .foregroundStyle(pal.accent)
                }
                .padding(2)
                .allowsHitTesting(false)
            }
        }
        .hubTrackPasteboardAttachments($clipboardHasAttachments)
    }

    private func sourceLabel(_ source: String?) -> String {
        switch source {
        case "hub": return hub.t("cmdSourceHub")
        case "skill": return hub.t("cmdSourceSkill")
        case "workflow": return hub.t("cmdSourceWorkflow")
        default: return hub.t("cmdSourceHarness")
        }
    }

    private func mentionLabel(_ kind: String) -> String {
        switch kind {
        case "bot": return hub.t("mentionBot")
        case "agent": return hub.t("mentionAgent")
        default: return hub.t("mentionFile")
        }
    }

    private static let maxAttachmentBytes = 50 * 1024 * 1024

    private func pasteFromClipboard() {
        guard let (urls, images) = hubExtractPasteboardAttachments() else { return }
        if !urls.isEmpty { importFileURLs(urls) }
        let ts = Int(Date().timeIntervalSince1970)
        for (idx, data) in images.enumerated() {
            let filename = "clipboard-\(ts)\(idx > 0 ? "-\(idx)" : "").png"
            Task {
                await uploadData(data: data, filename: filename, mimeType: "image/png", isImage: true)
            }
        }
    }

    private func importFileURLs(_ urls: [URL]) {
        for url in urls {
            let name = url.lastPathComponent
            let mime = UTType(filenameExtension: url.pathExtension)?.preferredMIMEType ?? "application/octet-stream"
            let isImg = mime.hasPrefix("image/")
            let maxBytes = Self.maxAttachmentBytes
            Task {
                let result: Result<Data, Error> = await Task.detached(priority: .userInitiated) {
                    let accessed = url.startAccessingSecurityScopedResource()
                    defer { if accessed { url.stopAccessingSecurityScopedResource() } }
                    if let vals = try? url.resourceValues(forKeys: [.fileSizeKey]),
                       let size = vals.fileSize,
                       size > maxBytes {
                        return .failure(HubError(message: L.t("uploadFailed")))
                    }
                    do {
                        let fh = try FileHandle(forReadingFrom: url)
                        defer { try? fh.close() }
                        let data = try fh.read(upToCount: maxBytes + 1) ?? Data()
                        if data.count > maxBytes {
                            return .failure(HubError(message: L.t("uploadFailed")))
                        }
                        return .success(data)
                    } catch {
                        return .failure(error)
                    }
                }.value
                switch result {
                case let .success(data):
                    await uploadData(data: data, filename: name, mimeType: mime, isImage: isImg)
                case let .failure(error):
                    sendErr = errText(error, hub.t("uploadFailed"))
                }
            }
        }
    }

    private func uploadData(data: Data, filename: String, mimeType: String, isImage: Bool, atOffset: Int? = nil) async {
        let localId = UUID().uuidString
        await MainActor.run {
            let nextImgIndex = pendingAttachments.filter(\.isImage).count + 1
            pendingAttachments.append(PendingAttachment(id: localId, name: filename, isImage: isImage, imageData: nil, previewImage: nil, uploading: true))
            if isImage {
                if let atOffset {
                    input = insertImageTokenInDraft(input, atUTF16Offset: atOffset, index: nextImgIndex)
                } else {
                    input = insertImageTokensIntoDraft(input, startIndex: nextImgIndex, count: 1)
                }
            }
        }
        if isImage {
            Task {
                let preview = await decodePlatformImage(from: data, maxPixelSize: 160)
                guard let preview else { return }
                await MainActor.run {
                    if let idx = pendingAttachments.firstIndex(where: { $0.id == localId }) {
                        pendingAttachments[idx].previewImage = preview
                    }
                }
            }
        }
        do {
            let res = try await hub.uploadAttachment(botId, data: data, filename: filename, mimeType: mimeType)
            await MainActor.run {
                if let idx = pendingAttachments.firstIndex(where: { $0.id == localId }) {
                    pendingAttachments[idx].media = res.media
                    pendingAttachments[idx].uploading = false
                }
            }
        } catch {
            await MainActor.run {
                if let idx = pendingAttachments.firstIndex(where: { $0.id == localId }) {
                    pendingAttachments[idx].uploading = false
                    pendingAttachments[idx].error = errText(error, hub.t("uploadFailed"))
                }
            }
        }
    }

    private func submit() {
        let hasUploading = pendingAttachments.contains { $0.uploading }
        guard !hasUploading, !sending else { return }
        let text = input
        let sentAttachments = pendingAttachments
        let readyMediaIds = sentAttachments.compactMap { (!$0.uploading && $0.error == nil) ? $0.media?.id : nil }
        let hasText = !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        guard hasText || !readyMediaIds.isEmpty else { return }
        input = ""
        pendingAttachments = []
        send(text, mediaIds: readyMediaIds, restore: true, restoreAttachments: sentAttachments)
    }

    private func send(_ raw: String, mediaIds: [String] = [], restore: Bool = false, restoreAttachments: [PendingAttachment] = []) {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty || !mediaIds.isEmpty else { return }
        sendErr = ""
        sending = true
        Task {
            do {
                if let onCustomSend {
                    try await onCustomSend(trimmed, mediaIds)
                } else {
                    try await hub.sendMessage(botId, trimmed, mediaIds: mediaIds)
                }
            } catch {
                let msg = errText(error, hub.t("sendFailed"))
                if !msg.hasSuffix("interrupted") {
                    if restore {
                        if input.isEmpty { input = raw }
                        if pendingAttachments.isEmpty && !restoreAttachments.isEmpty {
                            pendingAttachments = restoreAttachments
                        }
                    }
                    sendErr = msg
                }
            }
            sending = false
        }
    }

    private func interrupt() {
        Task {
            do {
                if let onCustomStop {
                    try await onCustomStop()
                } else {
                    _ = try await hub.interruptBot(botId)
                }
            } catch { sendErr = errText(error, hub.t("stopFailed")) }
        }
    }
}
