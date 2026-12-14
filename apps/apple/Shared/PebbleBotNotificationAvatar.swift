import CoreGraphics
import Foundation
import ImageIO
import UniformTypeIdentifiers
import UserNotifications
#if canImport(Intents)
import Intents
#endif

struct PebbleNotificationBotProfile: Codable, Equatable, Sendable {
    var id: String
    var name: String
    var avatar: String
    var color: String
    var index: Int
}

enum PebbleNotificationAppGroup {
    static var identifier: String {
        let bundleID = Bundle.main.bundleIdentifier ?? "local.pebble.mobile"
        for suffix in [".LiveActivity", ".NotificationService"] {
            if bundleID.hasSuffix(suffix) {
                let mainID = String(bundleID.dropLast(suffix.count))
                return "group.\(mainID)"
            }
        }
        return "group.\(bundleID)"
    }
}

enum PebbleNotificationBotCache {
    private static let storageKey = "pebble.notification.botProfiles.v1"

    static func save(_ profiles: [PebbleNotificationBotProfile], defaults: UserDefaults? = nil) {
        let store = defaults ?? UserDefaults(suiteName: PebbleNotificationAppGroup.identifier)
        guard let store else { return }
        var map: [String: PebbleNotificationBotProfile] = [:]
        map.reserveCapacity(profiles.count)
        for p in profiles where !p.id.isEmpty {
            map[p.id] = p
        }
        if let data = try? JSONEncoder().encode(map) {
            store.set(data, forKey: storageKey)
        }
    }

    static func profile(for botId: String, defaults: UserDefaults? = nil) -> PebbleNotificationBotProfile? {
        let clean = botId.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !clean.isEmpty else { return nil }
        let store = defaults ?? UserDefaults(suiteName: PebbleNotificationAppGroup.identifier)
        guard let data = store?.data(forKey: storageKey),
              let map = try? JSONDecoder().decode([String: PebbleNotificationBotProfile].self, from: data) else {
            return nil
        }
        return map[clean]
    }
}

func computeAppBadgeCount(
    unread: [String: Int],
    takeoverCount: Int,
    approvalCount: Int,
    questionCount: Int,
    secretCount: Int
) -> Int {
    let unreadTotal = unread.values.reduce(0) { $0 + max(0, $1) }
    return unreadTotal
        + max(0, takeoverCount)
        + max(0, approvalCount)
        + max(0, questionCount)
        + max(0, secretCount)
}

enum PebbleNotificationBadgeStore {
    private static let badgeCountKey = "pebble.notification.badgeCount.v1"
    private static let pendingBotUnreadKey = "pebble.notification.pendingBotUnread.v1"

    private static func resolvedDefaults(_ defaults: UserDefaults?) -> UserDefaults? {
        defaults ?? UserDefaults(suiteName: PebbleNotificationAppGroup.identifier)
    }

    static func currentCount(defaults: UserDefaults? = nil) -> Int {
        guard let store = resolvedDefaults(defaults) else { return 0 }
        return max(0, store.integer(forKey: badgeCountKey))
    }

    static func syncAuthoritative(totalCount: Int, defaults: UserDefaults? = nil) {
        guard let store = resolvedDefaults(defaults) else { return }
        store.set(max(0, totalCount), forKey: badgeCountKey)
    }

