import SwiftUI; import UniformTypeIdentifiers
struct BotListPinnedDivider: View {
    @Environment(\.palette) private var p; var body: some View { Rectangle().fill(p.s2).frame(height: 1).padding(.horizontal, 10).padding(.vertical, 5).accessibilityHidden(true) }
}
struct BotGroupHeaderRow: View {
    @Environment(\.palette) private var p; let group: BotGroup; let memberCount: Int; let hasAttention: Bool; let hasUnread: Bool; let isDropTarget: Bool; let isDragging: Bool; let toggleAccessibilityLabel: String; let onToggle: () -> Void
    var body: some View {
        Button(action: onToggle) {
            HStack(spacing: 6) {
                Image(systemName: "chevron.right").font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.mute).rotationEffect(.degrees(group.collapsed ? 0 : 90)).animation(.spring(response: 0.24, dampingFraction: 0.84), value: group.collapsed)
                Text(group.name).font(AppFont.font(.caption, weight: .semibold)).foregroundStyle(p.text2).lineLimit(1)
                if group.collapsed && memberCount > 0 { Text("\(memberCount)").font(AppFont.font(.caption)).monospacedDigit().foregroundStyle(p.mute) }
                Spacer(minLength: 4)
                if group.collapsed {
                    if hasAttention { Circle().fill(p.busy).frame(width: 7, height: 7) } else if hasUnread { Circle().fill(p.danger).frame(width: 7, height: 7) }
                }
            }.padding(.horizontal, 10).padding(.vertical, 6).frame(minHeight: platformIsTouch ? platformMinHitTarget : 28).contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .background(RoundedRectangle(cornerRadius: 10, style: .continuous) .fill(isDropTarget ? p.sel : Color.clear)).overlay(RoundedRectangle(cornerRadius: 10, style: .continuous) .strokeBorder(isDropTarget ? p.accent : Color.clear, lineWidth: 1.5)).opacity(isDragging ? 0.38 : 1).scaleEffect(isDragging ? 0.985 : 1).animation(.spring(response: 0.24, dampingFraction: 0.86), value: isDropTarget).animation(.spring(response: 0.24, dampingFraction: 0.86), value: isDragging).accessibilityLabel("\(group.name), \(toggleAccessibilityLabel)").accessibilityIdentifier("bot.group.\(group.id)")
    }
}
struct BotGroupEmptyDropRow: View {
    @Environment(\.palette) private var p; let hint: String; let isDropTarget: Bool; var body: some View { Text(hint).font(AppFont.font(.caption)).foregroundStyle(isDropTarget ? p.text : p.mute).frame(maxWidth: .infinity, alignment: .leading).padding(.horizontal, 12).padding(.vertical, 10).background(RoundedRectangle(cornerRadius: 10, style: .continuous) .fill(isDropTarget ? p.sel : Color.clear)).overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(isDropTarget ? p.accent : p.s2, style: StrokeStyle(lineWidth: 1, dash: [4, 3]))).padding(.horizontal, 4).padding(.vertical, 2).animation(.spring(response: 0.22, dampingFraction: 0.86), value: isDropTarget) }
}
enum BotDropTargetKind: Equatable { case pinned(String); case bot(String); case groupHeader(String); case emptyGroup(String) }
@MainActor final class BotDragCoordinator: ObservableObject {
    @Published var draggingItem: BotDragPayload?
    @Published var dropTargetGroupId: String?
    @Published var dropTargetBotId: String?
    private var cleanupTask: Task<Void, Never>?
    func beginDrag(_ item: BotDragPayload) { cleanupTask?.cancel(); draggingItem = item; dropTargetGroupId = nil; dropTargetBotId = nil }; func keepAlive() { cleanupTask?.cancel() }
    func scheduleCleanup() {
        cleanupTask?.cancel()
        cleanupTask = Task { @MainActor [weak self] in
            try? await Task.sleep(nanoseconds: 220_000_000); guard !Task.isCancelled else { return }; self?.endDrag()
        }
    }
    func endDrag() { cleanupTask?.cancel(); draggingItem = nil; dropTargetGroupId = nil; dropTargetBotId = nil }
}
struct BotListDropDelegate: DropDelegate {
    static var botRowAcceptedTypes: [UTType] { [HubComposerImageDragPayload.utType, .text] }

