import CoreGraphics; import Foundation; import ImageIO; import UniformTypeIdentifiers
import UserNotifications
#if canImport(Intents)
import Intents
#endif
struct PebbleNotificationBotProfile: Codable, Equatable, Sendable { var id: String; var name: String; var avatar: String; var color: String; var index: Int }
enum PebbleNotificationAppGroup {
    static var identifier: String {
        let bundleID = Bundle.main.bundleIdentifier ?? "local.pebble.mobile"
        for suffix in [".LiveActivity", ".NotificationService"] {
            if bundleID.hasSuffix(suffix) { let mainID = String(bundleID.dropLast(suffix.count)); return "group.\(mainID)" }
        }
        return "group.\(bundleID)"
    }
}
enum PebbleNotificationBotCache {
    private static let storageKey = "pebble.notification.botProfiles.v1"
    private static let encoderLock = NSLock(); private static let sharedEncoder = JSONEncoder()
    private static let decoderLock = NSLock(); private static let sharedDecoder = JSONDecoder()
    static func save(_ profiles: [PebbleNotificationBotProfile], defaults: UserDefaults? = nil) {
        let store = defaults ?? UserDefaults(suiteName: PebbleNotificationAppGroup.identifier); guard let store else { return }; var map: [String: PebbleNotificationBotProfile] = [:]; map.reserveCapacity(profiles.count); for p in profiles where !p.id.isEmpty { map[p.id] = p }; let data: Data? = { encoderLock.lock(); defer { encoderLock.unlock() }; return try? sharedEncoder.encode(map) }(); if let data { store.set(data, forKey: storageKey) }
    }
    static func profile(for botId: String, defaults: UserDefaults? = nil) -> PebbleNotificationBotProfile? {
        let clean = botId.trimmingCharacters(in: .whitespacesAndNewlines); guard !clean.isEmpty else { return nil }; let store = defaults ?? UserDefaults(suiteName: PebbleNotificationAppGroup.identifier)
        guard let data = store?.data(forKey: storageKey) else { return nil }
        let map: [String: PebbleNotificationBotProfile]? = { decoderLock.lock(); defer { decoderLock.unlock() }; return try? sharedDecoder.decode([String: PebbleNotificationBotProfile].self, from: data) }()
        return map?[clean]
    }
}
func computeAppBadgeCount(unread: [String: Int], takeoverCount: Int, approvalCount: Int, questionCount: Int, secretCount: Int) -> Int {
    let unreadTotal = unread.values.reduce(0) { $0 + max(0, $1) }
    return unreadTotal
        + max(0, takeoverCount)
        + max(0, approvalCount)
        + max(0, questionCount)
        + max(0, secretCount)
}
enum PebbleNotificationBadgeStore {
    private static let badgeCountKey = "pebble.notification.badgeCount.v1"; private static let pendingBotUnreadKey = "pebble.notification.pendingBotUnread.v1"; private static let encoderLock = NSLock(); private static let sharedEncoder = JSONEncoder(); private static let decoderLock = NSLock(); private static let sharedDecoder = JSONDecoder(); private static func resolvedDefaults(_ defaults: UserDefaults?) -> UserDefaults? { defaults ?? UserDefaults(suiteName: PebbleNotificationAppGroup.identifier) }
    static func currentCount(defaults: UserDefaults? = nil) -> Int {
        guard let store = resolvedDefaults(defaults) else { return 0 }; return max(0, store.integer(forKey: badgeCountKey))
    }
    static func syncAuthoritative(totalCount: Int, defaults: UserDefaults? = nil) {
        guard let store = resolvedDefaults(defaults) else { return }; store.set(max(0, totalCount), forKey: badgeCountKey)
    }
    @discardableResult static func recordRemoteNotification(botId: String?, kind: String?, defaults: UserDefaults? = nil) -> Int {
        guard let store = resolvedDefaults(defaults) else { return 1 }; let next = max(0, store.integer(forKey: badgeCountKey)) + 1; store.set(next, forKey: badgeCountKey); let cleanBotId = (botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let normalizedKind = (kind ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); let tracksAsBotMessage = normalizedKind.isEmpty || normalizedKind == "bot_message" || normalizedKind == "routine_error"; if tracksAsBotMessage, !cleanBotId.isEmpty { var pending = loadPendingBotUnread(from: store); pending[cleanBotId, default: 0] += 1; savePendingBotUnread(pending, to: store) }; return next
    }
    static func consumePendingBotUnread(defaults: UserDefaults? = nil) -> [String: Int] {
        guard let store = resolvedDefaults(defaults) else { return [:] }; let pending = loadPendingBotUnread(from: store); if !pending.isEmpty { store.removeObject(forKey: pendingBotUnreadKey) }; return pending
    }
    private static func loadPendingBotUnread(from store: UserDefaults) -> [String: Int] {
        guard let data = store.data(forKey: pendingBotUnreadKey) else { return [:] }
        decoderLock.lock(); defer { decoderLock.unlock() }
        return (try? sharedDecoder.decode([String: Int].self, from: data)) ?? [:]
    }
    private static func savePendingBotUnread(_ map: [String: Int], to store: UserDefaults) {
        if map.isEmpty { store.removeObject(forKey: pendingBotUnreadKey) } else { let data: Data? = { encoderLock.lock(); defer { encoderLock.unlock() }; return try? sharedEncoder.encode(map) }(); if let data { store.set(data, forKey: pendingBotUnreadKey) } }
    }
}
enum PebbleBotAvatarRenderer {
    static let paletteColors = ["#d9774b", "#e0a23a", "#7fa14a", "#7aaa98", "#5b8bb5", "#9a7bc0", "#c4605e"]
    static func normalizeHex(_ raw: String?) -> String? {
        let clean = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); guard clean.count == 7, clean.hasPrefix("#") else { return nil }; let hexDigits = CharacterSet(charactersIn: "0123456789abcdef"); guard clean.dropFirst().unicodeScalars.allSatisfy({ hexDigits.contains($0) }) else { return nil }; return clean
    }
    static func resolveColorHex(botId: String, index: Int = -1, custom: String? = nil) -> String {
        if let c = normalizeHex(custom) { return c }; let h = pebbleHash(botId.isEmpty ? "?" : botId); let idx = index >= 0 ? index % paletteColors.count : Int(h % UInt32(paletteColors.count)); return paletteColors[idx]
    }
    private static func parseRGB(_ hex: String) -> (CGFloat, CGFloat, CGFloat) {
        var s = hex.trimmingCharacters(in: .whitespacesAndNewlines); if s.hasPrefix("#") { s.removeFirst() }; if s.count == 3 { s = s.map { "\($0)\($0)" }.joined() }; let v = UInt32(s, radix: 16) ?? 0; return (CGFloat((v >> 16) & 0xff) / 255.0, CGFloat((v >> 8) & 0xff) / 255.0, CGFloat(v & 0xff) / 255.0)
    }
    private static func mixRGB(_ a: (CGFloat, CGFloat, CGFloat), _ b: (CGFloat, CGFloat, CGFloat), weightA: CGFloat) -> (CGFloat, CGFloat, CGFloat) { let w = max(0, min(1, weightA)); return (a.0 * w + b.0 * (1 - w), a.1 * w + b.1 * (1 - w), a.2 * w + b.2 * (1 - w)) }
    private static let pngCache: NSCache<NSString, NSData> = {
        let c = NSCache<NSString, NSData>(); c.countLimit = 64
        return c
    }()
    static func renderPNG(botId: String, avatar: String? = nil, color: String? = nil, index: Int = -1, pixelSize: Int = 192) -> Data? {
        let size = max(64, min(512, pixelSize)); let hex = resolveColorHex(botId: botId, index: index, custom: color); let normAvatar = normalizePebbleAvatar(avatar); let cacheKey = "\(botId)|\(normAvatar)|\(hex)|\(size)" as NSString; if let cached = pngCache.object(forKey: cacheKey) { return cached as Data }; let colorSpace = CGColorSpace(name: CGColorSpace.sRGB) ?? CGColorSpaceCreateDeviceRGB(); let bitmapInfo = CGImageAlphaInfo.premultipliedLast.rawValue; guard let ctx = CGContext(data: nil, width: size, height: size, bitsPerComponent: 8, bytesPerRow: size * 4, space: colorSpace, bitmapInfo: bitmapInfo) else { return nil }; ctx.setAllowsAntialiasing(true); ctx.setShouldAntialias(true); ctx.interpolationQuality = .high; let dim = CGFloat(size); ctx.translateBy(x: 0, y: dim); ctx.scaleBy(x: 1, y: -1); let blobRGB = parseRGB(hex); let bgRGB = mixRGB(blobRGB, (1, 1, 1), weightA: 0.16); let eyeRGB = parseRGB("#1c1917")
        ctx.setFillColor(red: bgRGB.0, green: bgRGB.1, blue: bgRGB.2, alpha: 1.0); ctx.fill(CGRect(x: 0, y: 0, width: dim, height: dim)); let innerScale: CGFloat = 0.78; let inset = dim * (1.0 - innerScale) / 2.0; ctx.saveGState(); ctx.translateBy(x: inset, y: inset); drawPebble(in: ctx, canvasDim: dim * innerScale, params: pebbleParams(resolvePebbleSeed(id: botId, avatar: normAvatar)), blobRGB: blobRGB, eyeRGB: eyeRGB); ctx.restoreGState(); guard let cgImage = ctx.makeImage() else { return nil }; let out = NSMutableData(); guard let dest = CGImageDestinationCreateWithData(out, UTType.png.identifier as CFString, 1, nil) else { return nil }; CGImageDestinationAddImage(dest, cgImage, nil); guard CGImageDestinationFinalize(dest) else { return nil }; let data = out as Data; pngCache.setObject(data as NSData, forKey: cacheKey); return data
    }
    static func renderTransparentCGImage(botId: String, avatar: String? = nil, color: String? = nil, index: Int = -1, pixelSize: Int = 48) -> CGImage? {
        let size = max(16, min(256, pixelSize)); let hex = resolveColorHex(botId: botId, index: index, custom: color); let normAvatar = normalizePebbleAvatar(avatar); let colorSpace = CGColorSpace(name: CGColorSpace.sRGB) ?? CGColorSpaceCreateDeviceRGB(); let bitmapInfo = CGImageAlphaInfo.premultipliedLast.rawValue; guard let ctx = CGContext(data: nil, width: size, height: size, bitsPerComponent: 8, bytesPerRow: size * 4, space: colorSpace, bitmapInfo: bitmapInfo) else { return nil }; ctx.setAllowsAntialiasing(true); ctx.setShouldAntialias(true); ctx.interpolationQuality = .high; let dim = CGFloat(size); ctx.translateBy(x: 0, y: dim); ctx.scaleBy(x: 1, y: -1); drawPebble(in: ctx, canvasDim: dim, params: pebbleParams(resolvePebbleSeed(id: botId, avatar: normAvatar)), blobRGB: parseRGB(hex), eyeRGB: parseRGB("#1c1917")); return ctx.makeImage()
    }
    private static func drawPebble(in ctx: CGContext, canvasDim: CGFloat, params P: PebbleParams, blobRGB: (CGFloat, CGFloat, CGFloat), eyeRGB: (CGFloat, CGFloat, CGFloat)) {
        let k = canvasDim / 100.0; let frame = pebbleFrame(P, t: 0, busy: false); let scale = CGAffineTransform(scaleX: k, y: k); ctx.saveGState(); ctx.translateBy(x: 50.0 * k, y: 50.0 * k); ctx.rotate(by: CGFloat(frame.bodyRotDeg * .pi / 180.0)); ctx.translateBy(x: -50.0 * k, y: -50.0 * k); ctx.setFillColor(red: blobRGB.0, green: blobRGB.1, blue: blobRGB.2, alpha: 1.0); ctx.addPath(pebblePath(frame.corners, transform: scale)); ctx.fillPath(); ctx.restoreGState(); ctx.setFillColor(red: eyeRGB.0, green: eyeRGB.1, blue: eyeRGB.2, alpha: 1.0); for e in frame.eyes { ctx.addPath(pebbleEyePath(e, transform: scale)); ctx.fillPath() }
    }
}
enum PebbleBotNotificationEnhancer {
    static func resolveSenderAndSubtitle(title: String, subtitle: String, botName: String?, botId: String) -> (senderName: String, subtitle: String) {
        let trimmedTitle = title.trimmingCharacters(in: .whitespacesAndNewlines); let trimmedSub = subtitle.trimmingCharacters(in: .whitespacesAndNewlines); let trimmedBot = (botName ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let sender = !trimmedBot.isEmpty ? trimmedBot : (!trimmedTitle.isEmpty ? trimmedTitle : botId); if !trimmedSub.isEmpty || trimmedTitle.isEmpty || trimmedTitle == sender { return (sender, trimmedSub) }
        if trimmedTitle.hasPrefix(sender) {
            var rest = String(trimmedTitle.dropFirst(sender.count)).trimmingCharacters(in: .whitespacesAndNewlines)
            for sep in ["·", "-", ":", "—", "•"] {
                if rest.hasPrefix(sep) { rest = String(rest.dropFirst(sep.count)).trimmingCharacters(in: .whitespacesAndNewlines); break }
            }
            if !rest.isEmpty { return (sender, rest) }
        }
        return (sender, trimmedTitle)
    }
    static func enhance(content: UNMutableNotificationContent, botId: String?, botName: String? = nil, botAvatar: String? = nil, botColor: String? = nil, botIndex: Int = -1) async -> UNNotificationContent {
        let cleanBotId = (botId ?? "").trimmingCharacters(in: .whitespacesAndNewlines); guard !cleanBotId.isEmpty else { return content }; let cached = PebbleNotificationBotCache.profile(for: cleanBotId); let effectiveName = (botName?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 } ?? cached?.name; let effectiveAvatar = (botAvatar?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 } ?? cached?.avatar; let effectiveColor = (botColor?.trimmingCharacters(in: .whitespacesAndNewlines)).flatMap { $0.isEmpty ? nil : $0 } ?? cached?.color; let effectiveIndex = botIndex >= 0 ? botIndex : (cached?.index ?? -1); if content.threadIdentifier.isEmpty { content.threadIdentifier = "bot-\(cleanBotId)" }
        guard let pngData = PebbleBotAvatarRenderer.renderPNG(botId: cleanBotId, avatar: effectiveAvatar, color: effectiveColor, index: effectiveIndex, pixelSize: 192) else { return content }
        #if os(iOS) && canImport(Intents)
        let resolved = resolveSenderAndSubtitle(title: content.title, subtitle: content.subtitle, botName: effectiveName, botId: cleanBotId); content.title = resolved.senderName; if !resolved.subtitle.isEmpty { content.subtitle = resolved.subtitle }; let avatarImage = INImage(imageData: pngData); let handle = INPersonHandle(value: cleanBotId, type: .unknown); let sender = INPerson(personHandle: handle, nameComponents: nil, displayName: resolved.senderName, image: avatarImage, contactIdentifier: nil, customIdentifier: cleanBotId, isMe: false, suggestionType: .none); let intent = INSendMessageIntent(recipients: nil, outgoingMessageType: .outgoingMessageText, content: content.body, speakableGroupName: nil, conversationIdentifier: "bot-\(cleanBotId)", serviceName: "Pebble", sender: sender, attachments: nil); intent.setImage(avatarImage, forParameterNamed: \.sender); let interaction = INInteraction(intent: intent, response: nil)
        interaction.direction = .incoming; try? await interaction.donate()
        if let updated = try? content.updating(from: intent) { return updated }
        #endif
        if content.attachments.isEmpty,
           let attachment = makePNGAttachment(botId: cleanBotId, pngData: pngData) { content.attachments = [attachment] }
        return content
    }
    private static func makePNGAttachment(botId: String, pngData: Data) -> UNNotificationAttachment? {
        let safeId = botId.unicodeScalars.filter { CharacterSet.alphanumerics.contains($0) || $0 == "-" || $0 == "_" }.map(String.init).joined(); let fileName = "pebble-avatar-\(safeId.isEmpty ? "bot" : safeId)-\(UUID().uuidString).png"; let url = FileManager.default.temporaryDirectory.appendingPathComponent(fileName)
        do {
            try pngData.write(to: url, options: .atomic); let options: [AnyHashable: Any] = [UNNotificationAttachmentOptionsTypeHintKey: UTType.png.identifier]
            return try UNNotificationAttachment(identifier: "bot-avatar-\(safeId)", url: url, options: options)
        } catch { try? FileManager.default.removeItem(at: url); return nil }
    }
}

enum PebblePushLocalizer {
    private static let missingSentinel = "__pebble_push_loc_missing__"

