import Foundation
import UserNotifications

final class NotificationService: UNNotificationServiceExtension {
    private let lock = NSLock()
    private var contentHandler: ((UNNotificationContent) -> Void)?
    private var fallbackContent: UNNotificationContent?

    private func deliverOnce(_ content: UNNotificationContent) {
        lock.lock()
        let handler = contentHandler
        contentHandler = nil
        fallbackContent = nil
        lock.unlock()
        handler?(content)
    }

    override func didReceive(
        _ request: UNNotificationRequest,
        withContentHandler contentHandler: @escaping (UNNotificationContent) -> Void
    ) {
        guard let mutable = request.content.mutableCopy() as? UNMutableNotificationContent else {
            contentHandler(request.content)
            return
        }
        let userInfo = mutable.userInfo
        let botId = userInfo["botId"] as? String
        let botName = userInfo["botName"] as? String
        let botAvatar = userInfo["botAvatar"] as? String
        let botColor = userInfo["botColor"] as? String
        let kind = userInfo["kind"] as? String

        let nextBadge = PebbleNotificationBadgeStore.recordRemoteNotification(
            botId: botId,
            kind: kind
        )
        mutable.badge = NSNumber(value: nextBadge)

        lock.lock()
        self.contentHandler = contentHandler
        self.fallbackContent = mutable
        lock.unlock()

        Task {
            let enhanced = await PebbleBotNotificationEnhancer.enhance(
                content: mutable,
                botId: botId,
                botName: botName,
                botAvatar: botAvatar,
                botColor: botColor
            )
            self.deliverOnce(enhanced)
        }
    }

    override func serviceExtensionTimeWillExpire() {
        lock.lock()
        let handler = contentHandler
        let fallback = fallbackContent
        contentHandler = nil
        fallbackContent = nil
        lock.unlock()
        if let handler, let fallback {
            handler(fallback)
        }
    }
}
