import SwiftUI

struct CollabSheetView: View {
    @Environment(\.dismiss) private var dismiss
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p
    var botId: String
    var peerId: String

    @State private var history: [ChatMessage] = []
    @State private var loading = false
    @State private var previewMedia: MessageMedia?

    private var botIdx: Int { max(0, hub.bots.firstIndex { $0.id == botId } ?? 0) }
    private var peerIdx: Int { max(0, hub.bots.firstIndex { $0.id == peerId } ?? 0) }
    private var botObj: BotStatus? { hub.bots.first { $0.id == botId } }
    private var peerObj: BotStatus? { hub.bots.first { $0.id == peerId } }
    private var botName: String { botObj?.displayName ?? botId }
    private var peerName: String { peerObj?.displayName ?? peerId }

    private var items: [ChatMessage] {
        let peerTag = "bot:\(peerId)"
        var map: [String: ChatMessage] = [:]
        for m in history { map[m.id] = m }
        for m in (hub.msgs[botId] ?? []) where (m.role == "bot_out" || m.role == "bot_in") && (m.from == peerTag || m.to == peerTag) {
            map[m.id] = m
        }
        return map.values.sorted { ($0.createdAt ?? "") < ($1.createdAt ?? "") }
    }

    var body: some View {
        let botCollab = p.botCollab(botId, botIdx, custom: botObj?.color)
        let peerCollab = p.botCollab(peerId, peerIdx, custom: peerObj?.color)
        HubSheetScaffold(
            title: hub.t("collabTitle", ["bot": botName, "peer": peerName]),
            onClose: { dismiss() }
        ) {
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 12) {
                    if loading && items.isEmpty {
                        ProgressView()
                            .controlSize(platformProgressControlSize)
                            .frame(maxWidth: .infinity)
                            .padding(.top, 40)
                    } else if items.isEmpty {
                        ContentUnavailableView(hub.t("collabEmpty"), systemImage: "bubble.left.and.bubble.right")
                            .frame(maxWidth: .infinity)
                            .padding(.top, 40)
                    } else {
                        ForEach(items) { m in
                            let isOut = m.role == "bot_out"
                            let collab = isOut ? botCollab : peerCollab
                            let senderId = isOut ? botId : peerId
                            let senderIdx = isOut ? botIdx : peerIdx
                            let senderObj = isOut ? botObj : peerObj
                            VStack(alignment: isOut ? .trailing : .leading, spacing: 4) {
                                HStack(spacing: 6) {
                                    if !isOut {
                                        BotAvatar(id: senderId, size: 16, index: senderIdx, avatar: senderObj?.avatar, color: senderObj?.color)
                                    }
                                    Text(isOut ? hub.t("delegateTo", ["peer": peerName]) : hub.t("fromPeer", ["peer": peerName]))
                                        .font(AppFont.font(.caption, weight: .semibold))
                                        .foregroundStyle(collab.ink)
                                    if isOut {
                                        BotAvatar(id: senderId, size: 16, index: senderIdx, avatar: senderObj?.avatar, color: senderObj?.color)
                                    }
                                }
                                MessageBubble(
                                    msg: m,
                                    soft: p.s1,
                                    showCollabHeader: false,
                                    bubbleColor: collab.bg,
                                    botId: botId,
                                    onPreviewMedia: { previewMedia = $0 }
                                )
                            }
                            .frame(maxWidth: .infinity, alignment: isOut ? .trailing : .leading)
                        }
                    }
                }
                .padding(16)
            }
            .background(p.page.ignoresSafeArea())
        }
        .hubSheetFrame(width: 520, height: 560)
        .sheet(item: $previewMedia) { media in
            MediaPreviewSheet(media: media)
                .environment(\.palette, p)
                .environment(\.colorScheme, p.dark ? .dark : .light)
        }
        .task(id: "\(botId)-\(peerId)") {
            loading = true
            history = (try? await hub.loadCollabMessages(botId, peerId: peerId)) ?? []
            loading = false
        }
    }
}
