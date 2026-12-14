import SwiftUI

struct StageBotSwitcherMenuContent: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var selectedBotId: String
    var onSelect: (String) -> Void

    var body: some View {
        let selection = Binding<String>(
            get: { selectedBotId },
            set: { nextId in
                if !nextId.isEmpty, nextId != selectedBotId {
                    onSelect(nextId)
                }
            }
        )
        Picker(hub.t("deskSwitchBot"), selection: selection) {
            ForEach(Array(hub.bots.enumerated()), id: \.element.id) { idx, bot in
                Label {
                    Text(bot.trimmedTag.isEmpty ? bot.displayName : "\(bot.displayName) · \(bot.trimmedTag)")
                } icon: {
                    if let img = botAvatarMenuImage(
                        id: bot.id,
                        size: 18,
                        index: idx,
                        avatar: bot.avatar,
                        color: bot.color,
                        eye: p.eye
                    ) {
                        Image(platform: img)
                            .renderingMode(.original)
                    } else {
                        Image(systemName: "bubble.left")
                    }
                }
                .tag(bot.id)
            }
        }
        .pickerStyle(.inline)
        .labelsHidden()
    }
}

struct StageBotSwitcher: View {
    @Environment(HubStore.self) private var hub
    @Environment(\.palette) private var p

    var selectedBotId: String
    var onSelect: (String) -> Void

    private var currentIndex: Int {
        hub.bots.firstIndex(where: { $0.id == selectedBotId }) ?? -1
    }

    private var currentBot: BotStatus? {
        currentIndex >= 0 ? hub.bots[currentIndex] : nil
    }

    var body: some View {
        if let bot = currentBot {
            let avatarImg = botAvatarMenuImage(
                id: bot.id,
                size: 18,
                index: currentIndex,
                avatar: bot.avatar,
                color: bot.color,
                eye: p.eye
            )
            HubToolbarImageMenu(
                title: bot.displayName,
                image: avatarImg,
                fallbackSystemImage: "bubble.left",
                helpText: hub.t("deskSwitchBot")
            ) {
                StageBotSwitcherMenuContent(selectedBotId: bot.id, onSelect: onSelect)
            }
            .sensoryFeedback(.selection, trigger: selectedBotId)
        }
    }
}
