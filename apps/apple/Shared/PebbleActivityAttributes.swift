import ActivityKit
import AppIntents
import Foundation

struct PebbleActivityAttributes: ActivityAttributes {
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

        init(
            phase: String,
            statusText: String,
            stepCount: Int,
            startedAt: Double,
            summary: String? = nil,
            takeoverReason: String? = nil,
            activeTaskCount: Int? = nil,
            queuedCount: Int? = nil,
            recentTools: [String]? = nil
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
        }

        var startedDate: Date {
            Date(timeIntervalSince1970: startedAt)
        }
    }

    var kind: String
    var botId: String?
    var botName: String?
    var botAvatar: String?
    var botColor: String?
    var target: String?

    init(
        kind: String,
        botId: String? = nil,
        botName: String? = nil,
        botAvatar: String? = nil,
        botColor: String? = nil,
        target: String? = nil
    ) {
        self.kind = kind
        self.botId = botId
        self.botName = botName
        self.botAvatar = botAvatar
        self.botColor = botColor
        self.target = target
    }
}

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

    private static var defaults: UserDefaults? {
        UserDefaults(suiteName: appGroupID)
    }

    static func setPendingInterrupt(botId: String?) {
        defaults?.set(botId, forKey: "pendingInterruptBotId")
        defaults?.synchronize()
        if let botId, !botId.isEmpty {
            NotificationCenter.default.post(name: pendingInterruptNotification, object: nil)
            CFNotificationCenterPostNotification(
                CFNotificationCenterGetDarwinNotifyCenter(),
                CFNotificationName(pendingInterruptDarwinName as CFString),
                nil,
                nil,
                true
            )
        }
    }

    static func consumePendingInterrupt() -> String? {
        guard let id = defaults?.string(forKey: "pendingInterruptBotId"), !id.isEmpty else {
            return nil
        }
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

struct InterruptBotIntent: LiveActivityIntent {
    static var title: LocalizedStringResource = "Interrupt Task"
    static var openAppWhenRun: Bool = true

    @Parameter(title: "Bot ID")
    var botId: String

    init() {
        self.botId = ""
    }

    init(botId: String) {
        self.botId = botId
    }

    func perform() async throws -> some IntentResult {
        if !botId.isEmpty {
            PebbleSharedStore.setPendingInterrupt(botId: botId)
        }
        return .result()
    }
}
