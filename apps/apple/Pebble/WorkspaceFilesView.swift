import SwiftUI
struct WorkspaceFilesView: View {
    @Environment(HubStore.self) private var hub; @Environment(\.palette) private var p; @Environment(\.dynamicTypeSize) private var dynamicTypeSize; @ScaledMetric(relativeTo: .body) private var iconBoxWidth: CGFloat = 24; var botId: String; var initialDir: String = ""; @Binding var showHidden: Bool; var refreshTrigger: Int = 0; var inWideStage: Bool = false; var onOpenFile: (String) -> Void; @State private var dirPath = ""
    @State private var listResult: WorkspaceListResult?
    @State private var listLoading = false; @State private var listErr = ""; @State private var listSeq = 0; private var segments: [String] { dirPath.split(separator: "/").map(String.init) }; private var botCollab: (bg: Color, ink: Color) { let idx = hub.botIndex(for: botId) ?? 0; let botObj = hub.bot(for: botId); return p.botCollab(botId, idx, custom: botObj?.color) }
    var body: some View {
        listPanel(inCard: inWideStage).frame(maxWidth: .infinity, maxHeight: .infinity).background(inWideStage ? p.card : p.page)
            .task(id: "\(botId)-\(initialDir)") {
                dirPath = initialDir; listResult = nil; listErr = ""
                Task { _ = try? await hub.fetchPinnedArtifacts(botId) }
                await loadDir(initialDir)
            }.onChange(of: showHidden) { _, _ in
            Task { await loadDir(dirPath) }
        }.onChange(of: refreshTrigger) { _, _ in
            Task { await loadDir(dirPath) }
        }
    }
    @ViewBuilder private func listPanel(inCard: Bool) -> some View {
        VStack(spacing: 0) {
            if !dirPath.isEmpty { inlineBreadcrumbs }
            if listLoading && listResult == nil { Spacer(); ProgressView(); Spacer() } else if !listErr.isEmpty && listResult == nil {
                HubEmptyState(hub.t("workspaceFiles"), systemImage: "exclamationmark.triangle", description: listErr) {
                    Button(hub.t("retry")) {
                        Task { await loadDir(dirPath) }
                    }.buttonStyle(.borderedProminent).tint(p.accent).hubProminentForeground()
                    .controlSize(platformControlSize)
                }.frame(maxWidth: .infinity, maxHeight: .infinity)
            } else if let entries = listResult?.entries, entries.isEmpty, dirPath.isEmpty { HubEmptyState(hub.t("emptyFolder"), systemImage: "folder").frame(maxWidth: .infinity, maxHeight: .infinity) } else {
                let entries = listResult?.entries ?? []
                ScrollView {
                    if entries.isEmpty && !dirPath.isEmpty {
                        VStack(spacing: 0) {
                            parentBackRow(inCard: inCard)
                            Text(hub.t("emptyFolder")).font(AppFont.font(.secondary)).foregroundStyle(.secondary).frame(maxWidth: .infinity, alignment: .center).padding(.vertical, 24)
                        }.padding(inCard ? 8 : 0).background(inCard ? Color.clear : p.card, in: RoundedRectangle(cornerRadius: inCard ? 0 : 18, style: .continuous)).padding(inCard ? 0 : 12)
                    } else {
                        let collab = botCollab
                        LazyVStack(spacing: 0) {
                            if !dirPath.isEmpty { parentBackRow(inCard: inCard); rowSeparator(inset: 14) }
                            ForEach(Array(entries.enumerated()), id: \.element.id) { idx, ent in
                                if idx > 0 { rowSeparator(inset: inCard ? 16 : 14) }
                                let isPinned = !ent.isDir && hub.isArtifactPinned(botId: botId, path: ent.path)
                                HStack(spacing: 4) {
                                    Button {
                                        if ent.isDir { Task { await loadDir(ent.path) } } else { onOpenFile(ent.path) }
                                    } label: { fileRow(ent, inCard: inCard, collab: collab) }.buttonStyle(HubListRowButtonStyle(cornerRadius: 10))
                                    if !ent.isDir {
                                        Button {
                                            Task {
                                                do {
                                                    if isPinned {
                                                        try await hub.unpinArtifact(botId: botId, path: ent.path)
                                                        hub.showToast(hub.t("artifactUnpinned"))
                                                    } else {
                                                        _ = try await hub.pinArtifact(botId: botId, path: ent.path, title: ent.name)
                                                        hub.showToast(hub.t("artifactPinned"))
                                                    }
                                                } catch {
                                                    hub.showToast(errText(error, hub.t("opFailed")))
                                                }
                                            }
                                        } label: {
                                            Image(systemName: isPinned ? "pin.fill" : "pin")
                                                .font(AppFont.font(.secondary, weight: .medium))
                                                .foregroundStyle(isPinned ? collab.ink : p.mute)
                                                .hubTouchTarget()
                                        }
                                        .buttonStyle(.plain)
                                        .accessibilityLabel(hub.t(isPinned ? "unpinArtifact" : "pinToWorkspace"))
                                        .help(hub.t(isPinned ? "unpinArtifact" : "pinToWorkspace"))
                                        .padding(.trailing, 4)
                                    }
                                }
                                .padding(.horizontal, inCard ? 6 : 0)
                            }
                        }.padding(.vertical, inCard ? 8 : 2).background(inCard ? Color.clear : p.card, in: RoundedRectangle(cornerRadius: inCard ? 0 : 18, style: .continuous)).padding(inCard ? 0 : 12)
                    }
                }.scrollDismissesKeyboard(.interactively).refreshable { await loadDir(dirPath) }
            }
        }
    }
    private func parentBackRow(inCard: Bool) -> some View { Button { let parent = listResult?.parent ?? ""; Task { await loadDir(parent) } } label: { HStack(spacing: 12) { Image(systemName: "arrow.uturn.backward").font(AppFont.font(.body, weight: .medium)).foregroundStyle(p.text2).frame(width: min(iconBoxWidth, 34)).accessibilityHidden(true); Text("..").font(AppFont.font(.body, weight: .medium)).foregroundStyle(p.text); Spacer() }.padding(.horizontal, 14).padding(.vertical, 8).frame(minHeight: platformMinHitTarget).contentShape(Rectangle()) }.buttonStyle(HubListRowButtonStyle(cornerRadius: 10)).accessibilityLabel(hub.t("parentDir")).padding(.horizontal, inCard ? 6 : 0) }; private func rowSeparator(inset: CGFloat) -> some View { Rectangle().fill(p.s2).frame(height: 0.5).padding(.horizontal, inset) }
    private var inlineBreadcrumbs: some View {
        let segs = segments
        return ScrollViewReader { proxy in ScrollView(.horizontal, showsIndicators: false) { HStack(spacing: 2) { Button { Task { await loadDir("") } } label: { Label(hub.t("rootWorkspace"), systemImage: "folder").font(AppFont.font(.secondary, weight: .medium)).foregroundStyle(.secondary).padding(.horizontal, 6).frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget).contentShape(Rectangle()) }.buttonStyle(HubListRowButtonStyle(cornerRadius: 8, fullWidth: false)); ForEach(Array(segs.enumerated()), id: \.offset) { idx, seg in Image(systemName: "chevron.right").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(.tertiary).accessibilityHidden(true); let target = segs.prefix(idx + 1).joined(separator: "/"); Button { Task { await loadDir(target) } } label: { Text(seg).font(AppFont.font(.secondary, weight: idx == segs.count - 1 ? .semibold : .medium)).foregroundStyle(idx == segs.count - 1 ? p.text : .secondary).padding(.horizontal, 6).frame(minWidth: platformMinHitTarget, minHeight: platformMinHitTarget).contentShape(Rectangle()) }.buttonStyle(HubListRowButtonStyle(cornerRadius: 8, fullWidth: false)).id(idx == segs.count - 1 ? "crumb-tail" : "crumb-\(idx)") } }.padding(.horizontal, 10) }.onChange(of: segs) { _, nextSegs in if !nextSegs.isEmpty { withAnimation(.easeOut(duration: 0.16)) { proxy.scrollTo("crumb-tail", anchor: .trailing) } } } }.overlay(alignment: .bottom) { Rectangle().fill(p.s2).frame(height: 0.5) }
    }
    private func fileRow(_ ent: WorkspaceFileEntry, inCard: Bool, collab: (bg: Color, ink: Color)) -> some View { let meta = fileSymbol(for: ent, collab: collab); return HStack(spacing: 12) { Image(systemName: meta.symbol).font(AppFont.font(.cardTitle, weight: .medium)).foregroundStyle(meta.color).frame(width: min(iconBoxWidth, 34)).accessibilityHidden(true); VStack(alignment: .leading, spacing: 2) { Text(ent.name).font(AppFont.font(.body, weight: .medium)).foregroundStyle(p.text).lineLimit(dynamicTypeSize.isAccessibilitySize ? 2 : 1); if ent.isShared == true || !ent.isDir { HStack(spacing: 6) { if ent.isShared == true { Tag(text: hub.t("sharedBadge"), bg: collab.bg, fg: collab.ink) }; if !ent.isDir { Text(formatByteSize(ent.size)).font(AppFont.font(.caption)).foregroundStyle(.secondary) } } } }; Spacer(minLength: 4); Image(systemName: "chevron.right").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(.tertiary).accessibilityHidden(true) }.padding(.horizontal, 14).padding(.vertical, 8).frame(minHeight: platformMinHitTarget).contentShape(Rectangle()) }
    private func fileSymbol(for ent: WorkspaceFileEntry, collab: (bg: Color, ink: Color)) -> (symbol: String, color: Color) {
        if ent.isDir {
            if ent.isShared == true { return ("folder.fill.badge.person.crop", collab.ink) }
            return ("folder.fill", p.accent)
        }
        let ext = fastLowercasedPathExtension(ent.name)
        switch ext {
        case "md", "markdown", "mdx": return ("doc.richtext", .secondary)
        case "png", "jpg", "jpeg", "gif", "webp", "svg": return ("photo", .secondary)
        case "pdf": return ("doc.richtext.fill", .secondary)
        case "csv", "tsv", "xlsx": return ("tablecells", .secondary)
        case "diff", "patch": return ("plusminus", .secondary)
        case "mp3", "m4a", "wav", "aac", "ogg", "flac": return ("waveform", .secondary)
        case "mp4", "m4v", "mov", "webm", "mkv": return ("film", .secondary)
        case "go", "swift", "ts", "tsx", "js", "jsx", "py", "rs", "kt", "java", "c", "cpp", "h", "hpp", "json", "yaml", "yml", "toml", "sh", "bash", "zsh", "sql", "css", "scss", "html", "htm", "xml": return ("chevron.left.forwardslash.chevron.right", .secondary)
        default: return ("doc.text", .secondary)
        }
    }
    private func loadDir(_ path: String) async { guard !botId.isEmpty else { return }; listSeq += 1; let seq = listSeq; listLoading = true; listErr = ""; do { let res = try await hub.listWorkspaceFiles(botId: botId, path: path, showHidden: showHidden); guard seq == listSeq, !Task.isCancelled else { return }; listResult = res; dirPath = res.path } catch is CancellationError { return } catch let urlErr as URLError where urlErr.code == .cancelled { return } catch { guard seq == listSeq, !Task.isCancelled else { return }; listErr = error.localizedDescription }; if seq == listSeq, !Task.isCancelled { listLoading = false } }; private func formatByteSize(_ bytes: Int64) -> String { fastFormatByteCount(bytes) }
}