    @discardableResult
    static func recordRemoteNotification(
        botId: String?,
        kind: String?,
        defaults: UserDefaults? = nil
    ) -> Int {
        guard let store = resolvedDefaults(defaults) else { return 1 }
        let next = max(0, store.integer(forKey: badgeCountKey)) + 1
        store.set(next, forKey: badgeCountKey)

        let cleanBotId = (botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let normalizedKind = (kind ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let tracksAsBotMessage = normalizedKind.isEmpty
            || normalizedKind == "bot_message"
            || normalizedKind == "routine_error"
        if tracksAsBotMessage, !cleanBotId.isEmpty {
            var pending = loadPendingBotUnread(from: store)
            pending[cleanBotId, default: 0] += 1
            savePendingBotUnread(pending, to: store)
        }
        return next
    }

    static func consumePendingBotUnread(defaults: UserDefaults? = nil) -> [String: Int] {
        guard let store = resolvedDefaults(defaults) else { return [:] }
        let pending = loadPendingBotUnread(from: store)
        if !pending.isEmpty {
            store.removeObject(forKey: pendingBotUnreadKey)
        }
        return pending
    }

    private static func loadPendingBotUnread(from store: UserDefaults) -> [String: Int] {
        guard let data = store.data(forKey: pendingBotUnreadKey),
              let decoded = try? JSONDecoder().decode([String: Int].self, from: data) else {
            return [:]
        }
        return decoded
    }

    private static func savePendingBotUnread(_ map: [String: Int], to store: UserDefaults) {
        if map.isEmpty {
            store.removeObject(forKey: pendingBotUnreadKey)
        } else if let data = try? JSONEncoder().encode(map) {
            store.set(data, forKey: pendingBotUnreadKey)
        }
    }
}

enum PebbleBotAvatarRenderer {
    static let paletteColors = ["#d9774b", "#e0a23a", "#7fa14a", "#7aaa98", "#5b8bb5", "#9a7bc0", "#c4605e"]
    static let validAvatars = ["blob", "pebble-1", "pebble-2", "pebble-3", "pebble-4", "pebble-5", "pebble-6", "pebble-7"]

    private static let legacyAvatarMap: [String: String] = [
        "squircle": "pebble-1",
        "cat": "pebble-2",
        "bear": "pebble-3",
        "cloud": "pebble-4",
        "ghost": "pebble-5",
        "star": "pebble-6",
        "sprout": "pebble-7",
    ]

    private static let variantSeeds: [String: String] = [
        "pebble-1": "pebble-v6",
        "pebble-2": "pebble-v1",
        "pebble-3": "pebble-v30",
        "pebble-4": "pebble-v11",
        "pebble-5": "pebble-v21",
        "pebble-6": "pebble-v17",
        "pebble-7": "pebble-v15",
    ]

    private struct Mulberry32 {
        private var a: UInt32
        init(seed: UInt32) { self.a = seed }
        mutating func next() -> Double {
            a = a &+ 0x6d2b79f5
            var t = a
            t = (t ^ (t >> 15)) &* (t | 1)
            t ^= t &+ ((t ^ (t >> 7)) &* (t | 61))
            let out = t ^ (t >> 14)
            return Double(out) / 4294967296.0
        }
    }

    private struct Vert {
        var s: Double
        var d: Double
        var p: Double
    }

    private struct Params {
        var n: Int
        var verts: [Vert]
        var rot0: Double
        var tilt: Double
        var sx: Double
        var corner: Double
        var side: Double
        var lookEvery: Double
        var lookOff: Double
        var lookSeed: UInt32
        var bob: Double
    }

    static func fnv1a(_ s: String) -> UInt32 {
        var h: UInt32 = 2166136261
        for u in s.utf16 {
            h = (h ^ UInt32(u)) &* 16777619
        }
        return h
    }

    static func normalizeAvatar(_ raw: String?) -> String {
        let s = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if s.isEmpty || s == "blob" { return "blob" }
        if let mapped = legacyAvatarMap[s] { return mapped }
        return validAvatars.contains(s) ? s : "blob"
    }

    static func normalizeHex(_ raw: String?) -> String? {
        let clean = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        guard clean.count == 7, clean.hasPrefix("#") else { return nil }
        let hexDigits = CharacterSet(charactersIn: "0123456789abcdef")
        guard clean.dropFirst().unicodeScalars.allSatisfy({ hexDigits.contains($0) }) else { return nil }
        return clean
    }

    static func resolveColorHex(botId: String, index: Int = -1, custom: String? = nil) -> String {
        if let c = normalizeHex(custom) { return c }
        let h = fnv1a(botId.isEmpty ? "?" : botId)
        let idx = index >= 0 ? index % paletteColors.count : Int(h % UInt32(paletteColors.count))
        return paletteColors[idx]
    }

    static func resolveSeed(botId: String, avatar: String?) -> String {
        let kind = normalizeAvatar(avatar)
        if kind != "blob", let seed = variantSeeds[kind] {
            return seed
        }
        return botId.isEmpty ? "?" : botId
    }

    private static func parseRGB(_ hex: String) -> (CGFloat, CGFloat, CGFloat) {
        var s = hex.trimmingCharacters(in: .whitespacesAndNewlines)
        if s.hasPrefix("#") { s.removeFirst() }
        if s.count == 3 { s = s.map { "\($0)\($0)" }.joined() }
        let v = UInt32(s, radix: 16) ?? 0
        return (
            CGFloat((v >> 16) & 0xff) / 255.0,
            CGFloat((v >> 8) & 0xff) / 255.0,
            CGFloat(v & 0xff) / 255.0
        )
    }

    private static func mixRGB(
        _ a: (CGFloat, CGFloat, CGFloat),
        _ b: (CGFloat, CGFloat, CGFloat),
        weightA: CGFloat
    ) -> (CGFloat, CGFloat, CGFloat) {
        let w = max(0, min(1, weightA))
        return (
            a.0 * w + b.0 * (1 - w),
            a.1 * w + b.1 * (1 - w),
            a.2 * w + b.2 * (1 - w)
        )
    }

    private static func lerp(_ a: Double, _ b: Double, _ t: Double) -> Double {
        a + (b - a) * t
    }

    private static func params(for seed: String) -> Params {
        let key = seed.isEmpty ? "?" : seed
        var r = Mulberry32(seed: fnv1a(key))
        let q = r.next()
        let n: Int = q < 0.6 ? 4 : (q < 0.85 ? 5 : 6)
        var verts: [Vert] = []
        verts.reserveCapacity(n)
        for _ in 0..<n {
            verts.append(Vert(
                s: 0.86 + r.next() * 0.24,
                d: (r.next() - 0.5) * 0.35,
                p: r.next() * 6.28
            ))
        }
        _ = r.next()
        let sign: Double = r.next() < 0.5 ? -1 : 1
        let tilt = sign * lerp(6, 12, r.next()) / 57.3
        _ = r.next()
        let sx = lerp(0.95, 1.08, r.next())
        let corner = lerp(0.36, 0.44, r.next())
        _ = r.next() // breath
        _ = r.next() // blinkEvery
        _ = r.next() // blinkOff
        let lookEvery = 2.2 + r.next() * 3.0
        let lookOff = r.next() * 10.0
        let bob = r.next() * 6.28
        return Params(
            n: n,
            verts: verts,
            rot0: .pi / 2 - .pi / Double(n),
            tilt: tilt,
            sx: sx,
            corner: corner,
            side: -sign,
            lookEvery: lookEvery,
            lookOff: lookOff,
            lookSeed: fnv1a(key + "#l"),
            bob: bob
        )
    }

    private static let pngCache: NSCache<NSString, NSData> = {
        let c = NSCache<NSString, NSData>()
        c.countLimit = 64
        return c
    }()

    static func renderPNG(
        botId: String,
        avatar: String? = nil,
        color: String? = nil,
        index: Int = -1,
        pixelSize: Int = 192
    ) -> Data? {
        let size = max(64, min(512, pixelSize))
        let hex = resolveColorHex(botId: botId, index: index, custom: color)
        let normAvatar = normalizeAvatar(avatar)
        let cacheKey = "\(botId)|\(normAvatar)|\(hex)|\(size)" as NSString
        if let cached = pngCache.object(forKey: cacheKey) {
            return cached as Data
        }

        let colorSpace = CGColorSpace(name: CGColorSpace.sRGB) ?? CGColorSpaceCreateDeviceRGB()
        let bitmapInfo = CGImageAlphaInfo.premultipliedLast.rawValue
        guard let ctx = CGContext(
            data: nil,
            width: size,
            height: size,
            bitsPerComponent: 8,
            bytesPerRow: size * 4,
            space: colorSpace,
            bitmapInfo: bitmapInfo
        ) else {
            return nil
        }

        ctx.setAllowsAntialiasing(true)
        ctx.setShouldAntialias(true)
        ctx.interpolationQuality = .high

        // Flip to top-left origin so geometry & rotations match SwiftUI Canvas 1:1.
        let dim = CGFloat(size)
        ctx.translateBy(x: 0, y: dim)
        ctx.scaleBy(x: 1, y: -1)

        let blobRGB = parseRGB(hex)
        let bgRGB = mixRGB(blobRGB, (1, 1, 1), weightA: 0.16)
        let eyeRGB = parseRGB("#1c1917")

        // Soft ceramic glaze backing filling the canvas so both iOS circular masks and macOS rounded-rect thumbnails have clean edges.
        ctx.setFillColor(red: bgRGB.0, green: bgRGB.1, blue: bgRGB.2, alpha: 1.0)
        ctx.fill(CGRect(x: 0, y: 0, width: dim, height: dim))

        // Inset Pebble to 78% inside the circle so tilted corners never clip against the circular mask.
        let innerScale: CGFloat = 0.78
        let inset = dim * (1.0 - innerScale) / 2.0
        ctx.saveGState()
        ctx.translateBy(x: inset, y: inset)
        drawPebble(
            in: ctx,
            canvasDim: dim * innerScale,
            params: params(for: resolveSeed(botId: botId, avatar: normAvatar)),
            blobRGB: blobRGB,
            eyeRGB: eyeRGB
        )
        ctx.restoreGState()

        guard let cgImage = ctx.makeImage() else { return nil }
        let out = NSMutableData()
        guard let dest = CGImageDestinationCreateWithData(out, UTType.png.identifier as CFString, 1, nil) else {
            return nil
        }
        CGImageDestinationAddImage(dest, cgImage, nil)
        guard CGImageDestinationFinalize(dest) else { return nil }
        let data = out as Data
        pngCache.setObject(data as NSData, forKey: cacheKey)
        return data
    }

    static func renderTransparentCGImage(
        botId: String,
        avatar: String? = nil,
        color: String? = nil,
        index: Int = -1,
        pixelSize: Int = 48
    ) -> CGImage? {
        let size = max(16, min(256, pixelSize))
        let hex = resolveColorHex(botId: botId, index: index, custom: color)
        let normAvatar = normalizeAvatar(avatar)
        let colorSpace = CGColorSpace(name: CGColorSpace.sRGB) ?? CGColorSpaceCreateDeviceRGB()
        let bitmapInfo = CGImageAlphaInfo.premultipliedLast.rawValue
        guard let ctx = CGContext(
            data: nil,
            width: size,
            height: size,
            bitsPerComponent: 8,
            bytesPerRow: size * 4,
            space: colorSpace,
            bitmapInfo: bitmapInfo
        ) else {
            return nil
        }

        ctx.setAllowsAntialiasing(true)
        ctx.setShouldAntialias(true)
        ctx.interpolationQuality = .high

        let dim = CGFloat(size)
        ctx.translateBy(x: 0, y: dim)
        ctx.scaleBy(x: 1, y: -1)

        drawPebble(
            in: ctx,
            canvasDim: dim,
            params: params(for: resolveSeed(botId: botId, avatar: normAvatar)),
            blobRGB: parseRGB(hex),
            eyeRGB: parseRGB("#1c1917")
        )
        return ctx.makeImage()
    }

    private static func drawPebble(
        in ctx: CGContext,
        canvasDim: CGFloat,
        params P: Params,
        blobRGB: (CGFloat, CGFloat, CGFloat),
        eyeRGB: (CGFloat, CGFloat, CGFloat)
    ) {
        let k = Double(canvasDim) / 100.0
        let circ: Double = switch P.n {
        case 3: 54
        case 4: 49
        case 5: 46
        default: 45
        }
        let bobY = sin(P.bob) * 0.6
        let asym = 0.35

        var pts: [CGPoint] = []
        pts.reserveCapacity(P.n)
        var minX = Double.infinity, maxX = -Double.infinity
        var minY = Double.infinity, maxY = -Double.infinity
        for i in 0..<P.n {
            let v = P.verts[i]
            let a = P.rot0 + (Double(i) / Double(P.n)) * .pi * 2.0 + v.d * asym * 0.5
            let rr = circ * (1.0 + (v.s - 1.0) * asym)
            let px = cos(a) * rr * P.sx
            let py = sin(a) * rr / P.sx
            minX = min(minX, px); maxX = max(maxX, px)
            minY = min(minY, py); maxY = max(maxY, py)
            pts.append(CGPoint(x: px, y: py))
        }
        let ox = 50.0 - (minX + maxX) / 2.0
        let oy = 50.0 + bobY - (minY + maxY) / 2.0
        for i in 0..<P.n {
            pts[i] = CGPoint(x: (pts[i].x + ox) * k, y: (pts[i].y + oy) * k)
        }

        let c = CGFloat(min(0.5, P.corner))
        func cut(_ a: CGPoint, _ b: CGPoint) -> CGPoint {
            CGPoint(x: a.x + (b.x - a.x) * c, y: a.y + (b.y - a.y) * c)
        }

        let bodyPath = CGMutablePath()
        for i in 0..<P.n {
            let prev = pts[(i - 1 + P.n) % P.n]
            let curr = pts[i]
            let next = pts[(i + 1) % P.n]
            let p1 = cut(curr, prev)
            let p2 = cut(curr, next)
            if i == 0 {
                bodyPath.move(to: p1)
            } else {
                bodyPath.addLine(to: p1)
            }
            bodyPath.addQuadCurve(to: p2, control: curr)
        }
        bodyPath.closeSubpath()

        let bodyRotRad = CGFloat((P.tilt * 57.3 + sin(P.bob) * 1.5) * .pi / 180.0)
        ctx.saveGState()
        ctx.translateBy(x: CGFloat(50.0 * k), y: CGFloat(50.0 * k))
        ctx.rotate(by: bodyRotRad)
        ctx.translateBy(x: CGFloat(-50.0 * k), y: CGFloat(-50.0 * k))
        ctx.setFillColor(red: blobRGB.0, green: blobRGB.1, blue: blobRGB.2, alpha: 1.0)
        ctx.addPath(bodyPath)
        ctx.fillPath()
        ctx.restoreGState()

        // Eyes at t = 0 with open eyes (blink = 1.0) so static avatars always look alert.
        let seg = P.lookOff / P.lookEvery
        let idx = Int(floor(seg))
        let f = seg - Double(idx)
        func target(_ i: Int) -> (Double, Double) {
            let seed = P.lookSeed ^ UInt32(truncatingIfNeeded: (i &+ 1) &* 2654435761)
            var q = Mulberry32(seed: seed)
            let r1 = q.next()
            let r2 = q.next()
            let r3 = q.next()
            return (P.side * (3.0 + r1 * 6.0) - (r2 < 0.2 ? P.side * 8.0 : 0.0), -2.0 + r3 * 4.0)
        }
        let a = target(idx)
        let b = target(idx + 1)
        let e = f < 0.85 ? 0.0 : (1.0 - cos((f - 0.85) / 0.15 * .pi)) / 2.0
        let lx = lerp(a.0, b.0, e)
        let ly = lerp(a.1, b.1, e)

        let ew = 5.0
        let eh = 9.5
        let gap = 19.0
        let leanRad = CGFloat((-P.side * 14.0) * .pi / 180.0)
        let ex = 50.0 + lx
        let ey = 47.0 + bobY + ly
        let rx = min(ew, eh)

        ctx.setFillColor(red: eyeRGB.0, green: eyeRGB.1, blue: eyeRGB.2, alpha: 1.0)
        for cx in [ex - gap / 2.0, ex + gap / 2.0] {
            ctx.saveGState()
            ctx.translateBy(x: CGFloat(cx * k), y: CGFloat(ey * k))
            ctx.rotate(by: leanRad)
            let rect = CGRect(x: -ew * k, y: -eh * k, width: ew * 2.0 * k, height: eh * 2.0 * k)
            let eyePath = CGPath(roundedRect: rect, cornerWidth: CGFloat(rx * k), cornerHeight: CGFloat(rx * k), transform: nil)
            ctx.addPath(eyePath)
            ctx.fillPath()
            ctx.restoreGState()
        }
    }
}

enum PebbleBotNotificationEnhancer {
    static func resolveSenderAndSubtitle(
        title: String,
        subtitle: String,
        botName: String?,
        botId: String
    ) -> (senderName: String, subtitle: String) {
        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedSub = subtitle.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedBot = (botName ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let sender = !trimmedBot.isEmpty ? trimmedBot : (!trimmedTitle.isEmpty ? trimmedTitle : botId)

        if !trimmedSub.isEmpty || trimmedTitle.isEmpty || trimmedTitle == sender {
            return (sender, trimmedSub)
        }
        if trimmedTitle.hasPrefix(sender) {
            var rest = String(trimmedTitle.dropFirst(sender.count))
                .trimmingCharacters(in: .whitespacesAndNewlines)
            for sep in ["·", "-", ":", "—", "•"] {
                if rest.hasPrefix(sep) {
                    rest = String(rest.dropFirst(sep.count)).trimmingCharacters(in: .whitespacesAndNewlines)
                    break
                }
            }
            if !rest.isEmpty {
                return (sender, rest)
            }
        }
        return (sender, trimmedTitle)
    }

    static func enhance(
        content: UNMutableNotificationContent,
        botId: String?,
        botName: String? = nil,
        botAvatar: String? = nil,
        botColor: String? = nil,
        botIndex: Int = -1
    ) async -> UNNotificationContent {
        let cleanBotId = (botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !cleanBotId.isEmpty else { return content }

        let cached = PebbleNotificationBotCache.profile(for: cleanBotId)
        let effectiveName = (botName?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 }
            ?? cached?.name
        let effectiveAvatar = (botAvatar?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 }
            ?? cached?.avatar
        let effectiveColor = (botColor?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 }
            ?? cached?.color
        let effectiveIndex = botIndex >= 0 ? botIndex : (cached?.index ?? -1)

        if content.threadIdentifier.isEmpty {
            content.threadIdentifier = "bot-\(cleanBotId)"
        }

        guard let pngData = PebbleBotAvatarRenderer.renderPNG(
            botId: cleanBotId,
            avatar: effectiveAvatar,
            color: effectiveColor,
            index: effectiveIndex,
            pixelSize: 192
        ) else {
            return content
        }

        #if os(iOS) && canImport(Intents)
        let resolved = resolveSenderAndSubtitle(
            title: content.title,
            subtitle: content.subtitle,
            botName: effectiveName,
            botId: cleanBotId
        )
        content.title = resolved.senderName
        if !resolved.subtitle.isEmpty {
            content.subtitle = resolved.subtitle
        }

        let avatarImage = INImage(imageData: pngData)
        let handle = INPersonHandle(value: cleanBotId, type: .unknown)
        let sender = INPerson(
            personHandle: handle,
            nameComponents: nil,
            displayName: resolved.senderName,
            image: avatarImage,
            contactIdentifier: nil,
            customIdentifier: cleanBotId,
            isMe: false,
            suggestionType: .none
        )
        let intent = INSendMessageIntent(
            recipients: nil,
            outgoingMessageType: .outgoingMessageText,
            content: content.body,
            speakableGroupName: nil,
            conversationIdentifier: "bot-\(cleanBotId)",
            serviceName: "Pebble",
            sender: sender,
            attachments: nil
        )
        intent.setImage(avatarImage, forParameterNamed: \.sender)

        let interaction = INInteraction(intent: intent, response: nil)
        interaction.direction = .incoming
        try? await interaction.donate()

        if let updated = try? content.updating(from: intent) {
            return updated
        }
        #endif

        // Fallback (macOS local builds without Communication Notifications provisioning, or unsigned iOS fallback):
        // attach the rendered bot avatar PNG as a notification thumbnail attachment.
        if content.attachments.isEmpty,
           let attachment = makePNGAttachment(botId: cleanBotId, pngData: pngData) {
            content.attachments = [attachment]
        }
        return content
    }

    private static func makePNGAttachment(botId: String, pngData: Data) -> UNNotificationAttachment? {
        let safeId = botId.unicodeScalars.filter { CharacterSet.alphanumerics.contains($0) || $0 == "-" || $0 == "_" }
            .map(String.init).joined()
        let fileName = "pebble-avatar-\(safeId.isEmpty ? "bot" : safeId)-\(UUID().uuidString).png"
        let url = FileManager.default.temporaryDirectory.appendingPathComponent(fileName)
        do {
            try pngData.write(to: url, options: .atomic)
            let options: [AnyHashable: Any] = [
                UNNotificationAttachmentOptionsTypeHintKey: UTType.png.identifier,
            ]
            return try UNNotificationAttachment(identifier: "bot-avatar-\(safeId)", url: url, options: options)
        } catch {
            try? FileManager.default.removeItem(at: url)
            return nil
        }
    }
}