    static func normalizeLocaleCode(_ raw: String?) -> String? {
        guard let raw else { return nil }
        let norm = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            .replacingOccurrences(of: "_", with: "-")
            .lowercased()
        guard !norm.isEmpty, norm != "system" else { return nil }
        if norm == "zh" || norm.hasPrefix("zh-") {
            let parts = norm.split(separator: "-")
            if parts.contains(where: { $0 == "hant" || $0 == "tw" || $0 == "hk" || $0 == "mo" }) {
                return "zh-TW"
            }
            return "zh-CN"
        }
        let primary = String(norm.split(separator: "-").first ?? Substring(norm))
        switch primary {
        case "en", "ja", "ko", "ru", "es", "fr", "de":
            return primary
        default:
            return nil
        }
    }

    static func preferredLang(defaults: UserDefaults? = nil, preferredLanguages: [String]? = nil) -> String {
        let store = defaults ?? UserDefaults(suiteName: PebbleNotificationAppGroup.identifier)
        if let saved = store?.string(forKey: "preferredLang"),
           let resolved = normalizeLocaleCode(saved) {
            return resolved
        }
        let candidates = preferredLanguages ?? (Locale.preferredLanguages + Bundle.main.preferredLocalizations)
        for tag in candidates {
            if let matched = normalizeLocaleCode(tag) {
                return matched
            }
        }
        return "en"
    }