    let target: BotDropTargetKind?
    let coordinator: BotDragCoordinator
    let allBotIds: () -> [String]
    let onMutate: ((inout BotListLayoutState) -> Bool) -> Void
    var targetBotId: String? = nil
    var onDropComposerImage: (@MainActor @Sendable (HubComposerImageDragPayload, String) -> Void)? = nil

    private func isComposerImageDrop(_ info: DropInfo) -> Bool {
        guard targetBotId != nil, onDropComposerImage != nil else { return false }
        return info.hasItemsConforming(to: [HubComposerImageDragPayload.utType])
    }

    func validateDrop(info: DropInfo) -> Bool {
        if coordinator.draggingItem != nil {
            return target != nil
        }
        if let targetBotId, isComposerImageDrop(info) {
            if let active = HubComposerAttachmentDragCoordinator.shared.currentDragIfFresh {
                return active.canDropOnBot(targetBotId: targetBotId)
            }
            return true
        }
        return target != nil && info.hasItemsConforming(to: [UTType.text])
    }

    func dropEntered(info: DropInfo) {
        if let dragged = coordinator.draggingItem {
            coordinator.keepAlive()
            coordinator.dropTargetBotId = nil
            guard let target else { return }
            let ids = allBotIds()
            switch (dragged, target) {
            case (.pinned(let draggedId), .pinned(let targetId)): coordinator.dropTargetGroupId = nil; onMutate { $0.reorderPinned(draggedId: draggedId, targetId: targetId, validBotIds: ids) }
            case (.bot(let draggedId), .bot(let targetId)): coordinator.dropTargetGroupId = nil; onMutate { $0.reorderManualBot(draggedId: draggedId, targetBotId: targetId, allBotIds: ids) }
            case (.bot, .groupHeader(let gid)), (.bot, .emptyGroup(let gid)): coordinator.dropTargetGroupId = gid
            case (.group(let draggedGid), .groupHeader(let targetGid)): coordinator.dropTargetGroupId = nil; onMutate { $0.reorderManualGroup(draggedGroupId: draggedGid, targetEntry: .group(targetGid), allBotIds: ids) }
            case (.group(let draggedGid), .bot(let targetBotId)):
                coordinator.dropTargetGroupId = nil
                onMutate { state in
                    if let ownerGid = state.groupId(for: targetBotId) { return state.reorderManualGroup(draggedGroupId: draggedGid, targetEntry: .group(ownerGid), allBotIds: ids) }
                    return state.reorderManualGroup(draggedGroupId: draggedGid, targetEntry: .bot(targetBotId), allBotIds: ids)
                }
            default: break
            }
            return
        }
        if let targetBotId, isComposerImageDrop(info) {
            if let active = HubComposerAttachmentDragCoordinator.shared.currentDragIfFresh {
                if active.canDropOnBot(targetBotId: targetBotId) {
                    coordinator.dropTargetBotId = targetBotId
                } else if coordinator.dropTargetBotId == targetBotId {
                    coordinator.dropTargetBotId = nil
                }
            } else {
                coordinator.dropTargetBotId = targetBotId
            }
        }
    }

    func dropUpdated(info: DropInfo) -> DropProposal? {
        if coordinator.draggingItem != nil {
            coordinator.keepAlive()
            return DropProposal(operation: target != nil ? .move : .forbidden)
        }
        if let targetBotId, isComposerImageDrop(info) {
            if let active = HubComposerAttachmentDragCoordinator.shared.currentDragIfFresh,
               !active.canDropOnBot(targetBotId: targetBotId) {
                if coordinator.dropTargetBotId == targetBotId { coordinator.dropTargetBotId = nil }
                return DropProposal(operation: .forbidden)
            }
            if coordinator.dropTargetBotId != targetBotId {
                coordinator.dropTargetBotId = targetBotId
            }
            return DropProposal(operation: .move)
        }
        return nil
    }

