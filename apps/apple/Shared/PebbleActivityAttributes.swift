import Foundation
#if os(iOS)
import ActivityKit
import AppIntents
#endif

struct PebbleActivityAttributes: Codable {
    struct SubBotItem: Codable, Hashable {
        var taskId: String
        var label: String
        var avatar: String?
        var color: String?
        var phase: String
        var statusText: String

        init(taskId: String, label: String, avatar: String? = nil, color: String? = nil, phase: String, statusText: String) {
            self.taskId = taskId
            self.label = label
            self.avatar = avatar
            self.color = color
            self.phase = phase
            self.statusText = statusText
        }
    }

    struct BotItem: Codable, Hashable {
        var botId: String
        var botName: String
        var botAvatar: String?
        var botColor: String?
        var phase: String
        var statusText: String
        var startedAt: Double
        var summary: String?
        var recentTools: [String]?
        var activeSubBotCount: Int?
        var blockedSubBotCount: Int?

        init(
            botId: String,
            botName: String,
            botAvatar: String? = nil,
            botColor: String? = nil,
            phase: String,
            statusText: String,
            startedAt: Double,
            summary: String? = nil,
            recentTools: [String]? = nil,
            activeSubBotCount: Int? = nil,
            blockedSubBotCount: Int? = nil
        ) {
            self.botId = botId
            self.botName = botName
            self.botAvatar = botAvatar
            self.botColor = botColor
            self.phase = phase
            self.statusText = statusText
            self.startedAt = startedAt
            self.summary = summary
            self.recentTools = recentTools
            self.activeSubBotCount = activeSubBotCount
            self.blockedSubBotCount = blockedSubBotCount
        }
    }

    struct ContentState: Codable, Hashable {
        var phase: String
        var statusText: String
        var stepCount: Int
        var startedAt: Double
        var summary: String?
        var takeoverReason: String?
        var activeTaskCount: Int?
        var queuedCount: Int?
        var recentTools: [String]?
        var botId: String?
        var botName: String?
        var botAvatar: String?
        var botColor: String?
        var bots: [BotItem]?
        var totalActiveBots: Int?
        var subBots: [SubBotItem]?
        var overflowSubBotCount: Int?
        var blockedSubBotCount: Int?

        init(
            phase: String,
            statusText: String,
            stepCount: Int,
            startedAt: Double,
            summary: String? = nil,
            takeoverReason: String? = nil,
            activeTaskCount: Int? = nil,
            queuedCount: Int? = nil,
            recentTools: [String]? = nil,
            botId: String? = nil,
            botName: String? = nil,
            botAvatar: String? = nil,
            botColor: String? = nil,
            bots: [BotItem]? = nil,
            totalActiveBots: Int? = nil,
            subBots: [SubBotItem]? = nil,
            overflowSubBotCount: Int? = nil,
            blockedSubBotCount: Int? = nil
        ) {
            self.phase = phase
            self.statusText = statusText
            self.stepCount = stepCount
            self.startedAt = startedAt
            self.summary = summary
            self.takeoverReason = takeoverReason
            self.activeTaskCount = activeTaskCount
            self.queuedCount = queuedCount
            self.recentTools = recentTools
            self.botId = botId
            self.botName = botName
            self.botAvatar = botAvatar
            self.botColor = botColor
            self.bots = bots
            self.totalActiveBots = totalActiveBots
            self.subBots = subBots
            self.overflowSubBotCount = overflowSubBotCount
            self.blockedSubBotCount = blockedSubBotCount
        }

        var startedDate: Date {
            Date(timeIntervalSince1970: startedAt > 0 ? startedAt : 1_700_000_000)
        }
    }

    var kind: String
    var botId: String?
    var botName: String?
    var botAvatar: String?
    var botColor: String?
    var target: String?

    init(kind: String, botId: String? = nil, botName: String? = nil, botAvatar: String? = nil, botColor: String? = nil, target: String? = nil) {
        self.kind = kind
        self.botId = botId
        self.botName = botName
        self.botAvatar = botAvatar
        self.botColor = botColor
        self.target = target
    }
}

#if os(iOS)
extension PebbleActivityAttributes: ActivityAttributes {}
#endif

enum PebbleSharedStore {
    static let pendingInterruptDarwinName = "ai.pebble.pendingInterrupt"
    static let pendingInterruptNotification = Notification.Name("ai.pebble.pendingInterrupt")

    static var appGroupID: String {
        let bundleID = Bundle.main.bundleIdentifier ?? "local.pebble.mobile"
        if bundleID.hasSuffix(".LiveActivity") {
            let mainID = String(bundleID.dropLast(".LiveActivity".count))
            return "group.\(mainID)"
        }
        return "group.\(bundleID)"
    }

    private static var defaults: UserDefaults? { UserDefaults(suiteName: appGroupID) }

    static func setPendingInterrupt(botId: String?) {
        defaults?.set(botId, forKey: "pendingInterruptBotId")
        defaults?.synchronize()
        if let botId, !botId.isEmpty {
            NotificationCenter.default.post(name: pendingInterruptNotification, object: nil)
            CFNotificationCenterPostNotification(CFNotificationCenterGetDarwinNotifyCenter(), CFNotificationName(pendingInterruptDarwinName as CFString), nil, nil, true)
        }
    }

    static func consumePendingInterrupt() -> String? {
        guard let id = defaults?.string(forKey: "pendingInterruptBotId"), !id.isEmpty else { return nil }
        defaults?.removeObject(forKey: "pendingInterruptBotId")
        return id
    }

    static func setPreferredLang(_ lang: String) {
        defaults?.set(lang, forKey: "preferredLang")
    }

    static var isEnglish: Bool {
        if let saved = defaults?.string(forKey: "preferredLang"), !saved.isEmpty {
            return saved == "en"
        }
        let sys = Bundle.main.preferredLocalizations.first ?? Locale.preferredLanguages.first ?? "en"
        return !sys.lowercased().hasPrefix("zh")
    }
}

#if os(iOS)
struct InterruptBotIntent: LiveActivityIntent {
    static var title: LocalizedStringResource = "Interrupt Task"
    static var openAppWhenRun: Bool = true

    @Parameter(title: "Bot ID")
    var botId: String

    init() { self.botId = "" }
    init(botId: String) { self.botId = botId }

    func perform() async throws -> some IntentResult {
        if !botId.isEmpty { PebbleSharedStore.setPendingInterrupt(botId: botId) }
        return .result()
    }
}
#endif