    static func lprojCode(for lang: String) -> String {
        switch lang {
        case "zh-CN": return "zh-Hans"
        case "zh-TW": return "zh-Hant"
        default: return lang
        }
    }

    static func interpolate(_ template: String, args: [String]) -> String {
        guard !args.isEmpty, template.contains("{") else { return template }
        var out = String()
        out.reserveCapacity(template.count + args.count * 8)
        let scalars = template.unicodeScalars
        var idx = scalars.startIndex
        while idx < scalars.endIndex {
            let ch = scalars[idx]
            if ch == "{" {
                var scan = scalars.index(after: idx)
                var num = 0
                var digits = 0
                while scan < scalars.endIndex {
                    let s = scalars[scan]
                    if s.value >= 48 && s.value <= 57 {
                        num = num * 10 + Int(s.value - 48)
                        digits += 1
                        scan = scalars.index(after: scan)
                    } else {
                        break
                    }
                }
                if digits > 0, scan < scalars.endIndex, scalars[scan] == "}", num < args.count {
                    out.append(args[num])
                    idx = scalars.index(after: scan)
                    continue
                }
            }
            out.unicodeScalars.append(ch)
            idx = scalars.index(after: idx)
        }
        return out
    }

    static func template(forKey key: String, lang: String, bundle: Bundle = .main) -> String? {
        let trimmed = key.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        let code = lprojCode(for: lang)
        if let path = bundle.path(forResource: code, ofType: "lproj"),
           let locBundle = Bundle(path: path) {
            let val = locBundle.localizedString(forKey: trimmed, value: missingSentinel, table: nil)
            if val != missingSentinel && !val.isEmpty {
                return val
            }
        }
        if code != "en",
           let enPath = bundle.path(forResource: "en", ofType: "lproj"),
           let enBundle = Bundle(path: enPath) {
            let val = enBundle.localizedString(forKey: trimmed, value: missingSentinel, table: nil)
            if val != missingSentinel && !val.isEmpty {
                return val
            }
        }
        let direct = bundle.localizedString(forKey: trimmed, value: missingSentinel, table: nil)
        if direct != missingSentinel && !direct.isEmpty {
            return direct
        }
        return nil
    }