    func dropExited(info: DropInfo) {
        if let targetBotId, coordinator.dropTargetBotId == targetBotId {
            coordinator.dropTargetBotId = nil
        }
        if case .groupHeader(let gid) = target, coordinator.dropTargetGroupId == gid {
            coordinator.dropTargetGroupId = nil
        } else if case .emptyGroup(let gid) = target, coordinator.dropTargetGroupId == gid {
            coordinator.dropTargetGroupId = nil
        }
        if coordinator.draggingItem != nil {
            coordinator.scheduleCleanup()
        }
    }

    func performDrop(info: DropInfo) -> Bool {
        if let dragged = coordinator.draggingItem {
            let ids = allBotIds()
            if case .bot(let draggedId) = dragged, let target {
                switch target {
                case .groupHeader(let gid), .emptyGroup(let gid): onMutate { $0.moveBotToGroup(botId: draggedId, groupId: gid, allBotIds: ids) }
                default: break
                }
            }
            coordinator.endDrag()
            return true
        }
        guard let targetBotId, let onDropComposerImage, isComposerImageDrop(info) else {
            coordinator.dropTargetBotId = nil
            return false
        }
        coordinator.dropTargetBotId = nil
        if let active = HubComposerAttachmentDragCoordinator.shared.currentDragIfFresh {
            HubComposerAttachmentDragCoordinator.shared.clearDrag()
            guard active.canDropOnBot(targetBotId: targetBotId) else { return false }
            onDropComposerImage(active, targetBotId)
            return true
        }
        if let provider = info.itemProviders(for: [HubComposerImageDragPayload.utType]).first {
            let typeId = HubComposerImageDragPayload.utType.identifier
            provider.loadDataRepresentation(forTypeIdentifier: typeId) { data, _ in
                guard let data, let decoded = HubComposerImageDragPayload.decode(data) else { return }
                Task { @MainActor in
                    HubComposerAttachmentDragCoordinator.shared.clearDrag()
                    guard decoded.canDropOnBot(targetBotId: targetBotId) else { return }
                    onDropComposerImage(decoded, targetBotId)
                }
            }
            return true
        }
        return false
    }
}

struct BotRowDragDropModifier: ViewModifier {
    @Environment(\.palette) private var p

    let botId: String
    let payload: BotDragPayload?
    let dropTarget: BotDropTargetKind?
    @ObservedObject var coordinator: BotDragCoordinator
    let allBotIds: () -> [String]
    let onMutate: ((inout BotListLayoutState) -> Bool) -> Void
    let onDropComposerImage: @MainActor @Sendable (HubComposerImageDragPayload, String) -> Void

    func body(content: Content) -> some View {
        let isDragging = payload != nil && coordinator.draggingItem == payload
        let isAttachmentDropTarget = coordinator.dropTargetBotId == botId
        let highlighted = content
            .background(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .fill(isAttachmentDropTarget ? p.sel : Color.clear)
            )
            .overlay(
                RoundedRectangle(cornerRadius: 12, style: .continuous)
                    .strokeBorder(isAttachmentDropTarget ? p.accent : Color.clear, lineWidth: 1.5)
            )
            .animation(.spring(response: 0.22, dampingFraction: 0.86), value: isAttachmentDropTarget)
        let delegate = BotListDropDelegate(
            target: dropTarget,
            coordinator: coordinator,
            allBotIds: allBotIds,
            onMutate: onMutate,
            targetBotId: botId,
            onDropComposerImage: onDropComposerImage
        )
        if let payload, dropTarget != nil {
            highlighted
                .opacity(isDragging ? 0.38 : 1)
                .scaleEffect(isDragging ? 0.985 : 1)
                .animation(.spring(response: 0.24, dampingFraction: 0.86), value: isDragging)
                .onDrag {
                    coordinator.beginDrag(payload)
                    return NSItemProvider(object: payload.encoded as NSString)
                }
                .onDrop(of: BotListDropDelegate.botRowAcceptedTypes, delegate: delegate)
        } else {
            highlighted
                .onDrop(of: BotListDropDelegate.botRowAcceptedTypes, delegate: delegate)
        }
    }
}
