import SwiftUI

struct MemoryRow: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var item: MemoryItem
    var showTags = false
    var showScope = false
    var busy = false
    var onTogglePin: (() -> Void)? = nil
    var onApprove: (() -> Void)? = nil
    var onDismiss: (() -> Void)? = nil
    var onEdit: (() -> Void)? = nil
    var onArchive: (() -> Void)? = nil
    var onRestore: (() -> Void)? = nil
    var onDelete: () -> Void
    @State private var expanded = false
    @State private var successFeedback = 0
    @State private var selectionFeedback = 0
    @State private var warningFeedback = 0

    private var isSessionHit: Bool { item.origin == "session" }
    private var status: String { item.effectiveStatus }
    private var isMutedStatus: Bool { status == "archived" || status == "superseded" }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            metadataBar

            if expanded {
                if let title = item.title?.trimmingCharacters(in: .whitespacesAndNewlines), !title.isEmpty {
                    Text(title)
                        .font(AppFont.font(.body, weight: .semibold))
                        .foregroundStyle(isMutedStatus ? p.text2 : p.text)
                        .fixedSize(horizontal: false, vertical: true)
                }

                Text(item.displayBody)
                    .font(AppFont.font(.body))
                    .foregroundStyle(isMutedStatus ? p.text2 : p.text)
                    .textSelection(.enabled)
                    .fixedSize(horizontal: false, vertical: true)

                if let why = item.why?.trimmingCharacters(in: .whitespacesAndNewlines), !why.isEmpty {
                    Text(hub.t("memWhyPrefix") + why)
                        .font(AppFont.font(.secondary))
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }

                if showTags && !item.visibleTags.isEmpty {
                    FlowLayout(spacing: 6) {
                        ForEach(item.visibleTags, id: \.self) { tag in
                            Text("#\(tag)")
                                .font(AppFont.font(.caption))
                                .foregroundStyle(.secondary)
                        }
                    }
                }

                Button(hub.t("collapse")) {
                    expanded = false
                }
                .buttonStyle(.borderless)
                .font(AppFont.font(.caption, weight: .medium))
                .foregroundStyle(p.mute)
            } else {
                Button {
                    expanded = true
                } label: {
                    VStack(alignment: .leading, spacing: 3) {
                        if let title = item.title?.trimmingCharacters(in: .whitespacesAndNewlines), !title.isEmpty {
                            Text(title)
                                .font(AppFont.font(.body, weight: .semibold))
                                .foregroundStyle(isMutedStatus ? p.text2 : p.text)
                                .lineLimit(1)
                        }

                        Text(item.displayBody)
                            .font(AppFont.font(.secondary))
                            .foregroundStyle(isMutedStatus ? p.mute : p.text2)
                            .lineLimit(2)
                            .multilineTextAlignment(.leading)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }

            if !isSessionHit {
                actionBar
            }
        }
        .sensoryFeedback(.success, trigger: successFeedback)
        .sensoryFeedback(.selection, trigger: selectionFeedback)
        .sensoryFeedback(.warning, trigger: warningFeedback)
        .contextMenu {
            if !isSessionHit {
                if status == "candidate" {
                    if let onApprove {
                        Button(hub.t("memApprove"), systemImage: "checkmark", action: onApprove)
                    }
                    if let onDismiss {
                        Button(hub.t("memDismiss"), systemImage: "xmark", role: .destructive, action: onDismiss)
                    }
                }
                if let onTogglePin {
                    Button(
                        hub.t(item.isPinned ? "memUnpin" : "memPin"),
                        systemImage: item.isPinned ? "pin.slash" : "pin",
                        action: onTogglePin
                    )
                }
                if let onEdit {
                    Button(hub.t("edit"), systemImage: "pencil", action: onEdit)
                }
                if status == "active", let onArchive {
                    Button(hub.t("memArchive"), systemImage: "archivebox", action: onArchive)
                }
                if isMutedStatus, let onRestore {
                    Button(hub.t("memRestore"), systemImage: "arrow.uturn.backward", action: onRestore)
                }
                Button(hub.t("delete"), systemImage: "trash", role: .destructive, action: onDelete)
            }
        }
    }

    private var metadataBar: some View {
        FlowLayout(spacing: 6) {
            if isSessionHit {
                Text(hub.t("memOriginSession"))
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.text2)
            } else {
                Text(localizedMemoryKind(item.kind, hub: hub))
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(isMutedStatus ? p.mute : p.sageInk)
            }

            if item.isPinned {
                HStack(spacing: 3) {
                    Image(systemName: "pin.fill")
                        .accessibilityHidden(true)
                    Text(hub.t("memPinnedTag"))
                }
                .font(AppFont.font(.caption, weight: .semibold))
                .foregroundStyle(p.text)
            }

            if status != "active" {
                let isCand = status == "candidate"
                Text(statusBadgeText(status))
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(isCand ? p.lilacInk : p.mute)
            }

            if showScope, let sc = item.scope, !sc.isEmpty {
                let scopeText: String = {
                    if sc == "everywhere" || sc == "global" {
                        return hub.t("memScopeGlobal")
                    }
                    if let bid = item.botId, !bid.isEmpty {
                        return "@\(bid)"
                    }
                    return hub.t("memScopeBot")
                }()
                Tag(text: scopeText, bg: p.s1, fg: p.text2)
            }
        }
    }

    private var actionBar: some View {
        let primary: String = {
            if status == "candidate", onApprove != nil { return "approve" }
            if isMutedStatus, onRestore != nil { return "restore" }
            if onTogglePin != nil { return "pin" }
            if onEdit != nil { return "edit" }
            return ""
        }()
        return FlowLayout(spacing: 8) {
            if primary == "approve", let onApprove {
                MemoryChipButton(
                    title: hub.t("memApprove"),
                    systemImage: "checkmark",
                    bg: p.sage,
                    fg: p.sageInk,
                    disabled: busy
                ) {
                    successFeedback += 1
                    onApprove()
                }
            } else if primary == "restore", let onRestore {
                MemoryChipButton(
                    title: hub.t("memRestore"),
                    systemImage: "arrow.uturn.backward",
                    bg: p.sage,
                    fg: p.sageInk,
                    disabled: busy
                ) {
                    selectionFeedback += 1
                    onRestore()
                }
            } else if primary == "pin", let onTogglePin {
                MemoryChipButton(
                    title: hub.t(item.isPinned ? "memUnpin" : "memPin"),
                    systemImage: item.isPinned ? "pin.fill" : "pin",
                    bg: item.isPinned ? p.accentSoft : p.s1,
                    fg: item.isPinned ? p.text : p.text2,
                    disabled: busy
                ) {
                    selectionFeedback += 1
                    onTogglePin()
                }
            } else if primary == "edit", let onEdit {
                MemoryChipButton(
                    title: hub.t("edit"),
                    systemImage: "pencil",
                    disabled: busy,
                    action: onEdit
                )
            }

            Menu {
                if status == "candidate", let onDismiss {
                    Button(hub.t("memDismiss"), systemImage: "xmark", role: .destructive) {
                        warningFeedback += 1
                        onDismiss()
                    }
                }
                if primary != "pin", let onTogglePin {
                    Button(
                        hub.t(item.isPinned ? "memUnpin" : "memPin"),
                        systemImage: item.isPinned ? "pin.slash" : "pin"
                    ) {
                        selectionFeedback += 1
                        onTogglePin()
                    }
                }
                if primary != "edit", let onEdit {
                    Button(hub.t("edit"), systemImage: "pencil", action: onEdit)
                }
                if status == "active", let onArchive {
                    Button(hub.t("memArchive"), systemImage: "archivebox") {
                        selectionFeedback += 1
                        onArchive()
                    }
                }
                if primary != "restore", isMutedStatus, let onRestore {
                    Button(hub.t("memRestore"), systemImage: "arrow.uturn.backward") {
                        selectionFeedback += 1
                        onRestore()
                    }
                }
                Button(hub.t("delete"), systemImage: "trash", role: .destructive) {
                    warningFeedback += 1
                    onDelete()
                }
            } label: {
                Label(hub.t("moreActions"), systemImage: "ellipsis")
                    .lineLimit(1)
            }
            .buttonStyle(.bordered)
            .controlSize(platformControlSize)
            .disabled(busy)
        }
        .padding(.top, 2)
    }

    private func statusBadgeText(_ s: String) -> String {
        switch s {
        case "candidate": return hub.t("memStatusCandidate")
        case "superseded": return hub.t("memStatusSuperseded")
        case "archived": return hub.t("memStatusArchived")
        default: return hub.t("memStatusActive")
        }
    }
}