    static func resolve(key: String?, args: [String], lang: String, bundle: Bundle = .main) -> String? {
        guard let key, let tmpl = template(forKey: key, lang: lang, bundle: bundle) else { return nil }
        return interpolate(tmpl, args: args)
    }

    private static func stringArray(_ raw: Any?) -> [String] {
        if let list = raw as? [String] { return list }
        if let list = raw as? [Any] {
            return list.compactMap { item in
                if let s = item as? String { return s }
                if let n = item as? NSNumber { return n.stringValue }
                return nil
            }
        }
        return []
    }

    static func apply(
        to content: UNMutableNotificationContent,
        defaults: UserDefaults? = nil,
        bundle: Bundle = .main,
        preferredLanguages: [String]? = nil
    ) {
        guard let loc = content.userInfo["loc"] as? [AnyHashable: Any], !loc.isEmpty else { return }
        let lang = preferredLang(defaults: defaults, preferredLanguages: preferredLanguages)
        if let title = resolve(key: loc["titleKey"] as? String, args: stringArray(loc["titleArgs"]), lang: lang, bundle: bundle),
           !title.isEmpty {
            content.title = title
        }
        if let subtitle = resolve(key: loc["subtitleKey"] as? String, args: stringArray(loc["subtitleArgs"]), lang: lang, bundle: bundle),
           !subtitle.isEmpty {
            content.subtitle = subtitle
        }
        if let body = resolve(key: loc["bodyKey"] as? String, args: stringArray(loc["bodyArgs"]), lang: lang, bundle: bundle),
           !body.isEmpty {
            content.body = body
        }
    }
}
