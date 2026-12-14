import SwiftUI
import UniformTypeIdentifiers

struct BotListPinnedDivider: View {
    @Environment(\.palette) private var p

    var body: some View {
        Rectangle()
            .fill(p.s2)
            .frame(height: 1)
            .padding(.horizontal, 10)
            .padding(.vertical, 5)
            .accessibilityHidden(true)
    }
}

struct BotGroupHeaderRow: View {
    @Environment(\.palette) private var p
    let group: BotGroup
    let memberCount: Int
    let hasAttention: Bool
    let hasUnread: Bool
    let isDropTarget: Bool
    let isDragging: Bool
    let toggleAccessibilityLabel: String
    let onToggle: () -> Void

    var body: some View {
        Button(action: onToggle) {
            HStack(spacing: 6) {
                Image(systemName: "chevron.right")
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.mute)
                    .rotationEffect(.degrees(group.collapsed ? 0 : 90))
                    .animation(.spring(response: 0.24, dampingFraction: 0.84), value: group.collapsed)
                Text(group.name)
                    .font(AppFont.font(.caption, weight: .semibold))
                    .foregroundStyle(p.text2)
                    .lineLimit(1)
                if group.collapsed && memberCount > 0 {
                    Text("\(memberCount)")
                        .font(AppFont.font(.caption))
                        .monospacedDigit()
                        .foregroundStyle(p.mute)
                }
                Spacer(minLength: 4)
                if group.collapsed {
                    if hasAttention {
                        Circle()
                            .fill(p.busy)
                            .frame(width: 7, height: 7)
                    } else if hasUnread {
                        Circle()
                            .fill(p.danger)
                            .frame(width: 7, height: 7)
                    }
                }
            }
            .padding(.horizontal, 10)
            .padding(.vertical, 6)
            .frame(minHeight: platformIsTouch ? platformMinHitTarget : 28)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .background(
            RoundedRectangle(cornerRadius: 10, style: .continuous)
                .fill(isDropTarget ? p.sel : Color.clear)
        )
        .overlay(
            RoundedRectangle(cornerRadius: 10, style: .continuous)
                .strokeBorder(isDropTarget ? p.accent : Color.clear, lineWidth: 1.5)
        )
        .opacity(isDragging ? 0.38 : 1)
        .scaleEffect(isDragging ? 0.985 : 1)
        .animation(.spring(response: 0.24, dampingFraction: 0.86), value: isDropTarget)
        .animation(.spring(response: 0.24, dampingFraction: 0.86), value: isDragging)
        .accessibilityLabel("\(group.name), \(toggleAccessibilityLabel)")
        .accessibilityIdentifier("bot.group.\(group.id)")
    }
}

struct BotGroupEmptyDropRow: View {
    @Environment(\.palette) private var p
    let hint: String
    let isDropTarget: Bool

    var body: some View {
        Text(hint)
            .font(AppFont.font(.caption))
            .foregroundStyle(isDropTarget ? p.text : p.mute)
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, 12)
            .padding(.vertical, 10)
            .background(
                RoundedRectangle(cornerRadius: 10, style: .continuous)
                    .fill(isDropTarget ? p.sel : Color.clear)
            )
            .overlay(
                RoundedRectangle(cornerRadius: 10, style: .continuous)
                    .strokeBorder(
                        isDropTarget ? p.accent : p.s2,
                        style: StrokeStyle(lineWidth: 1, dash: [4, 3])
                    )
            )
            .padding(.horizontal, 4)
            .padding(.vertical, 2)
            .animation(.spring(response: 0.22, dampingFraction: 0.86), value: isDropTarget)
    }
}

enum BotDropTargetKind: Equatable {
    case pinned(String)
    case bot(String)
    case groupHeader(String)
    case emptyGroup(String)
}

@MainActor
final class BotDragCoordinator: ObservableObject {
    @Published var draggingItem: BotDragPayload?
    @Published var dropTargetGroupId: String?
    private var cleanupTask: Task<Void, Never>?

    func beginDrag(_ item: BotDragPayload) {
        cleanupTask?.cancel()
        draggingItem = item
        dropTargetGroupId = nil
    }

    func keepAlive() {
        cleanupTask?.cancel()
    }

    func scheduleCleanup() {
        cleanupTask?.cancel()
        cleanupTask = Task { @MainActor [weak self] in
            try? await Task.sleep(nanoseconds: 220_000_000)
            guard !Task.isCancelled else { return }
            self?.endDrag()
        }
    }

    func endDrag() {
        cleanupTask?.cancel()
        draggingItem = nil
        dropTargetGroupId = nil
    }
}

struct BotListDropDelegate: DropDelegate {
    let target: BotDropTargetKind
    let coordinator: BotDragCoordinator
    let allBotIds: () -> [String]
    let onMutate: ((inout BotListLayoutState) -> Bool) -> Void

    func validateDrop(info: DropInfo) -> Bool {
        coordinator.draggingItem != nil || info.hasItemsConforming(to: [UTType.text])
    }

    func dropEntered(info: DropInfo) {
        coordinator.keepAlive()
        guard let dragged = coordinator.draggingItem else { return }
        let ids = allBotIds()

        switch (dragged, target) {
        case (.pinned(let draggedId), .pinned(let targetId)):
            coordinator.dropTargetGroupId = nil
            onMutate { $0.reorderPinned(draggedId: draggedId, targetId: targetId, validBotIds: ids) }

        case (.bot(let draggedId), .bot(let targetId)):
            coordinator.dropTargetGroupId = nil
            onMutate { $0.reorderManualBot(draggedId: draggedId, targetBotId: targetId, allBotIds: ids) }

        case (.bot, .groupHeader(let gid)), (.bot, .emptyGroup(let gid)):
            coordinator.dropTargetGroupId = gid

        case (.group(let draggedGid), .groupHeader(let targetGid)):
            coordinator.dropTargetGroupId = nil
            onMutate { $0.reorderManualGroup(draggedGroupId: draggedGid, targetEntry: .group(targetGid), allBotIds: ids) }

        case (.group(let draggedGid), .bot(let targetBotId)):
            coordinator.dropTargetGroupId = nil
            onMutate { state in
                if let ownerGid = state.groupId(for: targetBotId) {
                    return state.reorderManualGroup(draggedGroupId: draggedGid, targetEntry: .group(ownerGid), allBotIds: ids)
                }
                return state.reorderManualGroup(draggedGroupId: draggedGid, targetEntry: .bot(targetBotId), allBotIds: ids)
            }

        default:
            break
        }
    }

    func dropUpdated(info: DropInfo) -> DropProposal? {
        coordinator.keepAlive()
        return DropProposal(operation: .move)
    }

    func dropExited(info: DropInfo) {
        if case .groupHeader(let gid) = target, coordinator.dropTargetGroupId == gid {
            coordinator.dropTargetGroupId = nil
        } else if case .emptyGroup(let gid) = target, coordinator.dropTargetGroupId == gid {
            coordinator.dropTargetGroupId = nil
        }
        coordinator.scheduleCleanup()
    }

    func performDrop(info: DropInfo) -> Bool {
        let dragged = coordinator.draggingItem
        let ids = allBotIds()

        if case .bot(let draggedId) = dragged {
            switch target {
            case .groupHeader(let gid), .emptyGroup(let gid):
                onMutate { $0.moveBotToGroup(botId: draggedId, groupId: gid, allBotIds: ids) }
            default:
                break
            }
        }
        coordinator.endDrag()
        return true
    }
}
