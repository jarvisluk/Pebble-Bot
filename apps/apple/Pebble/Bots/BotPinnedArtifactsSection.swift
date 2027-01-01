import SwiftUI

func pinnedArtifactSymbol(_ art: PinnedArtifact) -> String {
    let ext = fastLowercasedPathExtension(art.path)
    switch ext {
    case "xlsx", "csv", "tsv": return "tablecells"
    case "html", "htm", "xhtml", "svg": return "chevron.left.forwardslash.chevron.right"
    case "md", "markdown", "mdx": return "doc.richtext"
    case "pdf": return "doc.richtext.fill"
    case "png", "jpg", "jpeg", "gif", "webp": return "photo"
    default: return "doc.text"
    }
}

struct BotPinnedArtifactsSection: View {
    @Environment(HubStore.self) private var hub
    @Environment(Router.self) private var router
    @Environment(\.palette) private var p
    let botId: String
    var inList: Bool = false

    private var items: [PinnedArtifact] { hub.pinnedArtifacts[botId] ?? [] }

    var body: some View {
        if !items.isEmpty {
            Section {
                ForEach(items) { art in
                    if inList {
                        compactListRow(for: art)
                            .listRowBackground(p.formCard)
                    } else {
                        formRow(for: art)
                            .hubFlushFormRow()
                    }
                }
            } header: {
                HStack(spacing: 6) {
                    Text(hub.t("pinnedArtifacts"))
                    Spacer(minLength: 8)
                    Text("\(items.count)")
                        .font(AppFont.font(.caption, design: .monospaced))
                        .foregroundStyle(p.mute)
                        .monospacedDigit()
                }
            }
        }
    }

    private func openArtifact(_ art: PinnedArtifact) {
        guard art.missing != true else { return }
        router.openStage(
            botId: botId,
            tab: StageStateOps.fileTab(path: art.path, title: art.displayTitle),
            replaceNew: false
        )
    }

    private func unpinArtifact(_ art: PinnedArtifact) {
        Task {
            try? await hub.unpinArtifact(botId: botId, path: art.path)
            hub.showToast(hub.t("artifactUnpinned"))
        }
    }

    private func artifactSubtitle(_ art: PinnedArtifact) -> String {
        if art.missing == true { return hub.t("artifactFileMissing") }
        let ts = (art.fileModTime ?? "").isEmpty ? art.updatedAt : (art.fileModTime ?? art.updatedAt)
        return formatShortTime(ts)
    }

    @ViewBuilder
    private func compactListRow(for art: PinnedArtifact) -> some View {
        Button {
            openArtifact(art)
        } label: {
            HStack(spacing: 10) {
                Image(systemName: pinnedArtifactSymbol(art))
                    .font(AppFont.font(.cardTitle, weight: .medium))
                    .foregroundStyle(p.text2)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    Text(art.displayTitle)
                        .font(AppFont.font(.secondary, weight: .semibold))
                        .foregroundStyle(art.missing == true ? p.mute : p.text)
                        .lineLimit(1)
                    Text(artifactSubtitle(art))
                        .font(AppFont.font(.caption))
                        .foregroundStyle(art.missing == true ? p.danger : p.mute)
                        .lineLimit(1)
                }
                Spacer(minLength: 4)
                if art.missing != true {
                    Image(systemName: "chevron.right")
                        .font(AppFont.font(.caption, weight: .semibold))
                        .foregroundStyle(p.mute)
                        .accessibilityHidden(true)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .disabled(art.missing == true)
        .swipeActions(edge: .trailing, allowsFullSwipe: true) {
            Button {
                unpinArtifact(art)
            } label: {
                Label(hub.t("unpinArtifact"), systemImage: "pin.slash")
            }
            .tint(p.danger)
        }
        .contextMenu {
            Button {
                unpinArtifact(art)
            } label: {
                Label(hub.t("unpinArtifact"), systemImage: "pin.slash")
            }
        }
        .accessibilityIdentifier("botInfo.pinnedArtifact.\(art.id)")
    }

    @ViewBuilder
    private func formRow(for art: PinnedArtifact) -> some View {
        HStack(spacing: 4) {
            Button {
                openArtifact(art)
            } label: {
                HStack(spacing: 10) {
                    Image(systemName: pinnedArtifactSymbol(art))
                        .font(AppFont.font(.cardTitle, weight: .medium))
                        .foregroundStyle(p.text2)
                        .frame(width: 22, alignment: .leading)
                        .accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 2) {
                        Text(art.displayTitle)
                            .font(AppFont.font(.secondary, weight: .semibold))
                            .foregroundStyle(art.missing == true ? p.mute : p.text)
                            .lineLimit(1)
                        Text(artifactSubtitle(art))
                            .font(AppFont.font(.caption))
                            .foregroundStyle(art.missing == true ? p.danger : p.mute)
                            .lineLimit(1)
                    }
                    Spacer(minLength: 4)
                }
                .padding(.leading, WorkspacePanelMetrics.rowInnerHorizontalPadding)
                .padding(.trailing, 4)
                .padding(.vertical, 8)
                .frame(minHeight: platformIsTouch ? platformMinHitTarget : 0, alignment: .leading)
                .contentShape(Rectangle())
            }
            .buttonStyle(HubListRowButtonStyle(cornerRadius: 12))
            .disabled(art.missing == true)

            Button {
                unpinArtifact(art)
            } label: {
                Image(systemName: "xmark")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.mute)
                    .hubTouchTarget(alignment: .trailing)
            }
            .buttonStyle(.plain)
            .accessibilityLabel(hub.t("unpinArtifact"))
            .help(hub.t("unpinArtifact"))
            .padding(.trailing, WorkspacePanelMetrics.rowInnerHorizontalPadding)
        }
        .padding(.horizontal, WorkspacePanelMetrics.rowHoverInset)
        .padding(.vertical, 4)
        .contextMenu {
            Button {
                unpinArtifact(art)
            } label: {
                Label(hub.t("unpinArtifact"), systemImage: "pin.slash")
            }
        }
        .accessibilityIdentifier("botInfo.pinnedArtifact.\(art.id)")
    }
}
