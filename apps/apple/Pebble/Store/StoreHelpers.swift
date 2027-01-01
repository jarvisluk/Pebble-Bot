import Foundation
import os
enum L {
    static let supportedLangs: [String] = ["en", "zh-CN", "zh-TW", "ja", "ko", "ru", "es", "fr", "de"]
    private static let supportedLangSet: Set<String> = Set(supportedLangs)
    private static let localeResourceNames: [String: String] = [
        "en": "strings-en",
        "zh-CN": "strings-zh",
        "zh-TW": "strings-zh-TW",
        "ja": "strings-ja",
        "ko": "strings-ko",
        "ru": "strings-ru",
        "es": "strings-es",
        "fr": "strings-fr",
        "de": "strings-de",
    ]
    static func isSupportedLang(_ raw: String?) -> Bool {
        guard let raw else { return false }
        return supportedLangSet.contains(raw)
    }
    static func normalizeLangTag(_ raw: String?) -> String? {
        guard let raw else { return nil }
        let norm = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            .replacingOccurrences(of: "_", with: "-")
            .lowercased()
        guard !norm.isEmpty else { return nil }
        if norm == "zh" || norm.hasPrefix("zh-") {
            let parts = norm.split(separator: "-")
            if parts.contains(where: { $0 == "hant" || $0 == "tw" || $0 == "hk" || $0 == "mo" }) {
                return "zh-TW"
            }
            return "zh-CN"
        }
        let primary = String(norm.split(separator: "-").first ?? Substring(norm))
        switch primary {
        case "en": return "en"
        case "ja": return "ja"
        case "ko": return "ko"
        case "ru": return "ru"
        case "es": return "es"
        case "fr": return "fr"
        case "de": return "de"
        default: return nil
        }
    }
    static func resolveSystemLang(_ candidates: [String]? = nil) -> String {
        let list = candidates ?? (Bundle.main.preferredLocalizations + Locale.preferredLanguages)
        for tag in list {
            if let matched = normalizeLangTag(tag) { return matched }
        }
        return "en"
    }
    static var lang = L.systemLang
    static let systemLang: String = L.resolveSystemLang()
    private static let stringsLock: UnsafeMutablePointer<os_unfair_lock_s> = {
        let p = UnsafeMutablePointer<os_unfair_lock_s>.allocate(capacity: 1)
        p.initialize(to: os_unfair_lock())
        return p
    }()
    private static var dynamicStringsCache: [String: [String: String]] = [:]
    private static var hasRegisteredStrings = false
    private static var activeCacheLang: String = ""
    private static var activeCacheDict: [String: String]? = nil
    private static let stringsJSONDecoderLock = NSLock()
    private static let stringsJSONDecoder = JSONDecoder()
    static func registerStrings(_ map: [String: String], for langCode: String) {
        os_unfair_lock_lock(stringsLock)
        defer { os_unfair_lock_unlock(stringsLock) }
        dynamicStringsCache[langCode] = map
        hasRegisteredStrings = true
        if activeCacheLang == langCode { activeCacheDict = map }
    }
    static func clearRegisteredStrings() {
        os_unfair_lock_lock(stringsLock)
        defer { os_unfair_lock_unlock(stringsLock) }
        dynamicStringsCache.removeAll()
        hasRegisteredStrings = false
        activeCacheLang = ""
        activeCacheDict = nil
    }
    private static func stringsForLang(_ langCode: String) -> [String: String] {
        os_unfair_lock_lock(stringsLock)
        if !hasRegisteredStrings {
            os_unfair_lock_unlock(stringsLock)
            if langCode == "en" { return enStrings }
            if langCode == "zh-CN" { return zhStrings }
            os_unfair_lock_lock(stringsLock)
        }
        if activeCacheLang == langCode, let cached = activeCacheDict {
            os_unfair_lock_unlock(stringsLock)
            return cached
        }
        if let cached = dynamicStringsCache[langCode] {
            activeCacheLang = langCode
            activeCacheDict = cached
            os_unfair_lock_unlock(stringsLock)
            return cached
        }
        os_unfair_lock_unlock(stringsLock)
        if langCode == "en" { return enStrings }
        if langCode == "zh-CN" { return zhStrings }
        guard let resource = localeResourceNames[langCode] else { return enStrings }
        let loaded: [String: String] = {
            guard let url = Bundle.main.url(forResource: resource, withExtension: "json"),
                  let data = try? Data(contentsOf: url)
            else { return [:] }
            stringsJSONDecoderLock.lock()
            defer { stringsJSONDecoderLock.unlock() }
            return (try? stringsJSONDecoder.decode([String: String].self, from: data)) ?? [:]
        }()
        os_unfair_lock_lock(stringsLock)
        defer { os_unfair_lock_unlock(stringsLock) }
        if let existing = dynamicStringsCache[langCode] {
            activeCacheLang = langCode
            activeCacheDict = existing
            return existing
        }
        dynamicStringsCache[langCode] = loaded
        activeCacheLang = langCode
        activeCacheDict = loaded
        return loaded
    }
    static func t(_ key: String, _ vars: [String: Any] = [:]) -> String {
        let activeLang = lang
        let current = stringsForLang(activeLang)
        let s = current[key] ?? enStrings[key] ?? zhStrings[key] ?? key
        guard !vars.isEmpty else { return s }
        return interpolate(s, vars: vars, lang: activeLang)
    }
    @inline(__always)
    private static func utf8IndexOf(_ byte: UInt8, in u: String.UTF8View, from start: String.Index, to end: String.Index) -> String.Index? {
        var idx = start
        while idx < end {
            if u[idx] == byte { return idx }
            idx = u.index(after: idx)
        }
        return nil
    }
    @inline(__always)
    private static func lookupVar(_ slice: Substring, in vars: [String: Any]) -> Any? {
        if vars.count <= 4 {
            let su = slice.utf8
            for (k, v) in vars {
                if k.utf8.elementsEqual(su) { return v }
            }
            return nil
        }
        return vars[String(slice)]
    }
    private enum PluralCategory { case one, few, many, other }
    private static func pluralCategory(for value: Double?, lang: String) -> PluralCategory {
        guard let n = value, n.isFinite else { return .other }
        if lang == "ru" {
            let absN = abs(n)
            guard absN.rounded(.towardZero) == absN else { return .other }
            let i = Int64(absN)
            let mod10 = i % 10
            let mod100 = i % 100
            if mod10 == 1 && mod100 != 11 { return .one }
            if mod10 >= 2 && mod10 <= 4 && !(mod100 >= 12 && mod100 <= 14) { return .few }
            return .many
        }
        if lang == "fr" {
            let absN = abs(n)
            return (absN >= 0 && absN < 2) ? .one : .other
        }
        return n == 1 ? .one : .other
    }
    private static func resolvePluralToken(_ template: String, afterOpen: String.Index, pipe1: String.Index, close: String.Index, vars: [String: Any], lang: String) -> Substring? {
        let u = template.utf8
        let afterPipe1 = u.index(after: pipe1)
        guard let pipe2 = utf8IndexOf(0x7C, in: u, from: afterPipe1, to: close) else { return nil }
        let afterPipe2 = u.index(after: pipe2)
        if let pipe3 = utf8IndexOf(0x7C, in: u, from: afterPipe2, to: close) {
            let afterPipe3 = u.index(after: pipe3)
            guard let pipe4 = utf8IndexOf(0x7C, in: u, from: afterPipe3, to: close),
                  utf8IndexOf(0x7C, in: u, from: u.index(after: pipe4), to: close) == nil,
                  let raw = lookupVar(template[afterOpen..<pipe1], in: vars)
            else { return nil }
            let afterPipe4 = u.index(after: pipe4)
            switch pluralCategory(for: numericCount(raw), lang: lang) {
            case .one: return template[afterPipe1..<pipe2]
            case .few: return template[afterPipe2..<pipe3]
            case .many: return template[afterPipe3..<pipe4]
            case .other: return template[afterPipe4..<close]
            }
        }
        guard let raw = lookupVar(template[afterOpen..<pipe1], in: vars) else { return nil }
        let cat = pluralCategory(for: numericCount(raw), lang: lang)
        return cat == .one ? template[afterPipe1..<pipe2] : template[afterPipe2..<close]
    }
    static func interpolate(_ template: String, vars: [String: Any], lang: String = L.lang) -> String {
        let u = template.utf8
        let end = u.endIndex
        guard !vars.isEmpty, let firstOpen = utf8IndexOf(0x7B, in: u, from: u.startIndex, to: end) else { return template }
        var out = ""
        out.reserveCapacity(u.count + 16)
        var cursor = u.startIndex
        var nextOpen: String.Index? = firstOpen
        while cursor < end {
            guard let open = nextOpen ?? utf8IndexOf(0x7B, in: u, from: cursor, to: end) else {
                out.append(contentsOf: template[cursor..<end])
                break
            }
            nextOpen = nil
            if open > cursor { out.append(contentsOf: template[cursor..<open]) }
            let afterOpen = u.index(after: open)
            guard afterOpen < end,
                  let close = utf8IndexOf(0x7D, in: u, from: afterOpen, to: end) else {
                out.append(contentsOf: template[open..<end])
                break
            }
            if let pipe1 = utf8IndexOf(0x7C, in: u, from: afterOpen, to: close) {
                if let resolved = resolvePluralToken(template, afterOpen: afterOpen, pipe1: pipe1, close: close, vars: vars, lang: lang) {
                    out.append(contentsOf: resolved)
                    cursor = u.index(after: close)
                    continue
                }
            } else if let raw = lookupVar(template[afterOpen..<close], in: vars) {
                if let str = raw as? String { out.append(str) }
                else if let n = raw as? Int { out.append(String(n)) }
                else if let n64 = raw as? Int64 { out.append(String(n64)) }
                else { out.append("\(raw)") }
                cursor = u.index(after: close)
                continue
            }
            if utf8IndexOf(0x7B, in: u, from: afterOpen, to: close) != nil {
                out.append("{")
                cursor = afterOpen
            } else {
                let afterClose = u.index(after: close)
                out.append(contentsOf: template[open..<afterClose])
                cursor = afterClose
            }
        }
        return out
    }
    static func hasKey(_ key: String) -> Bool {
        stringsForLang(lang)[key] != nil || enStrings[key] != nil || zhStrings[key] != nil
    }
    static func resolvePlurals(_ text: String, vars: [String: Any], lang: String = L.lang) -> String {
        let u = text.utf8
        let end = u.endIndex
        guard utf8IndexOf(0x7C, in: u, from: u.startIndex, to: end) != nil,
              let firstOpen = utf8IndexOf(0x7B, in: u, from: u.startIndex, to: end) else { return text }
        var result = ""
        result.reserveCapacity(u.count)
        var cursor = u.startIndex
        var nextOpen: String.Index? = firstOpen
        while cursor < end {
            guard let open = nextOpen ?? utf8IndexOf(0x7B, in: u, from: cursor, to: end) else {
                result.append(contentsOf: text[cursor..<end])
                break
            }
            nextOpen = nil
            if open > cursor { result.append(contentsOf: text[cursor..<open]) }
            let afterOpen = u.index(after: open)
            guard afterOpen < end,
                  let close = utf8IndexOf(0x7D, in: u, from: afterOpen, to: end) else {
                result.append(contentsOf: text[open..<end])
                break
            }
            if let pipe1 = utf8IndexOf(0x7C, in: u, from: afterOpen, to: close) {
                if let resolved = resolvePluralToken(text, afterOpen: afterOpen, pipe1: pipe1, close: close, vars: vars, lang: lang) {
                    result.append(contentsOf: resolved)
                    cursor = u.index(after: close)
                    continue
                }
            }
            if utf8IndexOf(0x7B, in: u, from: afterOpen, to: close) != nil {
                result.append("{")
                cursor = afterOpen
            } else {
                let afterClose = u.index(after: close)
                result.append(contentsOf: text[open..<afterClose])
                cursor = afterClose
            }
        }
        return result
    }
    private static func numericCount(_ value: Any) -> Double? { switch value { case let v as Int: return Double(v); case let v as Int64: return Double(v); case let v as UInt: return Double(v); case let v as Double: return v; case let v as Float: return Double(v); case let v as String: return Double(v); default: return Double("\(value)") } }
}
enum ConnState { case idle, connecting, connected, unauthorized, error }
func shouldShowConnectionGate(managedMode: Bool, hasActiveServer: Bool, connState: ConnState) -> Bool { if managedMode { return connState == .unauthorized }; return !hasActiveServer || connState == .unauthorized }
func shouldShowMacSetup(isRegressionMode: Bool, ephemeralPrefs: Bool, hasReceivedStatus: Bool, snapshotMode: String, lastConfiguredMode: String) -> Bool { if isRegressionMode || ephemeralPrefs { return false }; if hasReceivedStatus { return snapshotMode.isEmpty }; return lastConfiguredMode.isEmpty }
func resolveDefaultModel(_ g: String, _ h: String, defaultHarness: String = "") -> String { if g.isEmpty { return "" }; let hh = h.trimmingCharacters(in: .whitespacesAndNewlines); if g.contains("/") { return hh.isEmpty || hh == "opencode" || hh == "pi" ? g : "" }; let dh = defaultHarness.trimmingCharacters(in: .whitespacesAndNewlines); if !dh.isEmpty && !hh.isEmpty && dh != hh { return "" }; return g }
@inline(__always)
private func isASCIIDigit(_ b: UInt8) -> Bool { b >= 0x30 && b <= 0x39 }

@inline(__always)
private func asciiLower(_ b: UInt8) -> UInt8 {
    (b >= 0x41 && b <= 0x5A) ? (b &+ 0x20) : b
}

/// Zero-allocation case-insensitive substring check. Uses a direct UTF-8 byte scan
/// for ASCII queries and falls back to `localizedCaseInsensitiveContains` for non-ASCII.
func fastCaseInsensitiveContains(_ haystack: String, lowerNeedle: String) -> Bool {
    guard !lowerNeedle.isEmpty else { return true }
    guard !haystack.isEmpty else { return false }
    var needleIsASCII = true
    for b in lowerNeedle.utf8 {
        if b >= 0x80 { needleIsASCII = false; break }
    }
    if !needleIsASCII {
        return haystack.localizedCaseInsensitiveContains(lowerNeedle)
    }
    let hUtf8 = haystack.utf8
    let nUtf8 = lowerNeedle.utf8
    let nLen = nUtf8.count
    let hLen = hUtf8.count
    guard hLen >= nLen else { return false }
    let firstNeedle = asciiLower(nUtf8[nUtf8.startIndex])
    if nLen == 1 {
        for b in hUtf8 {
            if asciiLower(b) == firstNeedle { return true }
        }
        return false
    }
    let limit = hLen - nLen
    let fastHit: Bool? = haystack.utf8.withContiguousStorageIfAvailable { hBuf in
        lowerNeedle.utf8.withContiguousStorageIfAvailable { nBuf in
            for i in 0...limit {
                if asciiLower(hBuf[i]) != firstNeedle { continue }
                var j = 1
                while j < nLen && asciiLower(hBuf[i &+ j]) == asciiLower(nBuf[j]) {
                    j &+= 1
                }
                if j == nLen { return true }
            }
            return false
        }
    } ?? nil
    if let fastHit { return fastHit }
    var hIdx = hUtf8.startIndex
    for _ in 0...limit {
        if asciiLower(hUtf8[hIdx]) == firstNeedle {
            var hi = hUtf8.index(after: hIdx)
            var ni = nUtf8.index(after: nUtf8.startIndex)
            var matched = true
            while ni < nUtf8.endIndex {
                if asciiLower(hUtf8[hi]) != asciiLower(nUtf8[ni]) {
                    matched = false
                    break
                }
                hi = hUtf8.index(after: hi)
                ni = nUtf8.index(after: ni)
            }
            if matched { return true }
        }
        hIdx = hUtf8.index(after: hIdx)
    }
    return false
}

private func stripTrailingDateSuffix(_ s: String) -> String {
    let utf8 = s.utf8
    guard utf8.count >= 9 else { return s }
    let dashIdx = utf8.index(utf8.endIndex, offsetBy: -9)
    guard utf8[dashIdx] == 0x2D /* '-' */ else { return s }
    var idx = utf8.index(after: dashIdx)
    while idx < utf8.endIndex {
        if !isASCIIDigit(utf8[idx]) { return s }
        idx = utf8.index(after: idx)
    }
    return String(s[..<dashIdx]).trimmingCharacters(in: .whitespacesAndNewlines)
}
func resolveHarnessDefaultModel(_ harnessId: String, settings: SettingsData?) -> String {
    let harness = harnessId.trimmingCharacters(in: .whitespacesAndNewlines)
    if !harness.isEmpty { let perHarness = (settings?.defaultModels?[harness] ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !perHarness.isEmpty { return perHarness } }
    let globalResolved = resolveDefaultModel((settings?.defaultModel ?? "").trimmingCharacters(in: .whitespacesAndNewlines), harness, defaultHarness: (settings?.defaultHarness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)); if !globalResolved.isEmpty { return globalResolved }
    if !harness.isEmpty,
       let harnessDefault = settings?.harnesses?.first(where: { $0.id == harness })?.defaultModel?
           .trimmingCharacters(in: .whitespacesAndNewlines),
       !harnessDefault.isEmpty { return harnessDefault }
    return ""
}
func resolveExplicitBotHarness(_ bot: BotStatus?) -> String {
    guard let bot, bot.harnessInherited != true else { return "" }
    return (bot.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
}
func resolveEffectiveBotHarness(_ bot: BotStatus?, settings: SettingsData?) -> String {
    guard let bot else {
        return (settings?.defaultHarness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }
    let explicit = resolveExplicitBotHarness(bot)
    if !explicit.isEmpty { return explicit }
    let globalDef = (settings?.defaultHarness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    if !globalDef.isEmpty { return globalDef }
    return (bot.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
}
func isBotCustomHarness(_ bot: BotStatus?, settings: SettingsData?) -> Bool {
    guard let bot else { return false }
    if let inherited = bot.harnessInherited { return !inherited }
    let h = (bot.harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    let dh = (settings?.defaultHarness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    return !h.isEmpty && !dh.isEmpty && h != dh
}
func isBotOverridingGlobalEngineOrModel(_ bot: BotStatus?, settings: SettingsData?) -> Bool {
    guard let bot else { return false }
    let rawModel = (bot.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    let customModel = bot.modelInherited != true && !rawModel.isEmpty
    return isBotCustomHarness(bot, settings: settings) || customModel
}
func buildGlobalDefaultModelPatch(harnessId: String, modelId: String) -> (defaultHarness: String, defaultModel: String, defaultModelsPatch: [String: String]) {
    let h = harnessId.trimmingCharacters(in: .whitespacesAndNewlines)
    let m = modelId.trimmingCharacters(in: .whitespacesAndNewlines)
    return (defaultHarness: h, defaultModel: m, defaultModelsPatch: h.isEmpty ? [:] : [h: m])
}
func formatFollowGlobalSummary(
    settings: SettingsData?,
    models: [String: [String]],
    modelNames: [String: [String: String]]
) -> String {
    let dhRaw = (settings?.defaultHarness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    let dh = dhRaw.isEmpty ? (settings?.harnesses?.first(where: { $0.isAvailableInMesh })?.id ?? "") : dhRaw
    guard !dh.isEmpty else { return "" }
    let hInfo = settings?.harnesses?.first(where: { $0.id == dh })
    let hLabel = hInfo?.title ?? dh
    let defModel = resolveHarnessDefaultModel(dh, settings: settings)
    guard !defModel.isEmpty else { return hLabel }
    let mSummary = formatCompactModelSummary(defModel, catalogModels: models[dh], displayNames: modelNames[dh], fallback: defModel)
    return mSummary.isEmpty ? hLabel : "\(hLabel) · \(mSummary)"
}
func resolveEffectiveBotModel(_ bot: BotStatus, settings: SettingsData?) -> String {
    let explicit = bot.modelInherited == true
        ? ""
        : (bot.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    if !explicit.isEmpty { return explicit }
    let harness = resolveEffectiveBotHarness(bot, settings: settings)
    let fromSettings = resolveHarnessDefaultModel(harness, settings: settings)
    if !fromSettings.isEmpty { return fromSettings }
    return (bot.model ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
}
struct PeerGatesPatch: Equatable {
    var priorityTier: String? = nil
    var permissions: [String]? = nil
    var maxPermissionMode: String? = nil
    var allowPeerView: Bool? = nil
    var allowPeerControl: Bool? = nil
    var allowPeerIntranet: Bool? = nil

    func requestBody(forSourceKind sourceKind: String?) -> [String: Any] {
        var body: [String: Any] = [:]
        if let priorityTier { body["priorityTier"] = NodePriorityTiers.normalize(priorityTier) }
        if let permissions { body["permissions"] = permissions }
        if let maxPermissionMode { body["maxPermissionMode"] = DeviceGatesPolicy.normalizeMaxPermMode(maxPermissionMode) }
        if sourceKind != "node" {
            if let allowPeerView { body["allowPeerView"] = allowPeerView }
            if let allowPeerControl { body["allowPeerControl"] = allowPeerControl }
            if let allowPeerIntranet { body["allowPeerIntranet"] = allowPeerIntranet }
        }
        return body
    }
}
enum DeviceGatesPolicy {
    static let allPermissions: [String] = ["agent", "exec", "files", "desktop"]
    static let maxPermOptions: [String] = ["", "ask", "plan"]

    static func effectivePermissions(for peer: MeshPeerItem?) -> [String] {
        effectivePermissions(raw: peer?.permissions)
    }

    static func effectivePermissions(raw: [String]?) -> [String] {
        guard let raw else { return allPermissions }
        var seen: Set<String> = []
        var out: [String] = []
        for item in raw {
            let clean = item.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            if !clean.isEmpty, seen.insert(clean).inserted {
                out.append(clean)
            }
        }
        return out
    }

    static func normalizeMaxPermMode(_ raw: String?) -> String {
        let clean = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if clean == "ask" || clean == "plan" { return clean }
        return ""
    }

    static func resolveRoleTier(priorityTier: String?, scheduleMode: String?) -> String {
        let tier = (priorityTier ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if NodePriorityTiers.ordered.contains(tier) { return tier }
        let mode = (scheduleMode ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if mode == "client_only" { return "client_only" }
        if mode == "on_demand" { return "on_demand" }
        return "standard"
    }

    static func resolveRoleTier(for peer: MeshPeerItem?) -> String {
        resolveRoleTier(priorityTier: peer?.priorityTier, scheduleMode: peer?.scheduleMode)
    }

    static func isExecutableHost(_ peer: MeshPeerItem?) -> Bool {
        guard let peer, peer.online else { return false }
        if resolveRoleTier(for: peer) == "client_only" { return false }
        return effectivePermissions(for: peer).contains("agent")
    }

    static func countOnlineExecutableHosts(_ peers: [MeshPeerItem]) -> Int {
        peers.reduce(0) { $0 + (isExecutableHost($1) ? 1 : 0) }
    }

    static func wouldLeaveNoExecutableHost(
        peer: MeshPeerItem,
        patch: PeerGatesPatch,
        onlineExecutableHostCount: Int
    ) -> Bool {
        guard isExecutableHost(peer) else { return false }
        guard onlineExecutableHostCount <= 1 else { return false }
        let nextTier = patch.priorityTier.map { $0.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() } ?? resolveRoleTier(for: peer)
        if nextTier == "client_only" { return true }
        if let nextPerms = patch.permissions {
            let hasAgent = nextPerms.contains { $0.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == "agent" }
            if !hasAgent { return true }
        }
        return false
    }

    static func canEditGates(for peer: MeshPeerItem?) -> Bool {
        guard let peer else { return false }
        return peer.isSelf || peer.online
    }

    static func togglePermission(current: [String], perm: String, enabled: Bool) -> [String] {
        var next = Set(current.map { $0.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() }.filter { !$0.isEmpty })
        let target = perm.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        if enabled { next.insert(target) } else { next.remove(target) }
        var ordered: [String] = []
        for k in allPermissions {
            if next.remove(k) != nil { ordered.append(k) }
        }
        for extra in next.sorted() { ordered.append(extra) }
        return ordered
    }

    static func permLabelKey(_ perm: String) -> String {
        switch perm {
        case "agent": return "devicePermAgent"
        case "exec": return "devicePermExec"
        case "files": return "devicePermFiles"
        case "desktop": return "devicePermDesktop"
        default: return perm
        }
    }

    static func formatGateError(_ error: Error, translate: (String) -> String) -> String {
        if let e = error as? HubError {
            let code = e.code.trimmingCharacters(in: .whitespacesAndNewlines)
            if code == HubError.codeDeviceGateAdminRequired || code == HubError.codePeerProxyForbidden || e.status == 403 {
                return translate("deviceGatesAdminOnlyHint")
            }
            if code == HubError.codeUnsupportedRemoteGateUpdate {
                return translate("deviceGateUnsupportedNode")
            }
            if code == "upload_timeout" || code == "tunnel_timeout" {
                return translate("netTimeout")
            }
            if code == "upload_interrupted" || code == "tunnel_bad_gateway" {
                return translate("netUnreachable")
            }
            if !e.message.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                return e.message
            }
        }
        if let u = error as? URLError {
            switch u.code {
            case .timedOut:
                return translate("netTimeout")
            case .notConnectedToInternet, .networkConnectionLost, .cannotConnectToHost, .cannotFindHost, .dnsLookupFailed:
                return translate("netUnreachable")
            default:
                break
            }
        }
        return translate("saveFailed")
    }
}
func resolveTaskPermissionClamp(task: BotTask?, events: [BotTaskEvent]? = nil) -> PermissionClampInfo? {
    if let clamp = task?.permissionClamp {
        let req = clamp.requestedMode.trimmingCharacters(in: .whitespacesAndNewlines)
        let eff = clamp.effectiveMode.trimmingCharacters(in: .whitespacesAndNewlines)
        if !req.isEmpty && !eff.isEmpty { return clamp }
    }
    if let events, !events.isEmpty {
        for ev in events.reversed() where ev.eventType == "permission_clamped" {
            if let parsed = PermissionClampInfo.parse(from: ev.payload) { return parsed }
        }
    }
    return nil
}
private func localizedClampPermissionMode(_ raw: String, translate: (String, [String: Any]) -> String) -> String {
    let clean = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    guard !clean.isEmpty else { return "" }
    let key = "permMode_\(clean)"
    let localized = translate(key, [:])
    return localized != key ? localized : clean
}
func formatPermissionClampBannerText(_ clamp: PermissionClampInfo, translate: (String, [String: Any]) -> String) -> String {
    let requested = localizedClampPermissionMode(clamp.requestedMode, translate: translate)
    let effective = localizedClampPermissionMode(clamp.effectiveMode, translate: translate)
    if clamp.isParentCeiling {
        return translate("taskPermClampedParentBanner", ["requested": requested, "effective": effective])
    }
    return translate("taskPermClampedBanner", ["device": clamp.displayDeviceLabel, "requested": requested, "effective": effective])
}
func formatPermissionClampDetailText(_ clamp: PermissionClampInfo, translate: (String, [String: Any]) -> String) -> String {
    let requested = localizedClampPermissionMode(clamp.requestedMode, translate: translate)
    let effective = localizedClampPermissionMode(clamp.effectiveMode, translate: translate)
    if clamp.isParentCeiling {
        return translate("taskPermClampedParentBanner", ["requested": requested, "effective": effective])
    }
    return translate("taskPermClampedDetail", ["effective": effective, "requested": requested, "device": clamp.displayDeviceLabel])
}
func formatPermissionClampBadgeText(_ clamp: PermissionClampInfo, translate: (String, [String: Any]) -> String) -> String {
    let effective = localizedClampPermissionMode(clamp.effectiveMode, translate: translate)
    return translate("taskPermClampedBadge", ["effective": effective])
}
func resolveEffectiveHarnessDefaultModel(
    harnessId: String,
    settings: SettingsData?,
    fallbackModel: String = ""
) -> String {
    let harnessDef = resolveHarnessDefaultModel(harnessId, settings: settings)
    if !harnessDef.isEmpty { return harnessDef }
    return fallbackModel.trimmingCharacters(in: .whitespacesAndNewlines)
}
func resolveModelPickerSeed(
    initialHarness: String,
    currentModel: String,
    orderedHarnesses: [HarnessInfo],
    allowFollowParent: Bool,
    resolveCatalog: (_ rawModel: String, _ harness: String?, _ harnesses: [HarnessInfo]) -> String?
) -> (harness: String, model: String) {
    let cleanModel = currentModel.trimmingCharacters(in: .whitespacesAndNewlines)
    let cleanInit = initialHarness.trimmingCharacters(in: .whitespacesAndNewlines)
    let targetHarness: String
    if allowFollowParent && cleanInit.isEmpty && cleanModel.isEmpty {
        targetHarness = ""
    } else if !cleanInit.isEmpty {
        targetHarness = cleanInit
    } else {
        let matched = resolveCatalog(cleanModel, orderedHarnesses.count == 1 ? orderedHarnesses.first?.id : nil, orderedHarnesses)
        targetHarness = matched ?? (orderedHarnesses.first?.id ?? "")
    }
    return (targetHarness, cleanModel)
}
func resolveActiveThinkingMatch(
    draftHarness: String,
    draftModel: String,
    orderedHarnesses: [HarnessInfo],
    allowDefault: Bool,
    unifiedHarnessMode: Bool,
    defaultModelRaw: String,
    settings: SettingsData?,
    catalogIndexFor: (String) -> ModelCatalogIndex
) -> (group: GroupedModel, variant: ModelVariant)? {
    let cleanHarness = draftHarness.trimmingCharacters(in: .whitespacesAndNewlines)
    let cleanModel = draftModel.trimmingCharacters(in: .whitespacesAndNewlines)
    let target: String
    if !cleanModel.isEmpty {
        target = cleanModel
    } else if allowDefault {
        if unifiedHarnessMode && !cleanHarness.isEmpty {
            let hDef = resolveHarnessDefaultModel(cleanHarness, settings: settings)
            target = hDef.isEmpty ? defaultModelRaw.trimmingCharacters(in: .whitespacesAndNewlines) : hDef
        } else {
            target = defaultModelRaw.trimmingCharacters(in: .whitespacesAndNewlines)
        }
    } else {
        return nil
    }
    guard !target.isEmpty else { return nil }
    if !cleanHarness.isEmpty {
        if let match = catalogIndexFor(cleanHarness).match(target), match.group.hasVariants {
            return match
        }
        if unifiedHarnessMode {
            return nil
        }
    }
    for h in orderedHarnesses where h.id != cleanHarness {
        if let match = catalogIndexFor(h.id).match(target), match.group.hasVariants {
            return match
        }
    }
    return nil
}
func formatCompactModelName(_ rawModel: String, fallback: String) -> String { var s = rawModel.trimmingCharacters(in: .whitespacesAndNewlines); if s.isEmpty { return fallback }; if let slashIdx = s.lastIndex(of: "/") { let tail = String(s[s.index(after: slashIdx)...]).trimmingCharacters(in: .whitespacesAndNewlines); if !tail.isEmpty { s = tail } }; let stripped = stripTrailingDateSuffix(s); if !stripped.isEmpty { s = stripped }; return s.isEmpty ? fallback : s }
let thinkingLevelOrder = ["off", "minimal", "low", "medium", "high", "xhigh", "max"]; private let thinkingLevelSet = Set(thinkingLevelOrder); private let thinkingLevelDefaultPreference = ["high", "medium", "low", "xhigh", "max", "minimal", "off"]
let thinkingOptionIDs: Set<String> = ["effort", "reasoningeffort", "reasoning_effort", "thought_level", "thinking", "thinking_level", "variant"]
let defaultThinkingOptionDescriptor = ModelOptionDescriptor(
    id: "effort",
    label: "Thinking level",
    kind: "select",
    choices: thinkingLevelOrder.map { ModelOptionChoice(value: $0, label: nil) },
    defaultValue: nil
)

func isThinkingOptionId(_ id: String?) -> Bool {
    guard let id else { return false }
    return thinkingOptionIDs.contains(fastTrimASCII(id).lowercased())
}

func normalizeThinkingLevel(_ raw: String?) -> String? {
    guard let raw else { return nil }
    let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty else { return nil }
    var norm = ""
    norm.reserveCapacity(trimmed.count)
    var prevSep = false
    for ch in trimmed.lowercased() {
        if ch.isWhitespace || ch == "-" || ch == "_" {
            if !prevSep && !norm.isEmpty {
                norm.append("_")
                prevSep = true
            }
        } else {
            norm.append(ch)
            prevSep = false
        }
    }
    if norm.hasSuffix("_") { norm.removeLast() }
    switch norm {
    case "off", "none", "disabled", "false", "0":
        return "off"
    case "auto", "adaptive":
        return "auto"
    case "default":
        return "default"
    case "minimal", "min", "lowest":
        return "minimal"
    case "low":
        return "low"
    case "medium", "med", "moderate", "normal", "standard":
        return "medium"
    case "high":
        return "high"
    case "xhigh", "extra_high", "extrahigh", "extra", "x_high", "very_high", "veryhigh":
        return "xhigh"
    case "max", "maximum", "highest", "ultra":
        return "max"
    default:
        return nil
    }
}

func formatThinkingLevelLabel(_ raw: String?, fallbackLabel: String? = nil, translate: (String) -> String = { L.t($0) }) -> String {
    let trimmed = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    if let norm = normalizeThinkingLevel(trimmed) ?? normalizeThinkingLevel(fallbackLabel) {
        if norm == "default" { return translate("defaultModelLabel") }
        return translate("thinkingLevel_\(norm)")
    }
    let fb = (fallbackLabel ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    return fb.isEmpty ? trimmed : fb
}

func resolveActiveThinkingOption(_ modelOptions: [String: String]?, descriptors: [ModelOptionDescriptor]? = nil) -> String? {
    guard let modelOptions, !modelOptions.isEmpty else { return nil }
    if let descriptors {
        for desc in descriptors where isThinkingOptionId(desc.id) {
            if let direct = modelOptions[desc.id]?.trimmingCharacters(in: .whitespacesAndNewlines), !direct.isEmpty {
                return direct
            }
            let targetLow = desc.id.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            for (k, v) in modelOptions where k.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == targetLow {
                let tv = v.trimmingCharacters(in: .whitespacesAndNewlines)
                if !tv.isEmpty { return tv }
            }
        }
    }
    let preferredKeys = ["effort", "thought_level", "reasoning_effort", "reasoningeffort", "thinking_level", "thinking", "variant"]
    for pk in preferredKeys {
        if let direct = modelOptions[pk]?.trimmingCharacters(in: .whitespacesAndNewlines), !direct.isEmpty {
            return direct
        }
    }
    for pk in preferredKeys {
        for (k, v) in modelOptions where k.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() == pk {
            let tv = v.trimmingCharacters(in: .whitespacesAndNewlines)
            if !tv.isEmpty { return tv }
        }
    }
    return nil
}

func resolveComposerThinkingLabel(
    compactThinkingLevel: String?,
    modelOptions: [String: String]?,
    descriptors: [ModelOptionDescriptor]? = nil,
    translate: (String) -> String = { L.t($0) }
) -> String? {
    if let lvl = compactThinkingLevel?.trimmingCharacters(in: .whitespacesAndNewlines), !lvl.isEmpty {
        return formatThinkingLevelLabel(lvl, translate: translate)
    }
    if let optVal = resolveActiveThinkingOption(modelOptions, descriptors: descriptors) {
        return formatThinkingLevelLabel(optVal, translate: translate)
    }
    return nil
}

func resolveMatchedOptionChoiceValue(_ curVal: String, choices: [ModelOptionChoice], isThinking: Bool) -> String {
    let trimmed = curVal.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty else { return "" }
    if let exact = choices.first(where: { $0.value == trimmed }) { return exact.value }
    if let ci = choices.first(where: { $0.value.trimmingCharacters(in: .whitespacesAndNewlines).caseInsensitiveCompare(trimmed) == .orderedSame }) {
        return ci.value
    }
    if isThinking, let norm = normalizeThinkingLevel(trimmed) {
        if let matched = choices.first(where: { (normalizeThinkingLevel($0.value) ?? normalizeThinkingLevel($0.label)) == norm }) {
            return matched.value
        }
    }
    return trimmed
}

func preserveThinkingOptionsForHarness(_ prevOptions: [String: String]?, nextDescriptors: [ModelOptionDescriptor]?) -> [String: String] {
    guard let activeLevel = resolveActiveThinkingOption(prevOptions), !activeLevel.isEmpty else { return [:] }
    let targetDesc = (nextDescriptors ?? []).first(where: { isThinkingOptionId($0.id) }) ?? defaultThinkingOptionDescriptor
    let choices = targetDesc.choices ?? []
    if !choices.isEmpty {
        if let ci = choices.first(where: { $0.value.caseInsensitiveCompare(activeLevel) == .orderedSame }) {
            return [targetDesc.id: ci.value]
        }
        if let norm = normalizeThinkingLevel(activeLevel),
           let matched = choices.first(where: { (normalizeThinkingLevel($0.value) ?? normalizeThinkingLevel($0.label)) == norm }) {
            return [targetDesc.id: matched.value]
        }
        return [:]
    }
    return [targetDesc.id: activeLevel]
}

func extractParenthesizedThinkingLevel(_ label: String) -> (stripped: String, level: String)? {
    let s = label.trimmingCharacters(in: .whitespacesAndNewlines)
    guard s.hasSuffix(")"), let openIdx = s.lastIndex(of: "("), openIdx > s.startIndex else { return nil }
    let innerStart = s.index(after: openIdx)
    let innerEnd = s.index(before: s.endIndex)
    guard innerStart < innerEnd else { return nil }
    let inner = String(s[innerStart..<innerEnd])
    guard inner.count >= 2 && inner.count <= 20, let level = normalizeThinkingLevel(inner) else { return nil }
    let stripped = String(s[..<openIdx]).trimmingCharacters(in: .whitespacesAndNewlines)
    guard !stripped.isEmpty else { return nil }
    return (stripped, level)
}

private func splitUnmatchedThinkingSuffix(_ rawModel: String) -> (base: String, level: String)? {
    let s = fastTrimASCII(rawModel)
    guard s.count >= 4 else { return nil }
    let lower = s.lowercased()
    for suf in ["-extra-high", "-extra_high", "-very-high", "-very_high"] {
        if lower.hasSuffix(suf), s.count > suf.count {
            let base = String(s.dropLast(suf.count)).trimmingCharacters(in: .whitespacesAndNewlines)
            if !base.isEmpty && !base.hasSuffix("/") { return (base, "xhigh") }
        }
    }
    if let colonIdx = s.lastIndex(of: ":"), colonIdx > s.startIndex, s.index(after: colonIdx) < s.endIndex {
        let prev = s[s.index(before: colonIdx)]
        if prev != "/" {
            let rawSuf = String(s[s.index(after: colonIdx)...])
            if let norm = normalizeThinkingLevel(rawSuf), norm != "default" {
                let base = String(s[..<colonIdx]).trimmingCharacters(in: .whitespacesAndNewlines)
                if !base.isEmpty { return (base, norm) }
            }
        }
    }
    if let dashIdx = s.lastIndex(of: "-"), dashIdx > s.startIndex, s.index(after: dashIdx) < s.endIndex {
        let prev = s[s.index(before: dashIdx)]
        if prev != "/" {
            let rawSuf = String(s[s.index(after: dashIdx)...]).lowercased()
            // Avoid false positives on dash-suffixed model names like qwen-max / deepseek-v4.1-flash-max / router-auto.
            switch rawSuf {
            case "off", "none", "minimal", "low", "medium", "high", "xhigh", "extra_high", "extrahigh":
                if let norm = normalizeThinkingLevel(rawSuf) {
                    let base = String(s[..<dashIdx]).trimmingCharacters(in: .whitespacesAndNewlines)
                    if !base.isEmpty { return (base, norm) }
                }
            default:
                break
            }
        }
    }
    return nil
}
struct ModelVariant: Equatable, Hashable { let level: String; let modelId: String }
struct GroupedModel: Identifiable, Equatable { let id: String; let hasVariants: Bool; let variants: [ModelVariant]; let defaultModelId: String }
@inline(__always)
private func fastTrimASCII(_ s: String) -> String {
    let u = s.utf8
    guard let first = u.first, let last = u.last else { return s }
    if first > 0x20 && last > 0x20 { return s }
    return s.trimmingCharacters(in: .whitespacesAndNewlines)
}

@inline(__always)
private func fastASCIILowerBytes(_ s: String) -> [UInt8] {
    var out: [UInt8] = []
    out.reserveCapacity(s.utf8.count)
    for b in s.utf8 {
        out.append((b >= 0x41 && b <= 0x5A) ? (b | 0x20) : b)
    }
    return out
}

@inline(__always)
private func bytesContain(_ haystack: [UInt8], needle: [UInt8]) -> Bool {
    let nLen = needle.count
    if nLen == 0 { return true }
    let hLen = haystack.count
    if nLen > hLen { return false }
    let first = needle[0]
    let limit = hLen - nLen
    if nLen == 1 {
        for i in 0...limit where haystack[i] == first { return true }
        return false
    }
    let lastIdx = nLen - 1
    let last = needle[lastIdx]
    var i = 0
    while i <= limit {
        if haystack[i] == first && haystack[i + lastIdx] == last {
            var j = 1
            while j < lastIdx && haystack[i + j] == needle[j] {
                j += 1
            }
            if j == lastIdx { return true }
        }
        i += 1
    }
    return false
}

struct ModelCatalogRow: Identifiable, Equatable {
    var id: String { group.id }
    let group: GroupedModel
    let displayName: String
    let routePrefix: String
    let searchHaystack: String
    let searchHaystackBytes: [UInt8]

    init(group: GroupedModel, displayName: String, routePrefix: String, searchHaystack: String) {
        self.group = group
        self.displayName = displayName
        self.routePrefix = routePrefix
        self.searchHaystack = searchHaystack
        self.searchHaystackBytes = fastASCIILowerBytes(searchHaystack)
    }

    static func == (lhs: ModelCatalogRow, rhs: ModelCatalogRow) -> Bool {
        lhs.group == rhs.group && lhs.displayName == rhs.displayName && lhs.routePrefix == rhs.routePrefix
    }
}
struct ModelCatalogIndex {
    static let empty = ModelCatalogIndex(groups: [], rows: [], matchByModelId: [:], groupIdByModelId: [:], displayNameByGroupId: [:], exactLowerNames: [])
    let groups: [GroupedModel]
    let rows: [ModelCatalogRow]
    let matchByModelId: [String: (group: GroupedModel, variant: ModelVariant)]
    let groupIdByModelId: [String: String]
    let displayNameByGroupId: [String: String]
    let exactLowerNames: Set<String>
    var isEmpty: Bool { rows.isEmpty }
    func match(_ rawModel: String) -> (group: GroupedModel, variant: ModelVariant)? {
        let target = fastTrimASCII(rawModel)
        guard !target.isEmpty else { return nil }
        return matchByModelId[target]
    }
    func selectedGroupId(for rawModel: String) -> String? {
        let target = fastTrimASCII(rawModel)
        guard !target.isEmpty else { return nil }
        return groupIdByModelId[target]
    }
    func matchesExact(_ lowerQuery: String) -> Bool {
        !lowerQuery.isEmpty && exactLowerNames.contains(lowerQuery)
    }
    func filterRows(lowerQuery: String) -> [ModelCatalogRow] {
        guard !lowerQuery.isEmpty else { return rows }
        let needle = fastASCIILowerBytes(lowerQuery)
        var out: [ModelCatalogRow] = []
        out.reserveCapacity(min(rows.count, 32))
        for row in rows where bytesContain(row.searchHaystackBytes, needle: needle) {
            out.append(row)
        }
        return out
    }
    func hasAnyMatch(lowerQuery: String) -> Bool {
        guard !lowerQuery.isEmpty else { return !rows.isEmpty }
        let needle = fastASCIILowerBytes(lowerQuery)
        for row in rows where bytesContain(row.searchHaystackBytes, needle: needle) {
            return true
        }
        return false
    }
}
func buildModelCatalogIndex(_ rawModels: [String], displayNames: [String: String]? = nil, precomputedGroups: [GroupedModel]? = nil) -> ModelCatalogIndex {
    let groups = precomputedGroups ?? groupModelVariants(rawModels)
    guard !groups.isEmpty else { return .empty }
    var rows: [ModelCatalogRow] = []; rows.reserveCapacity(groups.count)
    var matchByModelId: [String: (group: GroupedModel, variant: ModelVariant)] = [:]; matchByModelId.reserveCapacity(groups.count * 2)
    var groupIdByModelId: [String: String] = [:]; groupIdByModelId.reserveCapacity(groups.count * 2)
    var displayNameByGroupId: [String: String] = [:]; displayNameByGroupId.reserveCapacity(groups.count)
    var exactLowerNames: Set<String> = []; exactLowerNames.reserveCapacity(groups.count * 3)
    for group in groups {
        let displayName = resolveGroupDisplayName(group, displayNames: displayNames)
        displayNameByGroupId[group.id] = displayName
        let routePrefix = splitModelRoutePrefix(group.id).prefix
        var haystack = group.id
        if !displayName.isEmpty {
            haystack.append("\n")
            haystack.append(displayName)
        }
        exactLowerNames.insert(group.id.lowercased())
        if !displayName.isEmpty { exactLowerNames.insert(displayName.lowercased()) }
        for v in group.variants {
            if v.modelId != group.id {
                haystack.append("\n")
                haystack.append(v.modelId)
            }
            exactLowerNames.insert(v.modelId.lowercased())
            if matchByModelId[v.modelId] == nil { matchByModelId[v.modelId] = (group, v) }
            if groupIdByModelId[v.modelId] == nil { groupIdByModelId[v.modelId] = group.id }
        }
        if matchByModelId[group.id] == nil,
           let def = group.variants.first(where: { $0.modelId == group.defaultModelId }) ?? group.variants.first {
            matchByModelId[group.id] = (group, def)
        }
        if groupIdByModelId[group.id] == nil { groupIdByModelId[group.id] = group.id }
        rows.append(ModelCatalogRow(group: group, displayName: displayName, routePrefix: routePrefix, searchHaystack: haystack.lowercased()))
    }
    return ModelCatalogIndex(groups: groups, rows: rows, matchByModelId: matchByModelId, groupIdByModelId: groupIdByModelId, displayNameByGroupId: displayNameByGroupId, exactLowerNames: exactLowerNames)
}
func buildModelCatalogRows(_ rawModels: [String], displayNames: [String: String]? = nil, precomputedGroups: [GroupedModel]? = nil) -> [ModelCatalogRow] {
    buildModelCatalogIndex(rawModels, displayNames: displayNames, precomputedGroups: precomputedGroups).rows
}
func splitThinkingLevelSuffix(_ rawModel: String) -> (base: String, level: String)? {
    let s = fastTrimASCII(rawModel)
    let u = s.utf8
    let total = u.count
    guard total >= 5 else { return nil } // min: "a-off" / "a-low" / "a-max"
    var sepIdx: String.UTF8View.Index? = nil
    var idx = u.endIndex
    var suffixLen = 0
    while idx > u.startIndex && suffixLen <= 8 {
        idx = u.index(before: idx)
        let b = u[idx]
        if b == 0x2D /* '-' */ || b == 0x3A /* ':' */ {
            sepIdx = idx
            break
        }
        suffixLen += 1
    }
    guard let sep = sepIdx, sep > u.startIndex, suffixLen >= 3 && suffixLen <= 7 else { return nil }
    let prev = u[u.index(before: sep)]
    if prev == 0x2F /* '/' */ { return nil }
    let nextIdx = u.index(after: sep)
    let level: String
    switch suffixLen {
    case 3:
        let b0 = u[nextIdx] | 0x20
        let i1 = u.index(after: nextIdx); let b1 = u[i1] | 0x20
        let i2 = u.index(after: i1); let b2 = u[i2] | 0x20
        if b0 == 0x6F && b1 == 0x66 && b2 == 0x66 { level = "off" }
        else if b0 == 0x6C && b1 == 0x6F && b2 == 0x77 { level = "low" }
        else if b0 == 0x6D && b1 == 0x61 && b2 == 0x78 { level = "max" }
        else { return nil }
    case 4:
        let b0 = u[nextIdx] | 0x20
        let i1 = u.index(after: nextIdx); let b1 = u[i1] | 0x20
        let i2 = u.index(after: i1); let b2 = u[i2] | 0x20
        let i3 = u.index(after: i2); let b3 = u[i3] | 0x20
        if b0 == 0x68 && b1 == 0x69 && b2 == 0x67 && b3 == 0x68 { level = "high" }
        else { return nil }
    case 5:
        let b0 = u[nextIdx] | 0x20
        let i1 = u.index(after: nextIdx); let b1 = u[i1] | 0x20
        let i2 = u.index(after: i1); let b2 = u[i2] | 0x20
        let i3 = u.index(after: i2); let b3 = u[i3] | 0x20
        let i4 = u.index(after: i3); let b4 = u[i4] | 0x20
        if b0 == 0x78 && b1 == 0x68 && b2 == 0x69 && b3 == 0x67 && b4 == 0x68 { level = "xhigh" }
        else { return nil }
    case 6:
        let suffix = String(s[nextIdx...]).lowercased()
        guard suffix == "medium" else { return nil }
        level = "medium"
    case 7:
        let suffix = String(s[nextIdx...]).lowercased()
        guard suffix == "minimal" else { return nil }
        level = "minimal"
    default:
        return nil
    }
    return (base: String(s[..<sep]), level: level)
}
func groupModelVariants(_ rawModels: [String]) -> [GroupedModel] {
    var unique: [String] = []
    unique.reserveCapacity(rawModels.count)
    var seen: Set<String> = []
    seen.reserveCapacity(rawModels.count)
    for raw in rawModels {
        let id = fastTrimASCII(raw)
        if !id.isEmpty, seen.insert(id).inserted { unique.append(id) }
    }
    if unique.isEmpty { return [] }
    var splitCache: [(base: String, level: String)?] = []
    splitCache.reserveCapacity(unique.count)
    var suffixedByBase: [String: [String: String]] = [:]
    var firstRawByBase: [String: String] = [:]
    for id in unique {
        let split = splitThinkingLevelSuffix(id)
        splitCache.append(split)
        guard let split else { continue }
        if suffixedByBase[split.base] == nil {
            suffixedByBase[split.base] = [split.level: id]
            firstRawByBase[split.base] = id
        } else if suffixedByBase[split.base]?[split.level] == nil {
            suffixedByBase[split.base]?[split.level] = id
        }
    }
    var mergedBases: Set<String> = []
    for (base, levelMap) in suffixedByBase where levelMap.count >= 2 { mergedBases.insert(base) }
    var out: [GroupedModel] = []
    out.reserveCapacity(unique.count)
    var emittedBases: Set<String> = []
    emittedBases.reserveCapacity(mergedBases.count)
    for i in 0..<unique.count {
        let id = unique[i]
        let split = splitCache[i]
        let mergedBase: String?
        if mergedBases.contains(id) { mergedBase = id }
        else if let split, mergedBases.contains(split.base) { mergedBase = split.base }
        else { mergedBase = nil }
        if let mergedBase {
            if !emittedBases.insert(mergedBase).inserted { continue }
            let levelMap = suffixedByBase[mergedBase] ?? [:]
            var variants: [ModelVariant] = []
            variants.reserveCapacity(levelMap.count + 1)
            if seen.contains(mergedBase) { variants.append(ModelVariant(level: "", modelId: mergedBase)) }
            for lvl in thinkingLevelOrder { if let modelId = levelMap[lvl] { variants.append(ModelVariant(level: lvl, modelId: modelId)) } }
            var defaultId = firstRawByBase[mergedBase] ?? variants.first?.modelId ?? mergedBase
            for pref in thinkingLevelDefaultPreference { if let hit = levelMap[pref] { defaultId = hit; break } }
            out.append(GroupedModel(id: mergedBase, hasVariants: true, variants: variants, defaultModelId: defaultId))
            continue
        }
        out.append(GroupedModel(id: id, hasVariants: false, variants: [ModelVariant(level: "", modelId: id)], defaultModelId: id))
    }
    return out
}
func findGroupedModel(_ groups: [GroupedModel], rawModel: String) -> (group: GroupedModel, variant: ModelVariant)? { let target = rawModel.trimmingCharacters(in: .whitespacesAndNewlines); guard !target.isEmpty else { return nil }; for group in groups { if let variant = group.variants.first(where: { $0.modelId == target }) { return (group, variant) } }; for group in groups where group.id == target { if let def = group.variants.first(where: { $0.modelId == group.defaultModelId }) ?? group.variants.first { return (group, def) } }; return nil }
func pickModelVariant(_ group: GroupedModel, preferredLevel: String?, query: String = "") -> String {
    guard group.hasVariants else { return group.defaultModelId }; let q = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    if !q.isEmpty { let exactMatches = group.variants.filter { $0.modelId.lowercased().contains(q) && !group.id.lowercased().contains(q) }; if exactMatches.count == 1 { return exactMatches[0].modelId } }
    if let preferredLevel, !preferredLevel.isEmpty,
       let matched = group.variants.first(where: { $0.level == preferredLevel }) { return matched.modelId }
    return group.defaultModelId
}
func splitCompactModelDisplay(_ rawModel: String, catalogModels: [String]?, displayNames: [String: String]? = nil, fallback: String, precomputedGroups: [GroupedModel]? = nil, precomputedIndex: ModelCatalogIndex? = nil) -> (label: String, thinkingLevel: String?) {
    let trimmed = fastTrimASCII(rawModel); guard !trimmed.isEmpty else { return (fallback, nil) }
    var matchedInCatalog = false
    if let idx = precomputedIndex, !idx.isEmpty {
        if let match = idx.match(trimmed) {
            matchedInCatalog = true
            if match.group.hasVariants, !match.variant.level.isEmpty {
                let label = idx.displayNameByGroupId[match.group.id] ?? resolveGroupDisplayName(match.group, displayNames: displayNames)
                return (label.isEmpty ? fallback : label, match.variant.level)
            }
            let label = idx.displayNameByGroupId[match.group.id] ?? resolveGroupDisplayName(match.group, displayNames: displayNames)
            return (label.isEmpty ? fallback : label, nil)
        }
    } else if let groups = precomputedGroups, !groups.isEmpty {
        if let match = findGroupedModel(groups, rawModel: trimmed) {
            matchedInCatalog = true
            if match.group.hasVariants, !match.variant.level.isEmpty {
                let label = resolveGroupDisplayName(match.group, displayNames: displayNames)
                return (label.isEmpty ? fallback : label, match.variant.level)
            }
            let label = resolveGroupDisplayName(match.group, displayNames: displayNames)
            return (label.isEmpty ? fallback : label, nil)
        }
    } else if let catalogModels, !catalogModels.isEmpty {
        let groups = groupModelVariants(catalogModels)
        if let match = findGroupedModel(groups, rawModel: trimmed) {
            matchedInCatalog = true
            if match.group.hasVariants, !match.variant.level.isEmpty {
                let label = resolveGroupDisplayName(match.group, displayNames: displayNames)
                return (label.isEmpty ? fallback : label, match.variant.level)
            }
            let label = resolveGroupDisplayName(match.group, displayNames: displayNames)
            return (label.isEmpty ? fallback : label, nil)
        }
    }
    if !matchedInCatalog {
        let directName = displayNames?[trimmed]?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        if let suffix = splitUnmatchedThinkingSuffix(trimmed) {
            let label = directName.isEmpty
                ? formatModelDisplayName(suffix.base, displayNames: displayNames, stripThinking: true)
                : stripParenthesizedThinkingLevel(directName)
            return (label.isEmpty ? fallback : label, suffix.level)
        }
        if !directName.isEmpty, let paren = extractParenthesizedThinkingLevel(directName), paren.level != "default" {
            return (paren.stripped.isEmpty ? fallback : paren.stripped, paren.level)
        }
    }
    let label = formatModelDisplayName(trimmed, displayNames: displayNames, stripThinking: false); return (label.isEmpty ? fallback : label, nil)
}
func formatCompactModelSummary(_ rawModel: String, catalogModels: [String]?, displayNames: [String: String]? = nil, fallback: String = "", precomputedGroups: [GroupedModel]? = nil, precomputedIndex: ModelCatalogIndex? = nil) -> String { let split = splitCompactModelDisplay(rawModel, catalogModels: catalogModels, displayNames: displayNames, fallback: fallback, precomputedGroups: precomputedGroups, precomputedIndex: precomputedIndex); if let lvl = split.thinkingLevel, !lvl.isEmpty { return "\(split.label) · \(formatThinkingLevelLabel(lvl))" }; return split.label }
func resolveCatalogForModel(_ rawModel: String, harness: String?, harnesses: [HarnessInfo], models: [String: [String]], modelNames: [String: [String: String]]) -> (catalog: [String], displayNames: [String: String]?, matchedHarnessId: String?) { let h = (harness ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !h.isEmpty { return (models[h] ?? [], modelNames[h], h) }; let trimmed = rawModel.trimmingCharacters(in: .whitespacesAndNewlines); if !trimmed.isEmpty { for info in harnesses { let cat = models[info.id] ?? []; if !cat.isEmpty, findGroupedModel(groupModelVariants(cat), rawModel: trimmed) != nil { return (cat, modelNames[info.id], info.id) } } }; if let first = harnesses.first { return (models[first.id] ?? [], modelNames[first.id], first.id) }; return ([], nil, nil) }
private let modelBrandTokens: [String: String] = ["gpt": "GPT", "oss": "OSS", "glm": "GLM", "deepseek": "DeepSeek", "minimax": "MiniMax", "chatgpt": "ChatGPT", "openai": "OpenAI", "ai": "AI", "it": "IT", "vl": "VL", "o1": "o1", "o3": "o3", "o4": "o4", "xhigh": "Extra"]

private func isSizeToken(_ s: String) -> Bool {
    let u = s.utf8
    guard u.count >= 2 else { return false }
    let last = u[u.index(before: u.endIndex)] | 0x20
    guard last == 0x62 || last == 0x6B || last == 0x6D || last == 0x74 else { return false } // b, k, m, t
    let bodyEnd = u.index(before: u.endIndex)
    var i = u.startIndex
    var digitsBeforeDot = 0
    while i < bodyEnd && isASCIIDigit(u[i]) {
        digitsBeforeDot += 1
        i = u.index(after: i)
    }
    guard digitsBeforeDot > 0 else { return false }
    if i == bodyEnd { return true }
    guard u[i] == 0x2E /* '.' */ else { return false }
    i = u.index(after: i)
    var digitsAfterDot = 0
    while i < bodyEnd && isASCIIDigit(u[i]) {
        digitsAfterDot += 1
        i = u.index(after: i)
    }
    return digitsAfterDot > 0 && i == bodyEnd
}

private func isVersionPrefixToken(_ s: String) -> Bool {
    let u = s.utf8
    guard u.count >= 2 else { return false }
    let first = u[u.startIndex] | 0x20
    guard first == 0x76 || first == 0x6D || first == 0x72 || first == 0x6B else { return false } // v, m, r, k
    var i = u.index(after: u.startIndex)
    var hasDigitsInSegment = false
    while i < u.endIndex {
        let b = u[i]
        if isASCIIDigit(b) {
            hasDigitsInSegment = true
        } else if b == 0x2E /* '.' */ {
            guard hasDigitsInSegment else { return false }
            hasDigitsInSegment = false
        } else {
            return false
        }
        i = u.index(after: i)
    }
    return hasDigitsInSegment
}

@inline(__always)
private func isShortIntToken(_ s: String) -> Bool {
    let u = s.utf8
    let c = u.count
    guard c == 1 || c == 2 else { return false }
    for b in u where !isASCIIDigit(b) { return false }
    return true
}

func stripParenthesizedThinkingLevel(_ label: String) -> String {
    let s = label.trimmingCharacters(in: .whitespacesAndNewlines)
    return extractParenthesizedThinkingLevel(s)?.stripped ?? s
}
func splitModelRoutePrefix(_ rawModel: String) -> (prefix: String, tail: String) { let s = rawModel.trimmingCharacters(in: .whitespacesAndNewlines); guard let slashIdx = s.lastIndex(of: "/"), slashIdx > s.startIndex, s.index(after: slashIdx) < s.endIndex else { return ("", s) }; return (String(s[..<slashIdx]).trimmingCharacters(in: .whitespacesAndNewlines), String(s[s.index(after: slashIdx)...]).trimmingCharacters(in: .whitespacesAndNewlines)) }
func humanizeModelSlug(_ rawModel: String) -> String {
    let tail = splitModelRoutePrefix(rawModel).tail; guard !tail.isEmpty else { return "" }; var core = stripTrailingDateSuffix(tail); var ctxSuffix = ""; if let atIdx = core.firstIndex(of: "@"), atIdx > core.startIndex, core.index(after: atIdx) < core.endIndex { ctxSuffix = String(core[core.index(after: atIdx)...]).trimmingCharacters(in: .whitespacesAndNewlines); core = String(core[..<atIdx]).trimmingCharacters(in: .whitespacesAndNewlines) }; let rawTokens = core.split { $0 == "-" || $0 == "_" }.map(String.init).filter { !$0.isEmpty }; guard !rawTokens.isEmpty else { return tail }
    func formatToken(_ tok: String) -> String { let low = tok.lowercased(); if let mapped = modelBrandTokens[low] { return mapped }; if isSizeToken(tok) { return tok.uppercased() }; if isVersionPrefixToken(tok) { return tok.prefix(1).uppercased() + tok.dropFirst() }; if tok.contains(where: { $0.isUppercase }) { return tok }; return tok.prefix(1).uppercased() + tok.dropFirst() }
    var out = ""; var prevLow = ""
    var i = 0
    while i < rawTokens.count {
        var tok = rawTokens[i]; let low = tok.lowercased()
        if isShortIntToken(tok),
           i + 1 < rawTokens.count,
           isShortIntToken(rawTokens[i + 1]),
           prevLow != "gpt",
           prevLow != "glm" { tok = "\(tok).\(rawTokens[i + 1])"; i += 1 }
        let formatted = formatToken(tok); if out.isEmpty { out = formatted } else if (prevLow == "gpt" && ((tok.first?.isNumber == true) || low == "oss")) || (prevLow == "glm" && (tok.first?.isNumber == true)) || ((prevLow == "o1" || prevLow == "o3" || prevLow == "o4") && (low == "mini" || low == "pro")) { out += "-" + formatted } else { out += " " + formatted }; prevLow = low; i += 1
    }
    if !ctxSuffix.isEmpty { out += " (\(ctxSuffix.uppercased()))" }; return out.isEmpty ? tail : out
}
func formatModelDisplayName(_ rawModel: String, displayNames: [String: String]? = nil, stripThinking: Bool = false) -> String { let trimmed = rawModel.trimmingCharacters(in: .whitespacesAndNewlines); guard !trimmed.isEmpty else { return "" }; if let direct = displayNames?[trimmed]?.trimmingCharacters(in: .whitespacesAndNewlines), !direct.isEmpty { return stripThinking ? stripParenthesizedThinkingLevel(direct) : direct }; return humanizeModelSlug(trimmed) }
func formatModelFallbackNotice(
    _ info: ModelFallbackInfo?,
    harnesses: [HarnessInfo] = [],
    models: [String: [String]] = [:],
    modelNames: [String: [String: String]] = [:],
    includeRoutineName: Bool = false,
    t: (String, [String: String]) -> String
) -> String {
    guard let info, info.hasContent else { return "" }
    func resolveSide(explicitDisplay: String?, rawModel: String?, rawHarness: String?) -> (label: String, thinkingLevel: String?) {
        let direct = (explicitDisplay ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let model = (rawModel ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let harness = (rawHarness ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let catalog = harness.isEmpty ? nil : models[harness]
        let names = harness.isEmpty ? nil : modelNames[harness]
        if !direct.isEmpty {
            let level = model.isEmpty ? nil : splitCompactModelDisplay(model, catalogModels: catalog, displayNames: names, fallback: "").thinkingLevel
            return (direct, level)
        }
        guard !model.isEmpty else { return ("", nil) }
        let split = splitCompactModelDisplay(model, catalogModels: catalog, displayNames: names, fallback: model)
        return (split.label.isEmpty ? model : split.label, split.thinkingLevel)
    }
    func harnessTitle(_ raw: String?) -> String {
        let key = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard !key.isEmpty else { return "" }
        if let found = harnesses.first(where: { $0.id.lowercased() == key.lowercased() }) {
            let title = found.title.trimmingCharacters(in: .whitespacesAndNewlines)
            if !title.isEmpty { return title }
        }
        return key
    }
    let fromSide = resolveSide(explicitDisplay: info.fromDisplayName, rawModel: info.fromModel, rawHarness: info.fromHarness)
    let toSide = resolveSide(explicitDisplay: info.toDisplayName, rawModel: info.toModel, rawHarness: info.toHarness)
    var fromLabel = fromSide.label
    var toLabel = toSide.label
    if !fromLabel.isEmpty && !toLabel.isEmpty && fromLabel.lowercased() == toLabel.lowercased() {
        if fromSide.thinkingLevel != toSide.thinkingLevel {
            if let fl = fromSide.thinkingLevel, !fl.isEmpty {
                fromLabel += " (\(formatThinkingLevelLabel(fl, translate: { t($0, [:]) })))"
            }
            if let tl = toSide.thinkingLevel, !tl.isEmpty {
                toLabel += " (\(formatThinkingLevelLabel(tl, translate: { t($0, [:]) })))"
            }
        }
        if fromLabel.lowercased() == toLabel.lowercased() {
            let fh = harnessTitle(info.fromHarness)
            let th = harnessTitle(info.toHarness)
            if !fh.isEmpty && !th.isEmpty && fh.lowercased() != th.lowercased() {
                fromLabel += " (\(fh))"
                toLabel += " (\(th))"
            }
        }
    }
    let body: String
    if !fromLabel.isEmpty && !toLabel.isEmpty {
        body = t("msgModelFallback", ["from": fromLabel, "to": toLabel])
    } else if !toLabel.isEmpty {
        body = t("msgModelFallbackTo", ["to": toLabel])
    } else {
        body = t("msgModelFallbackDefault", [:])
    }
    let routineName = includeRoutineName ? (info.routineName ?? "").trimmingCharacters(in: .whitespacesAndNewlines) : ""
    return routineName.isEmpty ? body : "\(routineName) · \(body)"
}
enum ModelLogoVendor: String, Equatable, CaseIterable {
    case google
    case anthropic
    case openai
    case deepseek
    case xai
    case qwen
    case kimi
    case glm
    case minimax
    case meta
    case mistral
}
private struct ModelVendorPrefixSpec {
    let vendor: ModelLogoVendor
    let routeTokens: [String]
    let prefixes: [String]
}
private let harnessLogoVendors: [String: ModelLogoVendor] = [
    "agy": .google,
    "claude": .anthropic,
    "codex": .openai,
    "dsh": .deepseek,
    "grok": .xai,
]
private let modelVendorPrefixSpecs: [ModelVendorPrefixSpec] = [
    ModelVendorPrefixSpec(vendor: .google, routeTokens: ["google", "google-ai", "google-vertex", "vertex", "gemini", "antigravity", "agy"], prefixes: ["google ai", "google", "gemini"]),
    ModelVendorPrefixSpec(vendor: .anthropic, routeTokens: ["anthropic", "claude"], prefixes: ["anthropic", "claude"]),
    ModelVendorPrefixSpec(vendor: .openai, routeTokens: ["openai", "chatgpt", "codex"], prefixes: ["openai", "chatgpt"]),
    ModelVendorPrefixSpec(vendor: .deepseek, routeTokens: ["deepseek", "deepseek-ai", "dsh"], prefixes: ["deepseek ai", "deepseek"]),
    ModelVendorPrefixSpec(vendor: .xai, routeTokens: ["xai", "x-ai", "grok"], prefixes: ["xai", "x-ai", "grok"]),
    ModelVendorPrefixSpec(vendor: .qwen, routeTokens: ["qwen", "alibaba", "dashscope", "aliyun"], prefixes: ["alibaba", "qwen"]),
    ModelVendorPrefixSpec(vendor: .kimi, routeTokens: ["kimi", "moonshot", "moonshotai", "moonshot-ai"], prefixes: ["moonshotai", "moonshot ai", "moonshot", "kimi"]),
    ModelVendorPrefixSpec(vendor: .glm, routeTokens: ["glm", "zhipu", "zhipuai", "z-ai", "zai", "bigmodel"], prefixes: ["zhipuai", "zhipu ai", "zhipu", "z.ai", "z-ai", "glm"]),
    ModelVendorPrefixSpec(vendor: .minimax, routeTokens: ["minimax", "minimax-ai"], prefixes: ["minimax ai", "minimax"]),
    ModelVendorPrefixSpec(vendor: .meta, routeTokens: ["meta", "meta-llama", "llama"], prefixes: ["meta", "llama"]),
    ModelVendorPrefixSpec(vendor: .mistral, routeTokens: ["mistral", "mistralai"], prefixes: ["mistralai", "mistral ai", "mistral"]),
]
private let modelVendorSpecById: [ModelLogoVendor: ModelVendorPrefixSpec] = Dictionary(uniqueKeysWithValues: modelVendorPrefixSpecs.map { ($0.vendor, $0) })
func resolveHarnessLogoVendor(_ harnessId: String?) -> ModelLogoVendor? {
    let key = (harnessId ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    guard !key.isEmpty else { return nil }
    return harnessLogoVendors[key]
}
@inline(__always)
private func isModelPrefixSeparatorByte(_ b: UInt8) -> Bool {
    b == 0x20 || b == 0x2D || b == 0x5F || b == 0x3A || b == 0x2F // ' ', '-', '_', ':', '/'
}
private func isSafeCompactModelRemainder(_ candidate: String) -> Bool {
    var core = candidate.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !core.isEmpty else { return false }
    while core.hasSuffix(")"), let openIdx = core.lastIndex(of: "(") {
        core = String(core[..<openIdx]).trimmingCharacters(in: .whitespacesAndNewlines)
    }
    guard !core.isEmpty else { return false }
    var letters = 0
    var digits = 0
    var hasDigitDotDigit = false
    let scalars = Array(core.unicodeScalars)
    for i in scalars.indices {
        let sc = scalars[i]
        if (sc.value >= 0x41 && sc.value <= 0x5A) || (sc.value >= 0x61 && sc.value <= 0x7A) {
            letters += 1
        } else if sc.value >= 0x30 && sc.value <= 0x39 {
            digits += 1
        } else if sc.value == 0x2E, i > 0, i + 1 < scalars.count {
            let prev = scalars[i - 1].value
            let next = scalars[i + 1].value
            if prev >= 0x30 && prev <= 0x39 && next >= 0x30 && next <= 0x39 {
                hasDigitDotDigit = true
            }
        } else if sc.value >= 0x80 && CharacterSet.letters.contains(sc) {
            letters += 1
        }
    }
    if letters + digits < 2 { return false }
    if letters == 0 { return hasDigitDotDigit }
    return true
}
private func matchModelPrefixAtStart(_ text: String, lower: String, prefix: String) -> String? {
    let pUtf8 = prefix.utf8
    let lUtf8 = lower.utf8
    let tUtf8 = text.utf8
    let pCount = pUtf8.count
    guard tUtf8.count >= pCount, lUtf8.count == tUtf8.count else {
        guard lower.hasPrefix(prefix), text.count >= prefix.count else { return nil }
        if text.count == prefix.count { return "" }
        let afterIdx = text.index(text.startIndex, offsetBy: prefix.count)
        guard let nextByte = text[afterIdx].asciiValue,
              isModelPrefixSeparatorByte(nextByte) || isASCIIDigit(nextByte) else { return nil }
        var idx = afterIdx
        while idx < text.endIndex, let b = text[idx].asciiValue, isModelPrefixSeparatorByte(b) {
            idx = text.index(after: idx)
        }
        return String(text[idx...]).trimmingCharacters(in: .whitespacesAndNewlines)
    }
    var pi = pUtf8.startIndex
    var li = lUtf8.startIndex
    while pi < pUtf8.endIndex {
        if lUtf8[li] != pUtf8[pi] { return nil }
        pi = pUtf8.index(after: pi)
        li = lUtf8.index(after: li)
    }
    if tUtf8.count == pCount { return "" }
    let afterIdx = tUtf8.index(tUtf8.startIndex, offsetBy: pCount)
    let nextByte = tUtf8[afterIdx]
    guard isModelPrefixSeparatorByte(nextByte) || isASCIIDigit(nextByte) else { return nil }
    var idx = afterIdx
    while idx < tUtf8.endIndex && isModelPrefixSeparatorByte(tUtf8[idx]) {
        idx = tUtf8.index(after: idx)
    }
    return String(text[idx...]).trimmingCharacters(in: .whitespacesAndNewlines)
}
private func findModelVendorByRouteSegments(_ segments: [String], restrictedSpec: ModelVendorPrefixSpec?) -> ModelVendorPrefixSpec? {
    let candidates = restrictedSpec.map { [$0] } ?? modelVendorPrefixSpecs
    for spec in candidates {
        for seg in segments where spec.routeTokens.contains(seg) { return spec }
    }
    return nil
}
private func findModelVendorByLabelPrefix(_ text: String, restrictedSpec: ModelVendorPrefixSpec?) -> ModelVendorPrefixSpec? {
    let lower = text.lowercased()
    let candidates = restrictedSpec.map { [$0] } ?? modelVendorPrefixSpecs
    for spec in candidates {
        for prefix in spec.prefixes where matchModelPrefixAtStart(text, lower: lower, prefix: prefix) != nil {
            return spec
        }
    }
    return nil
}
func formatCompactModelLabelWithLogo(_ rawOrLabel: String, harnessId: String?) -> String {
    guard let vendor = resolveHarnessLogoVendor(harnessId) else {
        return rawOrLabel.trimmingCharacters(in: .whitespacesAndNewlines)
    }
    return formatCompactModelLabelWithLogo(rawOrLabel, hasVendorLogo: true, logoVendor: vendor)
}
func formatCompactModelLabelWithLogo(_ rawOrLabel: String, hasVendorLogo: Bool, logoVendor: ModelLogoVendor? = nil) -> String {
    let trimmed = rawOrLabel.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty else { return "" }
    var activeSpec: ModelVendorPrefixSpec? = logoVendor.flatMap { modelVendorSpecById[$0] }
    let allowed = logoVendor != nil ? (activeSpec != nil) : hasVendorLogo
    guard allowed else { return trimmed }

    var current = trimmed
    if current.contains("/") {
        let split = splitModelRoutePrefix(current)
        if !split.prefix.isEmpty && !split.tail.isEmpty {
            let segments = split.prefix
                .split(separator: "/")
                .map { $0.trimmingCharacters(in: .whitespacesAndNewlines).lowercased() }
                .filter { !$0.isEmpty }
            if let matched = findModelVendorByRouteSegments(segments, restrictedSpec: activeSpec) ?? findModelVendorByLabelPrefix(split.tail, restrictedSpec: activeSpec) {
                activeSpec = matched
                let normalizedTail = split.tail.contains(" ") ? split.tail : humanizeModelSlug(split.tail)
                if isSafeCompactModelRemainder(normalizedTail) {
                    current = normalizedTail
                }
            }
        }
    }

    for _ in 0..<3 {
        let lower = current.lowercased()
        let candidates = activeSpec.map { [$0] } ?? modelVendorPrefixSpecs
        var stripped = false
        for spec in candidates {
            for prefix in spec.prefixes {
                guard let remainder = matchModelPrefixAtStart(current, lower: lower, prefix: prefix) else { continue }
                if isSafeCompactModelRemainder(remainder) {
                    activeSpec = spec
                    current = remainder
                    stripped = true
                }
                break
            }
            if stripped { break }
        }
        if !stripped { break }
    }
    return current
}
func resolveGroupDisplayName(_ group: GroupedModel, displayNames: [String: String]? = nil) -> String { if let displayNames { if let direct = displayNames[group.id]?.trimmingCharacters(in: .whitespacesAndNewlines), !direct.isEmpty { return group.hasVariants ? stripParenthesizedThinkingLevel(direct) : direct }; if group.hasVariants { if let defName = displayNames[group.defaultModelId]?.trimmingCharacters(in: .whitespacesAndNewlines), !defName.isEmpty { return stripParenthesizedThinkingLevel(defName) }; for v in group.variants { if let vn = displayNames[v.modelId]?.trimmingCharacters(in: .whitespacesAndNewlines), !vn.isEmpty { return stripParenthesizedThinkingLevel(vn) } } } }; return humanizeModelSlug(group.id) }
private let isoLock = NSLock(); private var isoParseCache: [String: Date] = [:]; private let isoParseCacheLimit = 2048
private let isoFracFormatter: ISO8601DateFormatter = { let f = ISO8601DateFormatter(); f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]; return f }()
private let isoPlainFormatter: ISO8601DateFormatter = { let f = ISO8601DateFormatter(); f.formatOptions = [.withInternetDateTime]; return f }()
private let byteCountLock = NSLock()
private let sharedFileByteCountFormatter: ByteCountFormatter = {
    let f = ByteCountFormatter()
    f.countStyle = .file
    return f
}()
private var byteCountCacheLocale: String = ""
private var byteCountCache: [Int64: String] = [:]
func fastFormatByteCount(_ bytes: Int64) -> String {
    let localeId = Locale.current.identifier
    byteCountLock.lock()
    defer { byteCountLock.unlock() }
    if byteCountCacheLocale != localeId {
        byteCountCacheLocale = localeId
        byteCountCache.removeAll(keepingCapacity: true)
    } else if let hit = byteCountCache[bytes] {
        return hit
    }
    let formatted = sharedFileByteCountFormatter.string(fromByteCount: bytes)
    if byteCountCache.count >= 512 { byteCountCache.removeAll(keepingCapacity: true) }
    byteCountCache[bytes] = formatted
    return formatted
}
func parseISO(_ s: String?) -> Date? { guard let s, !s.isEmpty else { return nil }; if let ms = parseFastRFC3339EpochMs(s) { return Date(timeIntervalSince1970: Double(ms) / 1000.0) }; isoLock.lock(); defer { isoLock.unlock() }; if let cached = isoParseCache[s] { return cached }; let parsed = isoFracFormatter.date(from: s) ?? isoPlainFormatter.date(from: s); if let parsed { if isoParseCache.count >= isoParseCacheLimit { isoParseCache.removeAll(keepingCapacity: true) }; isoParseCache[s] = parsed }; return parsed }
func formatISO(_ d: Date) -> String {
    let ti = d.timeIntervalSince1970
    guard ti.isFinite else { isoLock.lock(); defer { isoLock.unlock() }; return isoFracFormatter.string(from: d) }
    let roundedMs = (ti * 1000.0).rounded()
    // Fast lock-free UTC RFC3339 formatter for standard 4-digit years (0000..9999).
    // Matches ISO8601DateFormatter([.withInternetDateTime, .withFractionalSeconds]) byte-for-byte.
    if roundedMs >= -62_135_596_800_000.0 && roundedMs <= 253_402_300_799_999.0 {
        let totalMs = Int64(roundedMs)
        let remMs = totalMs % 1000
        let ms: Int
        let totalSec: Int64
        if remMs < 0 {
            ms = Int(remMs + 1000)
            totalSec = (totalMs / 1000) - 1
        } else {
            ms = Int(remMs)
            totalSec = totalMs / 1000
        }
        let remDay = totalSec % 86_400
        let secOfDay: Int
        let days: Int64
        if remDay < 0 {
            secOfDay = Int(remDay + 86_400)
            days = (totalSec / 86_400) - 1
        } else {
            secOfDay = Int(remDay)
            days = totalSec / 86_400
        }
        let z = days + 719_468
        let era = (z >= 0 ? z : z - 146_096) / 146_097
        let doe = z - era * 146_097
        let yoe = (doe - doe / 1460 + doe / 36_524 - doe / 146_096) / 365
        let doy = doe - (365 * yoe + yoe / 4 - yoe / 100)
        let mp = (5 * doy + 2) / 153
        let day = Int(doy - (153 * mp + 2) / 5 + 1)
        let month = Int(mp < 10 ? mp + 3 : mp - 9)
        let year = Int(yoe + era * 400) + (month <= 2 ? 1 : 0)
        if year >= 0 && year <= 9999 {
            let hour = secOfDay / 3600
            let minute = (secOfDay % 3600) / 60
            let second = secOfDay % 60
            var buf = [UInt8](repeating: 0, count: 24)
            buf[0] = UInt8(48 &+ (year / 1000))
            buf[1] = UInt8(48 &+ ((year / 100) % 10))
            buf[2] = UInt8(48 &+ ((year / 10) % 10))
            buf[3] = UInt8(48 &+ (year % 10))
            buf[4] = 0x2D
            buf[5] = UInt8(48 &+ (month / 10))
            buf[6] = UInt8(48 &+ (month % 10))
            buf[7] = 0x2D
            buf[8] = UInt8(48 &+ (day / 10))
            buf[9] = UInt8(48 &+ (day % 10))
            buf[10] = 0x54
            buf[11] = UInt8(48 &+ (hour / 10))
            buf[12] = UInt8(48 &+ (hour % 10))
            buf[13] = 0x3A
            buf[14] = UInt8(48 &+ (minute / 10))
            buf[15] = UInt8(48 &+ (minute % 10))
            buf[16] = 0x3A
            buf[17] = UInt8(48 &+ (second / 10))
            buf[18] = UInt8(48 &+ (second % 10))
            buf[19] = 0x2E
            buf[20] = UInt8(48 &+ (ms / 100))
            buf[21] = UInt8(48 &+ ((ms / 10) % 10))
            buf[22] = UInt8(48 &+ (ms % 10))
            buf[23] = 0x5A
            return String(decoding: buf, as: UTF8.self)
        }
    }
    isoLock.lock(); defer { isoLock.unlock() }; return isoFracFormatter.string(from: d)
}
func epochMsFromAny(_ raw: Any?) -> Int64? { if raw is Bool { return nil }; if let n = raw as? NSNumber { let d = n.doubleValue; guard d.isFinite, d > 0 else { return nil }; return Int64(d.rounded()) }; if let s = raw as? String { let trimmed = s.trimmingCharacters(in: .whitespacesAndNewlines); guard !trimmed.isEmpty else { return nil }; if let i = Int64(trimmed) { return i > 0 ? i : nil }; if let d = parseISO(trimmed) { let ms = Int64((d.timeIntervalSince1970 * 1000.0).rounded()); return ms > 0 ? ms : nil } }; return nil }
func isoStringFromAnyTimestamp(_ raw: Any?) -> String? { if let s = raw as? String { let trimmed = s.trimmingCharacters(in: .whitespacesAndNewlines); guard !trimmed.isEmpty else { return nil }; if let ms = Int64(trimmed), ms > 0 { return formatISO(Date(timeIntervalSince1970: Double(ms) / 1000.0)) }; return trimmed }; if let ms = epochMsFromAny(raw), ms > 0 { return formatISO(Date(timeIntervalSince1970: Double(ms) / 1000.0)) }; return nil }
@inline(__always)
private func formatHHMMFromEpochSec(_ epochSec: Int64, isEn: Bool, tzOffsetSec: Int) -> String {
    let localSec = epochSec + Int64(tzOffsetSec)
    let secOfDay = ((localSec % 86_400) + 86_400) % 86_400
    let hour = Int(secOfDay / 3600)
    let minute = Int((secOfDay % 3600) / 60)
    let m10 = minute / 10
    let m1 = minute % 10
    if isEn {
        let h12 = hour % 12 == 0 ? 12 : hour % 12
        return hour < 12 ? "\(h12):\(m10)\(m1) AM" : "\(h12):\(m10)\(m1) PM"
    }
    let h10 = hour / 10
    let h1 = hour % 10
    return "\(h10)\(h1):\(m10)\(m1)"
}
private let localDayLock = NSLock()
private var cachedDayTzId: String = ""
private var cachedDayTzOffset: Int = 0
private var cachedYesterdayStartSec: Int64 = 0
private var cachedTodayStartSec: Int64 = 0
private var cachedTomorrowStartSec: Int64 = 0
private var cachedWindowHasDST: Bool = true
@inline(__always)
func civilMonthDay(fromLocalEpochSec localSec: Int64) -> (month: Int, day: Int) {
    let days = localSec >= 0 ? (localSec / 86_400) : ((localSec - 86_399) / 86_400)
    let z = days + 719_468
    let era = (z >= 0 ? z : z - 146_096) / 146_097
    let doe = z - era * 146_097
    let yoe = (doe - doe / 1460 + doe / 36_524 - doe / 146_096) / 365
    let doy = doe - (365 * yoe + yoe / 4 - yoe / 100)
    let mp = (5 * doy + 2) / 153
    let d = Int(doy - (153 * mp + 2) / 5 + 1)
    let m = Int(mp < 10 ? mp + 3 : mp - 9)
    return (m, d)
}
private func currentLocalDayWindow() -> (yesterdayStart: Int64, todayStart: Int64, tomorrowStart: Int64, tzOffset: Int, hasDST: Bool) {
    let now = Date()
    let nowSec = Int64(floor(now.timeIntervalSince1970))
    let tz = TimeZone.current
    let tzId = tz.identifier
    let tzOffNow = tz.secondsFromGMT(for: now)
    localDayLock.lock()
    defer { localDayLock.unlock() }
    if nowSec >= cachedTodayStartSec && nowSec < cachedTomorrowStartSec && tzId == cachedDayTzId && tzOffNow == cachedDayTzOffset {
        return (cachedYesterdayStartSec, cachedTodayStartSec, cachedTomorrowStartSec, cachedDayTzOffset, cachedWindowHasDST)
    }
    var cal = Calendar.current
    cal.timeZone = tz
    let todayStartDate = cal.startOfDay(for: now)
    let tomorrowStartDate = cal.date(byAdding: .day, value: 1, to: todayStartDate) ?? todayStartDate.addingTimeInterval(86_400)
    let yesterdayStartDate = cal.date(byAdding: .day, value: -1, to: todayStartDate) ?? todayStartDate.addingTimeInterval(-86_400)
    let yStart = Int64(floor(yesterdayStartDate.timeIntervalSince1970))
    let tStart = Int64(floor(todayStartDate.timeIntervalSince1970))
    let tmStart = Int64(floor(tomorrowStartDate.timeIntervalSince1970))
    let offY = tz.secondsFromGMT(for: yesterdayStartDate)
    let offT = tz.secondsFromGMT(for: todayStartDate)
    let offTm = tz.secondsFromGMT(for: tomorrowStartDate)
    let hasDST = (offY != tzOffNow) || (offT != tzOffNow) || (offTm != tzOffNow) || (tStart - yStart != 86_400) || (tmStart - tStart != 86_400)
    cachedDayTzId = tzId
    cachedDayTzOffset = tzOffNow
    cachedYesterdayStartSec = yStart
    cachedTodayStartSec = tStart
    cachedTomorrowStartSec = tmStart
    cachedWindowHasDST = hasDST
    return (yStart, tStart, tmStart, tzOffNow, hasDST)
}
private func formatShortTimeFromEpochSec(_ sec: Int64) -> String {
    let w = currentLocalDayWindow()
    if sec >= w.todayStart && sec < w.tomorrowStart {
        let tzOff = w.hasDST ? TimeZone.current.secondsFromGMT(for: Date(timeIntervalSince1970: Double(sec))) : w.tzOffset
        return formatHHMMFromEpochSec(sec, isEn: L.lang == "en", tzOffsetSec: tzOff)
    }
    if sec >= w.yesterdayStart && sec < w.todayStart {
        return L.t("yesterday")
    }
    let tzOff = TimeZone.current.secondsFromGMT(for: Date(timeIntervalSince1970: Double(sec)))
    let (m, d) = civilMonthDay(fromLocalEpochSec: sec + Int64(tzOff))
    return "\(m)/\(d)"
}
private func formatStampFromEpochSec(_ sec: Int64) -> String {
    let w = currentLocalDayWindow()
    let isEn = L.lang == "en"
    if sec >= w.todayStart && sec < w.tomorrowStart {
        let tzOff = w.hasDST ? TimeZone.current.secondsFromGMT(for: Date(timeIntervalSince1970: Double(sec))) : w.tzOffset
        let t = formatHHMMFromEpochSec(sec, isEn: isEn, tzOffsetSec: tzOff)
        return "\(L.t("today")) \(t)"
    }
    if sec >= w.yesterdayStart && sec < w.todayStart {
        let tzOff = w.hasDST ? TimeZone.current.secondsFromGMT(for: Date(timeIntervalSince1970: Double(sec))) : w.tzOffset
        let t = formatHHMMFromEpochSec(sec, isEn: isEn, tzOffsetSec: tzOff)
        return "\(L.t("yesterday")) \(t)"
    }
    let tzOff = TimeZone.current.secondsFromGMT(for: Date(timeIntervalSince1970: Double(sec)))
    let t = formatHHMMFromEpochSec(sec, isEn: isEn, tzOffsetSec: tzOff)
    let (m, d) = civilMonthDay(fromLocalEpochSec: sec + Int64(tzOff))
    switch L.lang {
    case "zh-CN", "zh-TW": return "\(m)月\(d)日 \(t)" // i18n:allow-cjk
    case "de": return "\(d).\(m). \(t)"
    case "ru": return "\(d).\(m) \(t)"
    case "es", "fr": return "\(d)/\(m) \(t)"
    default: return "\(m)/\(d) \(t)"
    }
}
private func hhmm(_ d: Date) -> String {
    let sec = Int64(floor(d.timeIntervalSince1970))
    return formatHHMMFromEpochSec(sec, isEn: L.lang == "en", tzOffsetSec: TimeZone.current.secondsFromGMT(for: d))
}
func formatShortTime(_ date: Date?) -> String {
    guard let d = date else { return "" }
    return formatShortTimeFromEpochSec(Int64(floor(d.timeIntervalSince1970)))
}
func formatShortTime(_ iso: String?) -> String {
    guard let iso, !iso.isEmpty else { return "" }
    if let ms = parseFastRFC3339EpochMs(iso) {
        let sec = ms >= 0 ? (ms / 1000) : ((ms - 999) / 1000)
        return formatShortTimeFromEpochSec(sec)
    }
    return formatShortTime(parseISO(iso))
}
func formatStamp(_ iso: String?) -> String {
    guard let iso, !iso.isEmpty else { return "" }
    if let ms = parseFastRFC3339EpochMs(iso) {
        let sec = ms >= 0 ? (ms / 1000) : ((ms - 999) / 1000)
        return formatStampFromEpochSec(sec)
    }
    guard let d = parseISO(iso) else { return "" }
    return formatStampFromEpochSec(Int64(floor(d.timeIntervalSince1970)))
}
private final class PreviewCacheKey: NSObject {
    let lang: String
    let text: String
    private let cachedHash: Int
    init(lang: String, text: String) {
        self.lang = lang
        self.text = text
        var h = Hasher()
        h.combine(lang)
        let utf8 = text.utf8
        let n = utf8.count
        h.combine(n)
        let hashed = utf8.withContiguousStorageIfAvailable { buf -> Bool in
            if n <= 64 {
                h.combine(bytes: UnsafeRawBufferPointer(buf))
            } else {
                h.combine(bytes: UnsafeRawBufferPointer(start: buf.baseAddress, count: 32))
                h.combine(bytes: UnsafeRawBufferPointer(start: buf.baseAddress?.advanced(by: n - 32), count: 32))
            }
            return true
        } ?? false
        if !hashed {
            if n <= 64 {
                h.combine(text)
            } else {
                for b in utf8.prefix(32) { h.combine(b) }
                for b in utf8.suffix(32) { h.combine(b) }
            }
        }
        self.cachedHash = h.finalize()
    }
    override var hash: Int { cachedHash }
    override func isEqual(_ object: Any?) -> Bool {
        guard let other = object as? PreviewCacheKey else { return false }
        return self === other || (cachedHash == other.cachedHash && lang == other.lang && text == other.text)
    }
}
private let plainPreviewCache: NSCache<PreviewCacheKey, NSString> = { let c = NSCache<PreviewCacheKey, NSString>(); c.countLimit = 256; return c }()
@inline(__always)
func fastTrimWhitespace(_ s: String) -> String {
    let utf8 = s.utf8
    guard !utf8.isEmpty else { return s }
    @inline(__always)
    func isASCIIWS(_ b: UInt8) -> Bool { b == 0x20 || (b >= 0x09 && b <= 0x0D) }
    var start = utf8.startIndex
    var end = utf8.endIndex
    let first = utf8[start]
    let last = utf8[utf8.index(before: end)]
    let firstIsWS: Bool
    if first < 0x80 {
        firstIsWS = isASCIIWS(first)
    } else {
        firstIsWS = s.unicodeScalars[start].properties.isWhitespace
    }
    let lastIsWS: Bool
    if last < 0x80 {
        lastIsWS = isASCIIWS(last)
    } else {
        lastIsWS = s.unicodeScalars[s.unicodeScalars.index(before: end)].properties.isWhitespace
    }
    if !firstIsWS && !lastIsWS { return s }
    while start < end {
        let b = utf8[start]
        if b < 0x80 {
            if isASCIIWS(b) { start = utf8.index(after: start) } else { break }
        } else {
            return s.trimmingCharacters(in: .whitespacesAndNewlines)
        }
    }
    if start == end { return "" }
    while end > start {
        let prev = utf8.index(before: end)
        let b = utf8[prev]
        if b < 0x80 {
            if isASCIIWS(b) { end = prev } else { break }
        } else {
            return s.trimmingCharacters(in: .whitespacesAndNewlines)
        }
    }
    if start == utf8.startIndex && end == utf8.endIndex { return s }
    return String(s[start..<end])
}
@inline(__always)
private func isPreviewStrippedScalar(_ sc: UnicodeScalar) -> Bool {
    switch sc.value {
    case 0x23, 0x3E, 0x2A, 0x60, 0x5F, 0x5B, 0x5D: return true // # > * ` _ [ ]
    default: return false
    }
}
private func appendCleanedPreview(_ sub: Substring, to out: inout String, pendingSpace: inout Bool) {
    for sc in sub.unicodeScalars {
        if isPreviewStrippedScalar(sc) { continue }
        if sc.properties.isWhitespace {
            if !out.isEmpty { pendingSpace = true }
            continue
        }
        if pendingSpace {
            out.append(" ")
            pendingSpace = false
        }
        out.unicodeScalars.append(sc)
    }
}
private func matchPreviewMarkdownLink(in s: String, from start: String.Index) -> (label: Substring, nextIndex: String.Index)? {
    let end = s.endIndex
    let labelStart = s.index(after: start)
    guard labelStart < end else { return nil }
    var cursor = labelStart
    while cursor < end && s[cursor] != "]" {
        cursor = s.index(after: cursor)
    }
    guard cursor > labelStart, cursor < end else { return nil }
    let labelEnd = cursor
    let openParen = s.index(after: cursor)
    guard openParen < end, s[openParen] == "(" else { return nil }
    var urlCursor = s.index(after: openParen)
    guard urlCursor < end else { return nil }
    if s[urlCursor] == "<" {
        urlCursor = s.index(after: urlCursor)
        let angleStart = urlCursor
        while urlCursor < end && s[urlCursor] != ">" && s[urlCursor] != "\n" {
            urlCursor = s.index(after: urlCursor)
        }
        guard urlCursor > angleStart, urlCursor < end, s[urlCursor] == ">" else { return nil }
        let closeParen = s.index(after: urlCursor)
        guard closeParen < end, s[closeParen] == ")" else { return nil }
        return (s[labelStart..<labelEnd], s.index(after: closeParen))
    }
    let urlStart = urlCursor
    while urlCursor < end && s[urlCursor] != ")" && !s[urlCursor].isWhitespace {
        urlCursor = s.index(after: urlCursor)
    }
    guard urlCursor > urlStart, urlCursor < end else { return nil }
    if s[urlCursor] == ")" {
        return (s[labelStart..<labelEnd], s.index(after: urlCursor))
    }
    // Optional whitespace + "title"
    var wsCount = 0
    while urlCursor < end && s[urlCursor].isWhitespace {
        wsCount += 1
        urlCursor = s.index(after: urlCursor)
    }
    guard wsCount > 0, urlCursor < end, s[urlCursor] == "\"" else { return nil }
    urlCursor = s.index(after: urlCursor)
    while urlCursor < end && s[urlCursor] != "\"" {
        urlCursor = s.index(after: urlCursor)
    }
    guard urlCursor < end, s[urlCursor] == "\"" else { return nil }
    let closeParen = s.index(after: urlCursor)
    guard closeParen < end, s[closeParen] == ")" else { return nil }
    return (s[labelStart..<labelEnd], s.index(after: closeParen))
}
@inline(__always)
private func isPreviewStrippedASCII(_ b: UInt8) -> Bool {
    b == 0x23 || b == 0x3E || b == 0x2A || b == 0x60 || b == 0x5F || b == 0x5B || b == 0x5D
}
@inline(__always)
private func isPreviewASCIIWS(_ b: UInt8) -> Bool {
    b == 0x20 || (b >= 0x09 && b <= 0x0D)
}
@inline(__always)
private func isPreviewUnicodeWSLead(_ buf: UnsafeBufferPointer<UInt8>, at i: Int, n: Int, b: UInt8) -> Bool {
    if b == 0xC2 {
        guard i &+ 1 < n else { return false }
        let b1 = buf[i &+ 1]
        return b1 == 0x85 || b1 == 0xA0
    }
    if b == 0xE1 {
        return i &+ 2 < n && buf[i &+ 1] == 0x9A && buf[i &+ 2] == 0x80
    }
    if b == 0xE2 {
        guard i &+ 2 < n else { return false }
        let b1 = buf[i &+ 1]
        let b2 = buf[i &+ 2]
        if b1 == 0x80 { return (b2 >= 0x80 && b2 <= 0x8A) || b2 == 0xA8 || b2 == 0xA9 || b2 == 0xAF }
        return b1 == 0x81 && b2 == 0x9F
    }
    // b == 0xE3: only U+3000 (E3 80 80) is whitespace; keep CJK punctuation like 。(E3 80 82) fast.
    return i &+ 2 < n && buf[i &+ 1] == 0x80 && buf[i &+ 2] == 0x80
}
private func scanPreviewSpecials(_ s: String) -> (hasFence: Bool, hasLink: Bool, needsClean: Bool) {
    func scan(_ buf: UnsafeBufferPointer<UInt8>) -> (Bool, Bool, Bool) {
        let n = buf.count
        var hasFence = false
        var hasLink = false
        var needsClean = false
        var prevWasSpace = false
        var i = 0
        while i < n {
            let b = buf[i]
            if b < 0x80 {
                if isPreviewStrippedASCII(b) {
                    needsClean = true
                    if b == 0x60 && !hasFence && i &+ 2 < n && buf[i &+ 1] == 0x60 && buf[i &+ 2] == 0x60 {
                        hasFence = true
                        if hasLink { return (true, true, true) }
                    } else if b == 0x5D && !hasLink && i &+ 1 < n && buf[i &+ 1] == 0x28 {
                        hasLink = true
                        if hasFence { return (true, true, true) }
                    }
                    prevWasSpace = false
                } else if isPreviewASCIIWS(b) {
                    if b != 0x20 || i == 0 || i &+ 1 == n || prevWasSpace {
                        needsClean = true
                    }
                    prevWasSpace = true
                } else {
                    prevWasSpace = false
                }
                i &+= 1
            } else {
                if (b == 0xC2 || b == 0xE1 || b == 0xE2 || b == 0xE3) && isPreviewUnicodeWSLead(buf, at: i, n: n, b: b) {
                    needsClean = true
                }
                prevWasSpace = false
                if b < 0xE0 { i &+= 2 }
                else if b < 0xF0 { i &+= 3 }
                else { i &+= 4 }
            }
        }
        return (hasFence, hasLink, needsClean)
    }
    if let res = s.utf8.withContiguousStorageIfAvailable(scan) { return res }
    return Array(s.utf8).withUnsafeBufferPointer(scan)
}
private func plainPreviewFastNoSpecials(_ s: String) -> String? {
    s.utf8.withContiguousStorageIfAvailable { buf -> String in
        let n = buf.count
        var out: [UInt8] = []
        out.reserveCapacity(min(n, 512))
        var pendingSpace = false
        var i = 0
        while i < n {
            let b = buf[i]
            if b < 0x80 {
                if isPreviewStrippedASCII(b) { i &+= 1; continue }
                if isPreviewASCIIWS(b) {
                    if !out.isEmpty { pendingSpace = true }
                    i &+= 1
                    continue
                }
                if pendingSpace {
                    out.append(0x20)
                    pendingSpace = false
                }
                out.append(b)
                i &+= 1
            } else {
                // Determine UTF-8 sequence length
                let seqLen: Int
                if b < 0xE0 { seqLen = 2 }
                else if b < 0xF0 { seqLen = 3 }
                else { seqLen = 4 }
                let endIdx = min(i &+ seqLen, n)
                // Only C2, E1, E2, E3 can start a Unicode whitespace scalar (U+0085, U+00A0, U+1680, U+2000..202F, U+205F, U+3000)
                var isWS = false
                if b == 0xC2 || b == 0xE1 || b == 0xE2 || b == 0xE3 {
                    var cp: UInt32 = 0
                    if seqLen == 2 && endIdx == i &+ 2 {
                        cp = (UInt32(b & 0x1F) << 6) | UInt32(buf[i &+ 1] & 0x3F)
                    } else if seqLen == 3 && endIdx == i &+ 3 {
                        cp = (UInt32(b & 0x0F) << 12) | (UInt32(buf[i &+ 1] & 0x3F) << 6) | UInt32(buf[i &+ 2] & 0x3F)
                    }
                    if let sc = UnicodeScalar(cp), sc.properties.isWhitespace {
                        isWS = true
                    }
                }
                if isWS {
                    if !out.isEmpty { pendingSpace = true }
                } else {
                    if pendingSpace {
                        out.append(0x20)
                        pendingSpace = false
                    }
                    var k = i
                    while k < endIdx {
                        out.append(buf[k])
                        k &+= 1
                    }
                }
                i = endIdx
            }
        }
        return String(decoding: out, as: UTF8.self)
    }
}
func plainPreviewUncached(_ s: String) -> String {
    guard !s.isEmpty else { return "" }
    let (hasFence, hasLink, needsClean) = scanPreviewSpecials(s)
    if !needsClean { return s }
    if !hasFence && !hasLink, let fast = plainPreviewFastNoSpecials(s) {
        return fast
    }
    var outBytes: [UInt8] = []
    outBytes.reserveCapacity(min(s.utf8.count, 512))
    var pendingSpace = false
    let u = s.utf8
    let end = u.endIndex
    var i = u.startIndex
    @inline(__always) func appendCleanedBytes(_ sub: Substring) {
        let su = sub.utf8
        var si = su.startIndex
        let send = su.endIndex
        while si < send {
            let b = su[si]
            if b < 0x80 {
                if isPreviewStrippedASCII(b) { si = su.index(after: si); continue }
                if isPreviewASCIIWS(b) {
                    if !outBytes.isEmpty { pendingSpace = true }
                    si = su.index(after: si)
                    continue
                }
                if pendingSpace { outBytes.append(0x20); pendingSpace = false }
                outBytes.append(b)
                si = su.index(after: si)
            } else {
                let nextSi = su.index(after: si)
                if b == 0xC2 || b == 0xE1 || b == 0xE2 || b == 0xE3 {
                    let chEnd = sub.index(after: si)
                    var isWS = false
                    for sc in sub[si..<chEnd].unicodeScalars where sc.properties.isWhitespace { isWS = true; break }
                    if isWS {
                        if !outBytes.isEmpty { pendingSpace = true }
                    } else {
                        if pendingSpace { outBytes.append(0x20); pendingSpace = false }
                        outBytes.append(contentsOf: sub[si..<chEnd].utf8)
                    }
                    si = chEnd
                } else {
                    if pendingSpace { outBytes.append(0x20); pendingSpace = false }
                    outBytes.append(b)
                    si = nextSi
                }
            }
        }
    }
    while i < end {
        let b = u[i]
        if b < 0x80 {
            if hasFence && b == 0x60 /* ` */ {
                let i1 = u.index(after: i)
                if i1 < end && u[i1] == 0x60 {
                    let i2 = u.index(after: i1)
                    if i2 < end && u[i2] == 0x60 {
                        let searchStart = u.index(after: i2)
                        if let closeRange = s.range(of: "```", range: searchStart..<end) {
                            let tag = L.t("codeTag")
                            appendCleanedBytes(tag[...])
                            i = closeRange.upperBound
                            continue
                        }
                    }
                }
            }
            if hasLink && b == 0x5B /* [ */, let matched = matchPreviewMarkdownLink(in: s, from: i) {
                appendCleanedBytes(matched.label)
                i = matched.nextIndex
                continue
            }
            if isPreviewStrippedASCII(b) { i = u.index(after: i); continue }
            if isPreviewASCIIWS(b) {
                if !outBytes.isEmpty { pendingSpace = true }
                i = u.index(after: i)
                continue
            }
            if pendingSpace { outBytes.append(0x20); pendingSpace = false }
            outBytes.append(b)
            i = u.index(after: i)
        } else {
            if b == 0xC2 || b == 0xE1 || b == 0xE2 || b == 0xE3 {
                let chEnd = s.index(after: i)
                var isWS = false
                for sc in s[i..<chEnd].unicodeScalars where sc.properties.isWhitespace { isWS = true; break }
                if isWS {
                    if !outBytes.isEmpty { pendingSpace = true }
                } else {
                    if pendingSpace { outBytes.append(0x20); pendingSpace = false }
                    outBytes.append(contentsOf: s[i..<chEnd].utf8)
                }
                i = chEnd
            } else {
                if pendingSpace { outBytes.append(0x20); pendingSpace = false }
                outBytes.append(b)
                i = u.index(after: i)
            }
        }
    }
    return String(decoding: outBytes, as: UTF8.self)
}
func fastBoundedAppendInPlace(_ existing: inout String, chunk: String, maxChars: Int) {
    guard !chunk.isEmpty else { return }
    guard maxChars > 0 else { existing = ""; return }
    if existing.utf8.count &+ chunk.utf8.count <= maxChars {
        existing.append(chunk)
        return
    }
    let existingCount = existing.count
    guard existingCount < maxChars else { return }
    let rem = maxChars - existingCount
    if chunk.utf8.count <= rem {
        existing.append(chunk)
        return
    }
    if chunk.count > rem {
        existing.append(contentsOf: chunk.prefix(rem))
    } else {
        existing.append(chunk)
    }
}

func fastBoundedAppend(_ existing: String, chunk: String, maxChars: Int) -> String {
    guard !chunk.isEmpty else { return existing }
    guard maxChars > 0 else { return "" }
    var out = existing
    fastBoundedAppendInPlace(&out, chunk: chunk, maxChars: maxChars)
    return out
}

func fastBoundedSuffixAppendInPlace(_ existing: inout String, chunk: String, maxChars: Int) {
    guard !chunk.isEmpty else { return }
    guard maxChars > 0 else { existing = ""; return }
    let eBytes = existing.utf8.count
    let cBytes = chunk.utf8.count
    if eBytes &+ cBytes <= maxChars {
        existing.append(chunk)
        return
    }
    if cBytes >= maxChars {
        let cCount = chunk.count
        if cCount >= maxChars {
            existing = cCount > maxChars ? String(chunk.suffix(maxChars)) : chunk
            return
        }
    }
    existing.append(chunk)
    let u = existing.utf8
    let total = u.count
    guard total > maxChars else { return }
    let isPureASCIIAndNoCR = u.withContiguousStorageIfAvailable { buf -> Bool in
        guard let base = buf.baseAddress else { return false }
        if memchr(base, 0x0D, buf.count) != nil { return false }
        var i = 0
        let n = buf.count
        while i &+ 8 <= n {
            var w: UInt64 = 0
            memcpy(&w, base.advanced(by: i), 8)
            if (w & 0x8080_8080_8080_8080) != 0 { return false }
            i &+= 8
        }
        while i < n {
            if base[i] >= 0x80 { return false }
            i &+= 1
        }
        return true
    } ?? false
    if isPureASCIIAndNoCR {
        let dropStart = u.index(u.startIndex, offsetBy: total - maxChars)
        existing.removeSubrange(u.startIndex..<dropStart)
        return
    }
    let cutIndex = existing.suffix(maxChars).startIndex
    if cutIndex > existing.startIndex {
        existing.removeSubrange(existing.startIndex..<cutIndex)
    }
}

func fastBoundedSuffixAppend(_ existing: String, chunk: String, maxChars: Int) -> String {
    guard !chunk.isEmpty else { return existing }
    guard maxChars > 0 else { return "" }
    var out = existing
    fastBoundedSuffixAppendInPlace(&out, chunk: chunk, maxChars: maxChars)
    return out
}

func isTextLongerOrEqual(_ lhs: String, than rhs: String) -> Bool {
    if rhs.isEmpty { return true }
    if lhs.isEmpty { return false }
    let lLen = lhs.utf8.count
    let rLen = rhs.utf8.count
    if lLen >= rLen {
        let prefixMatched: Bool? = lhs.utf8.withContiguousStorageIfAvailable { lBuf in
            rhs.utf8.withContiguousStorageIfAvailable { rBuf in
                guard let lBase = lBuf.baseAddress, let rBase = rBuf.baseAddress else { return false }
                guard memcmp(lBase, rBase, rLen) == 0 else { return false }
                if lLen == rLen { return true }
                let nextByte = lBuf[rLen]
                return nextByte < 0x80 && nextByte != 0x0A
            }
        } ?? nil
        if prefixMatched == true { return true }
    }
    return lhs.count >= rhs.count
}

func fastSplitLines(_ s: String) -> [Substring] {
    let utf8 = s.utf8
    let total = utf8.count
    var out: [Substring] = []
    out.reserveCapacity(max(16, total / 48))
    let usedFast: Bool = utf8.withContiguousStorageIfAvailable { buf -> Bool in
        guard let base = buf.baseAddress else {
            out.append(s[...])
            return true
        }
        let startIdx = utf8.startIndex
        var offset = 0
        while offset < total {
            guard let found = memchr(base.advanced(by: offset), 0x0A, total - offset) else {
                break
            }
            let nlOffset = UnsafeRawPointer(found) - UnsafeRawPointer(base)
            let lineStart = utf8.index(startIdx, offsetBy: offset)
            let lineEnd = utf8.index(startIdx, offsetBy: nlOffset)
            out.append(s[lineStart..<lineEnd])
            offset = nlOffset &+ 1
        }
        let tailStart = utf8.index(startIdx, offsetBy: offset)
        out.append(s[tailStart..<utf8.endIndex])
        return true
    } ?? false
    if usedFast { return out }
    let end = utf8.endIndex
    var lineStart = utf8.startIndex
    var idx = lineStart
    while idx < end {
        if utf8[idx] == 0x0A {
            out.append(s[lineStart..<idx])
            idx = utf8.index(after: idx)
            lineStart = idx
        } else {
            idx = utf8.index(after: idx)
        }
    }
    out.append(s[lineStart..<end])
    return out
}

func fastLowercasedPathExtension(_ name: String) -> String {
    let utf8 = name.utf8
    guard !utf8.isEmpty else { return "" }
    var dotIdx: String.Index? = nil
    var idx = utf8.endIndex
    while idx > utf8.startIndex {
        idx = utf8.index(before: idx)
        let b = utf8[idx]
        if b == 0x2F /* / */ { break }
        if b == 0x2E /* . */ {
            // Leading dot (e.g. ".gitignore") or trailing dot ("foo.") has no extension, matching NSString.pathExtension.
            if idx == utf8.startIndex || utf8[utf8.index(before: idx)] == 0x2F { return "" }
            let afterDot = utf8.index(after: idx)
            if afterDot == utf8.endIndex { return "" }
            dotIdx = afterDot
            break
        }
    }
    guard let extStart = dotIdx else { return "" }
    var bytes: [UInt8] = []
    var cur = extStart
    var allASCII = true
    while cur < utf8.endIndex {
        let b = utf8[cur]
        if b >= 0x80 { allASCII = false; break }
        bytes.append(asciiLower(b))
        cur = utf8.index(after: cur)
    }
    if allASCII { return String(decoding: bytes, as: UTF8.self) }
    return String(name[extStart...]).lowercased()
}

enum UnifiedDiffLineKind: Equatable {
    case addition
    case deletion
    case hunk
    case context
}

struct ParsedDiffLine: Identifiable, Equatable {
    let id: Int
    let text: String
    let kind: UnifiedDiffLineKind
}

func parseUnifiedDiffLines(_ patch: String) -> [ParsedDiffLine] {
    guard !patch.isEmpty else { return [] }
    let utf8 = patch.utf8
    let total = utf8.count
    var out: [ParsedDiffLine] = []
    out.reserveCapacity(max(16, total / 48))
    var lineNo = 0
    let usedFast: Bool = utf8.withContiguousStorageIfAvailable { buf -> Bool in
        guard let base = buf.baseAddress else { return false }
        let startIdx = utf8.startIndex
        @inline(__always)
        func emit(_ startOff: Int, _ stopOff: Int) {
            let len = stopOff &- startOff
            if len == 0 {
                out.append(ParsedDiffLine(id: lineNo, text: " ", kind: .context))
                lineNo &+= 1
                return
            }
            let first = base[startOff]
            let kind: UnifiedDiffLineKind
            if first == 0x2B /* + */ {
                let isHeader = len >= 3 && base[startOff &+ 1] == 0x2B && base[startOff &+ 2] == 0x2B
                kind = isHeader ? .context : .addition
            } else if first == 0x2D /* - */ {
                let isHeader = len >= 3 && base[startOff &+ 1] == 0x2D && base[startOff &+ 2] == 0x2D
                kind = isHeader ? .context : .deletion
            } else if first == 0x40 /* @ */ {
                let isHunk = len >= 2 && base[startOff &+ 1] == 0x40
                kind = isHunk ? .hunk : .context
            } else {
                kind = .context
            }
            let sIdx = utf8.index(startIdx, offsetBy: startOff)
            let eIdx = utf8.index(startIdx, offsetBy: stopOff)
            out.append(ParsedDiffLine(id: lineNo, text: String(patch[sIdx..<eIdx]), kind: kind))
            lineNo &+= 1
        }
        var offset = 0
        while offset < total {
            guard let found = memchr(base.advanced(by: offset), 0x0A, total - offset) else {
                break
            }
            let nlOffset = UnsafeRawPointer(found) - UnsafeRawPointer(base)
            emit(offset, nlOffset)
            offset = nlOffset &+ 1
        }
        emit(offset, total)
        return true
    } ?? false
    if usedFast { return out }
    let end = utf8.endIndex
    var lineStart = utf8.startIndex
    var idx = lineStart
    @inline(__always)
    func appendLine(_ start: String.Index, _ stop: String.Index) {
        let slice = patch[start..<stop]
        let u = slice.utf8
        let kind: UnifiedDiffLineKind
        if let first = u.first {
            if first == 0x2B /* + */ {
                let isHeader = u.count >= 3
                    && u[u.index(after: u.startIndex)] == 0x2B
                    && u[u.index(u.startIndex, offsetBy: 2)] == 0x2B
                kind = isHeader ? .context : .addition
            } else if first == 0x2D /* - */ {
                let isHeader = u.count >= 3
                    && u[u.index(after: u.startIndex)] == 0x2D
                    && u[u.index(u.startIndex, offsetBy: 2)] == 0x2D
                kind = isHeader ? .context : .deletion
            } else if first == 0x40 /* @ */ {
                let isHunk = u.count >= 2 && u[u.index(after: u.startIndex)] == 0x40
                kind = isHunk ? .hunk : .context
            } else {
                kind = .context
            }
        } else {
            kind = .context
        }
        out.append(ParsedDiffLine(id: lineNo, text: slice.isEmpty ? " " : String(slice), kind: kind))
        lineNo &+= 1
    }
    while idx < end {
        if utf8[idx] == 0x0A {
            appendLine(lineStart, idx)
            idx = utf8.index(after: idx)
            lineStart = idx
        } else {
            idx = utf8.index(after: idx)
        }
    }
    appendLine(lineStart, end)
    return out
}

private let clockTimeCacheLock = NSLock()
private var clockTimeCacheLang: String = ""
private var clockTimeCacheTZ: String = ""
private var clockTimeCache: [String: String] = [:]
private let clockTimeCacheLimit = 2048

func plainPreview(_ s: String) -> String {
    if s.isEmpty { return "" }
    let cacheKey: PreviewCacheKey? = s.utf8.count <= 12_288 ? PreviewCacheKey(lang: L.lang, text: s) : nil
    if let cacheKey, let cached = plainPreviewCache.object(forKey: cacheKey) { return cached as String }
    let trimmed = plainPreviewUncached(s)
    if let cacheKey { plainPreviewCache.setObject(trimmed as NSString, forKey: cacheKey) }
    return trimmed
}
func formatClockTime(_ iso: String?) -> String {
    guard let iso, !iso.isEmpty else { return "" }
    let lang = L.lang
    let tz = TimeZone.current.identifier
    clockTimeCacheLock.lock()
    if clockTimeCacheLang == lang && clockTimeCacheTZ == tz {
        if let hit = clockTimeCache[iso] {
            clockTimeCacheLock.unlock()
            return hit
        }
    } else {
        clockTimeCacheLang = lang
        clockTimeCacheTZ = tz
        clockTimeCache.removeAll(keepingCapacity: true)
    }
    clockTimeCacheLock.unlock()
    guard let d = parseISO(iso) else { return "" }
    let computed = hhmm(d)
    clockTimeCacheLock.lock()
    if clockTimeCacheLang == lang && clockTimeCacheTZ == tz {
        if clockTimeCache.count >= clockTimeCacheLimit { clockTimeCache.removeAll(keepingCapacity: true) }
        clockTimeCache[iso] = computed
    }
    clockTimeCacheLock.unlock()
    return computed
}
func clearStoreHelperCaches() {
    plainPreviewCache.removeAllObjects()
    isoLock.lock()
    isoParseCache.removeAll(keepingCapacity: false)
    isoLock.unlock()
    byteCountLock.lock()
    byteCountCache.removeAll(keepingCapacity: false)
    byteCountLock.unlock()
    clockTimeCacheLock.lock()
    clockTimeCache.removeAll(keepingCapacity: false)
    clockTimeCacheLock.unlock()
}
@inline(__always)
private func parseToolCountSuffix(_ item: String) -> (nameEnd: String.Index, count: Int)? {
    let utf8 = item.utf8
    guard utf8.count >= 3 else { return nil }
    var idx = utf8.endIndex
    while idx > utf8.startIndex {
        let prev = utf8.index(before: idx)
        if utf8[prev] == 0x97, prev > utf8.startIndex {
            let prev2 = utf8.index(before: prev)
            if utf8[prev2] == 0xC3 {
                // Parse optional ASCII spaces + positive integer after ×
                var p = idx
                let end = utf8.endIndex
                while p < end && (utf8[p] == 0x20 || utf8[p] == 0x09) { p = utf8.index(after: p) }
                var val = 0
                var digits = 0
                while p < end {
                    let b = utf8[p]
                    if b >= 0x30 && b <= 0x39 {
                        val = val &* 10 &+ Int(b &- 0x30)
                        digits &+= 1
                        if digits > 9 { return nil }
                        p = utf8.index(after: p)
                    } else {
                        break
                    }
                }
                while p < end && (utf8[p] == 0x20 || utf8[p] == 0x09) { p = utf8.index(after: p) }
                if digits > 0 && p == end && val > 0 {
                    return (prev2, val)
                }
                return nil
            }
        }
        idx = prev
    }
    return nil
}
func countToolCalls(_ tools: [String]?) -> Int {
    guard let tools, !tools.isEmpty else { return 0 }
    var total = 0
    for item in tools {
        if let parsed = parseToolCountSuffix(item) {
            total &+= parsed.count
        } else {
            total &+= 1
        }
    }
    return total
}
enum ToolSummaryCategory { case read, edit, run, search, other }
private let summaryReadTools: Set<String> = ["read", "read_file", "view_file", "view_file_outline", "view_code_item", "cat", "ls", "list_dir", "list_directory", "read_memory", "recall_session", "recall_memory", "node_file", "read_terminal", "command_status", "get_file", "fetch", "web_fetch", "read_resource"]; private let summaryEditTools: Set<String> = ["edit", "edit_file", "write", "write_file", "write_to_file", "multi_edit", "replace_file_content", "multi_replace_file_content", "notebook_edit", "file_change", "apply_patch", "save_memory", "patch", "create_file", "delete_file"]; private let summaryRunTools: Set<String> = ["run_command", "bash", "shell", "shell_command", "exec", "exec_command", "terminal", "node_exec", "run_in_terminal", "send_command_input", "command"]
private let summarySearchTools: Set<String> = ["grep", "grep_search", "search", "search_web", "web_search", "search_history", "find", "find_by_name", "glob", "ripgrep", "rg", "fd", "list_resources"]
func classifyToolName(_ raw: String) -> ToolSummaryCategory {
    let utf8 = raw.utf8
    guard !utf8.isEmpty else { return .other }
    @inline(__always)
    func isASCIIWS(_ b: UInt8) -> Bool { b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D }
    var start = utf8.startIndex
    var end = utf8.endIndex
    while start < end && isASCIIWS(utf8[start]) { start = utf8.index(after: start) }
    while end > start && isASCIIWS(utf8[utf8.index(before: end)]) { end = utf8.index(before: end) }
    guard start < end else { return .other }

    // Strip trailing "×N" (UTF-8: 0xC3 0x97) if present.
    var scan = end
    while scan > start {
        let prev = utf8.index(before: scan)
        if utf8[prev] == 0x97, prev > start {
            let prev2 = utf8.index(before: prev)
            if utf8[prev2] == 0xC3 {
                end = prev2
                while end > start && isASCIIWS(utf8[utf8.index(before: end)]) { end = utf8.index(before: end) }
                break
            }
        }
        scan = prev
    }
    guard start < end else { return .other }

    // Take slice after last "__", then after last '/', ':', or '.'.
    var segStart = start
    var cur = start
    while cur < end {
        let next = utf8.index(after: cur)
        if utf8[cur] == 0x5F /* _ */, next < end, utf8[next] == 0x5F {
            segStart = utf8.index(after: next)
            cur = segStart
            continue
        }
        cur = next
    }
    var sepStart = segStart
    cur = segStart
    while cur < end {
        let b = utf8[cur]
        if b == 0x2F /* / */ || b == 0x3A /* : */ || b == 0x2E /* . */ {
            sepStart = utf8.index(after: cur)
        }
        cur = utf8.index(after: cur)
    }
    guard sepStart < end else { return .other }

    // Normalize ASCII lower + ('-' | ' ') -> '_' in a single byte buffer.
    var buf: [UInt8] = []
    buf.reserveCapacity(utf8.distance(from: sepStart, to: end))
    var allASCII = true
    cur = sepStart
    while cur < end {
        let b = utf8[cur]
        if b >= 0x80 { allASCII = false; break }
        if b == 0x2D /* - */ || b == 0x20 /* ' ' */ {
            buf.append(0x5F)
        } else {
            buf.append(asciiLower(b))
        }
        cur = utf8.index(after: cur)
    }
    let s: String
    if allASCII {
        s = String(decoding: buf, as: UTF8.self)
    } else {
        s = String(raw[sepStart..<end]).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
            .replacingOccurrences(of: "-", with: "_")
            .replacingOccurrences(of: " ", with: "_")
    }
    if s.isEmpty { return .other }
    if summaryReadTools.contains(s) { return .read }
    if summaryEditTools.contains(s) { return .edit }
    if summaryRunTools.contains(s) { return .run }
    if summarySearchTools.contains(s) { return .search }
    if s.contains("read") || s.contains("view_file") || s.contains("list_dir") { return .read }
    if s.contains("edit") || s.contains("write") || s.contains("patch") { return .edit }
    if s.contains("bash") || s.contains("shell") || s.contains("exec") || s.contains("command") { return .run }
    if s.contains("grep") || s.contains("search") || s.contains("glob") || s.contains("find") { return .search }
    return .other
}
func normalizeToolLabel(_ raw: String) -> String {
    guard !raw.isEmpty else { return "" }
    var needsNormalization = false
    var prevWasSpace = true
    for b in raw.utf8 {
        if b > 0x7F {
            needsNormalization = true
            break
        }
        if b == 0x20 {
            if prevWasSpace { needsNormalization = true; break }
            prevWasSpace = true
        } else if b < 0x20 {
            needsNormalization = true
            break
        } else {
            prevWasSpace = false
        }
    }
    if !needsNormalization && !prevWasSpace {
        return raw
    }
    var out = ""
    out.reserveCapacity(raw.utf8.count)
    var pendingSpace = false
    for sc in raw.unicodeScalars {
        if sc.properties.isWhitespace {
            if !out.isEmpty { pendingSpace = true }
            continue
        }
        if pendingSpace {
            out.append(" ")
            pendingSpace = false
        }
        out.unicodeScalars.append(sc)
    }
    return out
}
private let maxToolChipPathChars = 36
private func isShellCommandToolLabel(_ s: String) -> Bool {
    for sc in s.unicodeScalars {
        switch sc {
        case " ", "\t", "\n", "\r", "|", ";", "&", ">", "<", "$", "'", "\"", "`":
            return true
        default:
            continue
        }
    }
    return false
}
private func extractPrimaryCommand(_ cmd: String) -> String {
    let bytes = Array(cmd.utf8)
    var quote: UInt8 = 0
    var cut = -1
    var i = 0
    while i < bytes.count {
        let b = bytes[i]
        if quote == 39 { // '
            if b == 39 { quote = 0 }
            i += 1
            continue
        }
        if quote == 34 { // "
            if b == 92 && i + 1 < bytes.count { // \
                i += 2
                continue
            }
            if b == 34 { quote = 0 }
            i += 1
            continue
        }
        if b == 39 || b == 34 {
            quote = b
            i += 1
            continue
        }
        if b == 124 || b == 59 || b == 38 { // | ; &
            cut = i
            break
        }
        if b == 62 { // >
            cut = (i > 1 && bytes[i - 1] == 50 && bytes[i - 2] <= 32) ? i - 1 : i
            break
        }
        i += 1
    }
    if cut > 0 {
        let head = fastTrimWhitespace(String(decoding: bytes[0..<cut], as: UTF8.self))
        if !head.isEmpty { return head }
    }
    return cmd
}
func formatToolChipLabel(_ raw: String) -> String {
    let normalized = normalizeToolLabel(raw)
    guard !normalized.isEmpty else { return "" }
    var body = normalized
    var suffix = ""
    if let parsed = parseToolCountSuffix(normalized) {
        body = fastTrimWhitespace(String(normalized[..<parsed.nameEnd]))
        suffix = " \u{00d7}\(parsed.count)"
    }
    var treatedAsFile = false
    if body.count > 5 && body.prefix(5).lowercased() == "file " {
        let stripped = fastTrimWhitespace(String(body.dropFirst(5)))
        let hasExt = stripped.lastIndex(of: ".").map { dot in
            let extLen = stripped.distance(from: stripped.index(after: dot), to: stripped.endIndex)
            return extLen >= 1 && extLen <= 12 && dot != stripped.startIndex
        } ?? false
        if !stripped.isEmpty && (stripped.contains("/") || stripped.contains("\\") || stripped.hasPrefix(".") || stripped.hasPrefix("~") || hasExt) {
            body = stripped
            treatedAsFile = true
        }
    }
    if !treatedAsFile && isShellCommandToolLabel(body) {
        return extractPrimaryCommand(body) + suffix
    }
    if body.contains("/") || body.contains("\\") {
        let parts = body
            .replacingOccurrences(of: "\\", with: "/")
            .split(separator: "/")
            .filter { !$0.isEmpty && $0 != "." && $0 != ".." }
        if let file = parts.last {
            if parts.count >= 2 {
                let parentFile = "\(parts[parts.count - 2])/\(file)"
                body = parentFile.count <= maxToolChipPathChars ? parentFile : String(file)
            } else {
                body = String(file)
            }
        }
    }
    return body + suffix
}
func aggregateToolChips(steps: [LiveTurnStep], fallbackTools: [String]? = nil) -> [String] {
    if !steps.isEmpty {
        var order: [String] = []
        order.reserveCapacity(min(steps.count, 16))
        var counts: [String: Int] = [:]
        counts.reserveCapacity(min(steps.count, 16))
        for step in steps {
            let name = normalizeToolLabel(step.tool ?? "")
            guard !name.isEmpty else { continue }
            if counts[name] == nil { order.append(name) }
            counts[name, default: 0] &+= 1
        }
        return order.map { name in
            let n = counts[name] ?? 1
            return n > 1 ? "\(name) \u{00d7}\(n)" : name
        }
    }
    guard let fallbackTools, !fallbackTools.isEmpty else { return [] }
    var out: [String] = []
    out.reserveCapacity(fallbackTools.count)
    for raw in fallbackTools {
        let name = normalizeToolLabel(raw)
        if !name.isEmpty { out.append(name) }
    }
    return out
}
private func formatToolSummaryCounts(readCount: Int, editCount: Int, runCount: Int, searchCount: Int, otherCount: Int, t: (String, [String: String]) -> String) -> String {
    var parts: [String] = []
    parts.reserveCapacity(5)
    if readCount > 0 { parts.append(readCount == 1 ? t("toolSummaryReadOne", [:]) : t("toolSummaryRead", ["count": "\(readCount)"])) }
    if editCount > 0 { parts.append(editCount == 1 ? t("toolSummaryEditOne", [:]) : t("toolSummaryEdit", ["count": "\(editCount)"])) }
    if runCount > 0 { parts.append(runCount == 1 ? t("toolSummaryRunOne", [:]) : t("toolSummaryRun", ["count": "\(runCount)"])) }
    if searchCount > 0 { parts.append(searchCount == 1 ? t("toolSummarySearchOne", [:]) : t("toolSummarySearch", ["count": "\(searchCount)"])) }
    if otherCount > 0 { parts.append(otherCount == 1 ? t("toolSummaryOtherOne", [:]) : t("toolSummaryOther", ["count": "\(otherCount)"])) }
    guard !parts.isEmpty else { return "" }
    let joined = parts.joined(separator: t("toolSummaryListSep", [:]))
    guard let first = joined.first else { return joined }
    return String(first).uppercased() + joined.dropFirst()
}
func formatToolSummary(steps: [LiveTurnStep], fallbackTools: [String]? = nil, t: (String, [String: String]) -> String) -> String {
    if !steps.isEmpty {
        var counts: [String: Int] = [:]
        counts.reserveCapacity(min(steps.count, 16))
        for step in steps {
            guard let raw = step.tool, !raw.isEmpty else { continue }
            counts[raw, default: 0] &+= 1
        }
        guard !counts.isEmpty else { return "" }
        var readCount = 0; var editCount = 0; var runCount = 0; var searchCount = 0; var otherCount = 0
        for (raw, count) in counts {
            let name = normalizeToolLabel(raw)
            guard !name.isEmpty else { continue }
            switch classifyToolName(name) { case .read: readCount &+= count; case .edit: editCount &+= count; case .run: runCount &+= count; case .search: searchCount &+= count; case .other: otherCount &+= count }
        }
        return formatToolSummaryCounts(readCount: readCount, editCount: editCount, runCount: runCount, searchCount: searchCount, otherCount: otherCount, t: t)
    }
    guard let fallbackTools, !fallbackTools.isEmpty else { return "" }
    return formatToolSummary(fallbackTools, t: t)
}
func formatToolSummary(_ tools: [String]?, t: (String, [String: String]) -> String) -> String {
    guard let tools, !tools.isEmpty else { return "" }; var readCount = 0; var editCount = 0; var runCount = 0; var searchCount = 0; var otherCount = 0
    for item in tools {
        let trimmed = fastTrimWhitespace(item); guard !trimmed.isEmpty else { continue }; let name: String; let count: Int
        if let parsed = parseToolCountSuffix(trimmed) {
            name = fastTrimWhitespace(String(trimmed[..<parsed.nameEnd]))
            count = parsed.count
        } else {
            name = trimmed; count = 1
        }
        guard !name.isEmpty else { continue }
        switch classifyToolName(name) { case .read: readCount += count; case .edit: editCount += count; case .run: runCount += count; case .search: searchCount += count; case .other: otherCount += count }
    }
    return formatToolSummaryCounts(readCount: readCount, editCount: editCount, runCount: runCount, searchCount: searchCount, otherCount: otherCount, t: t)
}
@inline(__always)
func formatFixed1(_ value: Double) -> String {
    let tenths = Int64((value * 10.0).rounded(.toNearestOrEven))
    if tenths < 0 {
        let absT = -tenths
        return "-\(absT / 10).\(absT % 10)"
    }
    return "\(tenths / 10).\(tenths % 10)"
}
@inline(__always)
func formatCostUSD4(_ value: Double) -> String {
    let scaled = Int64((value * 10_000.0).rounded())
    let neg = scaled < 0
    let absS = neg ? -scaled : scaled
    let whole = absS / 10_000
    let frac = absS % 10_000
    let d1 = frac / 1000
    let d2 = (frac / 100) % 10
    let d3 = (frac / 10) % 10
    let d4 = frac % 10
    return neg ? "-$\(whole).\(d1)\(d2)\(d3)\(d4)" : "$\(whole).\(d1)\(d2)\(d3)\(d4)"
}
func fastBotSlug(_ s: String) -> String {
    guard !s.isEmpty else { return "" }
    var out: [UInt8] = []
    out.reserveCapacity(s.utf8.count)
    var inInvalidRun = false
    for b in s.utf8 {
        if (b >= 0x61 && b <= 0x7A) || (b >= 0x30 && b <= 0x39) || b == 0x5F || b == 0x2D {
            inInvalidRun = false
            out.append(b)
        } else if b >= 0x41 && b <= 0x5A {
            inInvalidRun = false
            out.append(b &+ 32)
        } else {
            if !inInvalidRun {
                out.append(0x2D)
                inInvalidRun = true
            }
        }
    }
    var start = 0
    let count = out.count
    while start < count && out[start] == 0x2D { start += 1 }
    var end = count
    while end > start && out[end - 1] == 0x2D { end -= 1 }
    guard start < end else { return "" }
    if start == 0 && end == count {
        return String(decoding: out, as: UTF8.self)
    }
    return String(decoding: out[start..<end], as: UTF8.self)
}
func isValidBotId(_ s: String) -> Bool {
    let utf8 = s.utf8
    guard let first = utf8.first else { return false }
    let firstOK = (first >= 0x61 && first <= 0x7A) || (first >= 0x41 && first <= 0x5A) || (first >= 0x30 && first <= 0x39)
    guard firstOK else { return false }
    for b in utf8.dropFirst() {
        let ok = (b >= 0x61 && b <= 0x7A) || (b >= 0x41 && b <= 0x5A) || (b >= 0x30 && b <= 0x39) || b == 0x5F || b == 0x2D
        if !ok { return false }
    }
    return true
}
func fastStripNewlines(_ s: String) -> String {
    var hasNL = false
    for b in s.utf8 {
        if b == 0x0A || b == 0x0D { hasNL = true; break }
    }
    guard hasNL else { return s }
    var out: [UInt8] = []
    out.reserveCapacity(s.utf8.count)
    for b in s.utf8 where b != 0x0A && b != 0x0D {
        out.append(b)
    }
    return String(decoding: out, as: UTF8.self)
}
func formatDurationMs(_ ms: Double?) -> String { guard let ms, ms > 0 else { return "" }; let sec = ms / 1000.0; if sec < 60 { return "\(formatFixed1(sec))s" }; var mins = Int(sec / 60.0); var rem = Int((sec.truncatingRemainder(dividingBy: 60.0)).rounded()); if rem == 60 { mins += 1; rem = 0 }; return "\(mins)m \(rem)s" }
func formatTokenSpeed(outputTokens: Int?, durationMs: Double?, generationDurationMs: Double? = nil) -> String { let effectiveMs: Double? = (generationDurationMs ?? 0) > 0 ? generationDurationMs : durationMs; guard let out = outputTokens, out > 0, let ms = effectiveMs, ms > 0 else { return "" }; let tps = Double(out) / (ms / 1000.0); guard tps.isFinite, tps >= 0.1 else { return "" }; return tps >= 100.0 ? "\(Int64(tps.rounded()))" : formatFixed1(tps) }
func isSameTurnAssistant(_ candidate: ChatMessage, for agentReply: ChatMessage) -> Bool { guard agentReply.role == "agent_reply", candidate.role == "assistant" else { return false }; guard let turn = agentReply.turn, turn > 0, candidate.turn == turn else { return false }; let sidA = (agentReply.sessionId ?? "").trimmingCharacters(in: .whitespacesAndNewlines); let sidB = (candidate.sessionId ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !sidA.isEmpty || !sidB.isEmpty { return sidA == sidB }; return true }
func hasSameAttemptAssistant(_ msg: ChatMessage, in list: [ChatMessage], beforeIndex: Int? = nil) -> Bool { guard !list.isEmpty else { return false }; let start = min(beforeIndex ?? (list.count - 1), list.count - 1); guard start >= 0 else { return false }; for i in stride(from: start, through: 0, by: -1) { let other = list[i]; if !other.id.isEmpty && other.id == msg.id { continue }; if other.role == "user" || other.role == "system" || other.role == "context_rotation" { break }; if isSameTurnAssistant(other, for: msg) { return true } }; return false }
func isRedundantAgentReply(_ msg: ChatMessage, in list: [ChatMessage], currentLast: ChatMessage? = nil) -> Bool { msg.role == "agent_reply" || msg.role == "internal" }
func pickLastPreviewMessage(from list: [ChatMessage]) -> ChatMessage? { for i in stride(from: list.count - 1, through: 0, by: -1) { let msg = list[i]; if msg.role == "context_rotation" || msg.role == "system" || msg.role == "agent_reply" || msg.role == "internal" { continue }; return msg }; return nil }
func orderMessagesForDisplay(_ messages: [ChatMessage]) -> [ChatMessage] {
    var hasAgentReply = false
    for m in messages where m.role == "agent_reply" {
        hasAgentReply = true
        break
    }
    if !hasAgentReply { return messages }
    var out: [ChatMessage] = []; out.reserveCapacity(messages.count)
    func hasEarlierSameTurn(before beforeIdx: Int, turn: Int, session: String) -> Bool { var i = beforeIdx - 1; while i >= 0 { let m = out[i]; guard m.role == "user" || m.role == "assistant" || m.role == "bot_out" || m.role == "bot_in" else { return false }; let ms = m.sessionId ?? ""; if !session.isEmpty && !ms.isEmpty && ms != session { return false }; let mt = m.turn ?? 0; if mt == turn && (session.isEmpty || ms == session || m.role == "user") { return true }; if m.role == "user" && (mt > turn || mt == 0) { i -= 1; continue }; return false }; return false }
    for m in messages {
        if m.role == "agent_reply" {
            let mTurn = m.turn ?? 0; let mSession = m.sessionId ?? ""; guard mTurn > 0 else { out.append(m); continue }
            var idx = out.count
            while idx > 0 {
                let prev = out[idx - 1]; let prevTurn = prev.turn ?? 0; let prevSession = prev.sessionId ?? ""
                if (prev.role == "assistant" || prev.role == "bot_out" || prev.role == "bot_in"),
                   prevTurn == mTurn,
                   prevSession == mSession { idx -= 1; continue }
                if prev.role == "user", (mSession.isEmpty || prevSession.isEmpty || prevSession == mSession) { if prev.steered == true { break }; if prevTurn > mTurn && (mSession.isEmpty || prevSession == mSession) { idx -= 1; continue }; if (prevTurn == mTurn || prevTurn == 0) && hasEarlierSameTurn(before: idx - 1, turn: mTurn, session: mSession) { idx -= 1; continue } }
                break
            }
            out.insert(m, at: idx)
        } else { out.append(m) }
    }
    return out
}
func shouldDisplayAgentReply(at index: Int, in ordered: [ChatMessage]) -> Bool {
    guard index >= 0 && index < ordered.count else { return false }
    let m = ordered[index]
    guard m.role == "agent_reply" else { return false }
    let hasTools = !(m.tools ?? []).isEmpty
    let hasText = !fastTrimWhitespace(m.body).isEmpty
    guard hasTools || hasText else { return false }
    let mTurn = m.turn ?? 0
    let mSession = m.sessionId ?? ""
    var j = index + 1
    while j < ordered.count {
        let next = ordered[j]
        j += 1
        if next.role == "internal" { continue }
        if next.role == "user" {
            if next.steered == true { return true }
            break
        }
        if next.role == "assistant" {
            let nextTurn = next.turn ?? 0
            let nextSession = next.sessionId ?? ""
            let sameSession = mSession.isEmpty || nextSession.isEmpty || mSession == nextSession
            let sameTurn = mTurn <= 0 || nextTurn <= 0 || mTurn == nextTurn
            if sameSession && sameTurn { return false }
            break
        }
        if next.role == "system" || next.role == "context_rotation" { break }
    }
    return true
}
func findSubBotLiveInsertIndex(count: Int, isUserAt: (Int) -> Bool, isRunContentAt: (Int) -> Bool, isBarrierAt: (Int) -> Bool) -> Int { var idx = count; while idx > 0 && isUserAt(idx - 1) { var hasEarlierInRun = false; var i = idx - 2; while i >= 0 { if isUserAt(i) || isRunContentAt(i) { hasEarlierInRun = true; break }; if isBarrierAt(i) { break }; i -= 1 }; if hasEarlierInRun { idx -= 1 } else { break } }; return idx }
func parseTurnSteerEpoch(_ turnId: String) -> Int {
    guard let range = turnId.range(of: ":s", options: .backwards) else { return 0 }
    let suffix = turnId[range.upperBound...]
    guard !suffix.isEmpty, let epoch = Int(suffix), epoch >= 0 else { return 0 }
    return epoch
}
private func turnIdSessionTurnPrefix(_ turnId: String) -> Substring? {
    guard let first = turnId.firstIndex(of: ":") else { return nil }
    let afterFirst = turnId.index(after: first)
    guard afterFirst < turnId.endIndex,
          let second = turnId[afterFirst...].firstIndex(of: ":") else { return nil }
    return turnId[...second]
}
func isStaleLiveTurnEvent(
    current: LiveTurn,
    incomingTurnId: String,
    incomingSessionId: String?,
    incomingTurn: Int?
) -> Bool {
    let curTurnId = fastTrimWhitespace(current.turnId)
    let inTurnId = fastTrimWhitespace(incomingTurnId)
    if !curTurnId.isEmpty && !inTurnId.isEmpty && curTurnId == inTurnId {
        return false
    }
    let curSession = fastTrimWhitespace(current.sessionId ?? "")
    let inSession = fastTrimWhitespace(incomingSessionId ?? "")
    let sameSession = curSession.isEmpty || inSession.isEmpty || curSession == inSession
    guard sameSession else { return false }
    if let curTurn = current.turn, curTurn > 0,
       let inTurn = incomingTurn, inTurn > 0 {
        if inTurn < curTurn { return true }
        if inTurn == curTurn && !curTurnId.isEmpty && !inTurnId.isEmpty {
            return parseTurnSteerEpoch(inTurnId) < parseTurnSteerEpoch(curTurnId)
        }
        return false
    }
    if !curTurnId.isEmpty && !inTurnId.isEmpty,
       let curPrefix = turnIdSessionTurnPrefix(curTurnId),
       let inPrefix = turnIdSessionTurnPrefix(inTurnId),
       curPrefix == inPrefix {
        return parseTurnSteerEpoch(inTurnId) < parseTurnSteerEpoch(curTurnId)
    }
    return false
}
func isSameLiveTurnIdentity(
    current: LiveTurn,
    incomingTurnId: String,
    incomingSessionId: String?,
    incomingTurn: Int?,
    incomingAfterMessageId: String?,
    currentInHandoff: Bool = false
) -> Bool {
    let curTurnId = fastTrimWhitespace(current.turnId)
    let inTurnId = fastTrimWhitespace(incomingTurnId)
    if currentInHandoff && (curTurnId.isEmpty || inTurnId.isEmpty) {
        return false
    }
    if !curTurnId.isEmpty && !inTurnId.isEmpty && curTurnId != inTurnId {
        return false
    }
    let curSid = fastTrimWhitespace(current.sessionId ?? "")
    let inSid = fastTrimWhitespace(incomingSessionId ?? "")
    if !curSid.isEmpty && !inSid.isEmpty && curSid != inSid {
        return false
    }
    let curTurn = current.turn ?? 0
    let inTurn = incomingTurn ?? 0
    if curTurn > 0 && inTurn > 0 && curTurn != inTurn {
        return false
    }
    let curAfter = fastTrimWhitespace(current.afterMessageId ?? "")
    let inAfter = fastTrimWhitespace(incomingAfterMessageId ?? "")
    if !curAfter.isEmpty && !inAfter.isEmpty && curAfter != inAfter {
        return false
    }
    return true
}
func liveTurnHasOutput(_ live: LiveTurn?) -> Bool {
    guard let live else { return false }
    if !fastTrimWhitespace(live.text ?? "").isEmpty { return true }
    if !fastTrimWhitespace(live.interimText ?? "").isEmpty { return true }
    if (live.toolCount ?? 0) > 0 { return true }
    if !(live.tools ?? []).isEmpty { return true }
    if !(live.steps ?? []).isEmpty { return true }
    if !(live.segments ?? []).isEmpty { return true }
    return false
}
enum UserMessageDeliveryStatus: String, Equatable, Hashable, Sendable {
    case delivered
    case processing
    case replied
}
enum UserMessageStatusGroupKey: String, Equatable, Hashable, Sendable {
    case sending
    case queued
    case queuedFront
    case delivered
    case processing
    case replied
}
struct UserStatusVisibilityItem: Equatable, Sendable {
    let isUser: Bool
    let alwaysShow: Bool
    let statusKey: UserMessageStatusGroupKey?
    let hasSeparatorBefore: Bool
    let hidden: Bool

    init(
        isUser: Bool,
        alwaysShow: Bool = false,
        statusKey: UserMessageStatusGroupKey? = nil,
        hasSeparatorBefore: Bool = false,
        hidden: Bool = false
    ) {
        self.isUser = isUser
        self.alwaysShow = alwaysShow
        self.statusKey = statusKey
        self.hasSeparatorBefore = hasSeparatorBefore
        self.hidden = hidden
    }
}
func resolveUserMessageStatusGroupKey(
    sendStatus: MessageSendStatus?,
    appliedMode: String?,
    durableStatus: UserMessageDeliveryStatus?
) -> UserMessageStatusGroupKey? {
    switch sendStatus {
    case .failed:
        return nil
    case .sending:
        return .sending
    case .acceptedQueued:
        return appliedMode == "queued_front" ? .queuedFront : .queued
    case .acceptedDurablePending:
        return .delivered
    case nil:
        switch durableStatus ?? .delivered {
        case .delivered: return .delivered
        case .processing: return .processing
        case .replied: return .replied
        }
    }
}
func computeVisibleUserStatusFlags(
    count: Int,
    describeAt: (Int) -> UserStatusVisibilityItem
) -> [Bool] {
    guard count > 0 else { return [] }
    var visible = Array(repeating: false, count: count)
    var nextVisibleKey: UserMessageStatusGroupKey? = nil
    for i in stride(from: count - 1, through: 0, by: -1) {
        let item = describeAt(i)
        if item.hidden {
            if item.hasSeparatorBefore {
                nextVisibleKey = nil
            }
            continue
        }
        if !item.isUser {
            nextVisibleKey = nil
            continue
        }
        if item.alwaysShow {
            visible[i] = true
            nextVisibleKey = nil
            continue
        }
        let curKey = item.statusKey
        visible[i] = curKey == nil || nextVisibleKey != curKey
        nextVisibleKey = item.hasSeparatorBefore ? nil : curKey
    }
    return visible
}
func computeUserMessageStatuses(
    messages: [ChatMessage],
    botBusy: Bool = false,
    botCompacting: Bool = false,
    liveTurn: LiveTurn? = nil
) -> [String: UserMessageDeliveryStatus] {
    guard !messages.isEmpty else { return [:] }
    var statuses: [String: UserMessageDeliveryStatus] = [:]
    statuses.reserveCapacity(messages.count / 2 + 1)
    let liveHasOutput = liveTurnHasOutput(liveTurn)
    let isBotActive = botBusy || botCompacting || liveTurn != nil || liveHasOutput
    let liveSession: String = {
        guard let raw = liveTurn?.sessionId, !raw.isEmpty else { return "" }
        return fastTrimWhitespace(raw)
    }()
    let liveTurnNum = liveTurn?.turn ?? 0
    var seenReplySessions: Set<String> = []
    var seenReplyAnySession = false
    var claimedActiveUnreplied = false
    for idx in stride(from: messages.count - 1, through: 0, by: -1) {
        let m = messages[idx]
        if m.role == "assistant" || m.role == "agent_reply" || m.role == "card" || m.role == "stage" {
            if !seenReplyAnySession {
                if let rawSid = m.sessionId, !rawSid.isEmpty {
                    let sid = fastTrimWhitespace(rawSid)
                    if !sid.isEmpty { seenReplySessions.insert(sid) } else { seenReplyAnySession = true }
                } else {
                    seenReplyAnySession = true
                }
            }
            continue
        }
        guard m.role == "user", !m.id.isEmpty, m.sendStatus == nil else { continue }
        let sid: String = {
            if let rawSid = m.sessionId, !rawSid.isEmpty { return fastTrimWhitespace(rawSid) }
            return ""
        }()
        let hasLaterReply = seenReplyAnySession || (sid.isEmpty ? !seenReplySessions.isEmpty : seenReplySessions.contains(sid))
        if hasLaterReply {
            statuses[m.id] = .replied
            continue
        }
        let hasBotRead = !(m.botReadAt ?? "").isEmpty && !fastTrimWhitespace(m.botReadAt ?? "").isEmpty
        if hasBotRead {
            statuses[m.id] = isBotActive ? .processing : .delivered
            continue
        }
        if isBotActive && m.steered != true {
            let sessionMatches = liveSession.isEmpty || sid.isEmpty || liveSession == sid
            let mTurn = m.turn ?? 0
            let turnMatches = liveTurnNum <= 0 || mTurn <= 0 || mTurn == liveTurnNum
            if liveTurnNum > 0 && mTurn > 0 {
                if sessionMatches && turnMatches {
                    statuses[m.id] = .processing
                    claimedActiveUnreplied = true
                    continue
                }
            } else if sessionMatches && !claimedActiveUnreplied {
                statuses[m.id] = .processing
                claimedActiveUnreplied = true
                continue
            }
        }
        statuses[m.id] = .delivered
    }
    return statuses
}
func computeReadUserMessageIds(messages: [ChatMessage], liveTurn: LiveTurn?) -> Set<String> {
    let statuses = computeUserMessageStatuses(
        messages: messages,
        botBusy: liveTurnHasOutput(liveTurn),
        botCompacting: false,
        liveTurn: liveTurn
    )
    var readIds: Set<String> = []
    readIds.reserveCapacity(statuses.count)
    for (id, status) in statuses where status == .replied || (liveTurnHasOutput(liveTurn) && status == .processing) {
        readIds.insert(id)
    }
    return readIds
}
let liveTurnHandoffProbeDelaysMs: [Int] = [1200, 2500, 5000, 10000, 15000]

func isTurnFinalAssistantMessage(_ m: ChatMessage) -> Bool {
    guard m.role == "assistant" else { return false }
    return (m.durationMs ?? 0) > 0
        || (m.generationDurationMs ?? 0) > 0
        || (m.costUsd ?? 0) > 0
        || (m.contextTokens ?? 0) > 0
        || (m.outputTokens ?? 0) > 0
        || !(m.tools ?? []).isEmpty
}

func parseTurnIdentityFromTurnId(_ turnId: String?) -> (sessionId: String, turn: Int)? {
    guard let raw = turnId.map(fastTrimWhitespace), !raw.isEmpty else { return nil }
    guard let first = raw.firstIndex(of: ":"), first > raw.startIndex else { return nil }
    let afterFirst = raw.index(after: first)
    guard afterFirst < raw.endIndex,
          let second = raw[afterFirst...].firstIndex(of: ":"),
          second > afterFirst else { return nil }
    let sid = String(raw[..<first])
    guard let turnNum = Int(raw[afterFirst..<second]), turnNum > 0 else { return nil }
    return (sid, turnNum)
}

func hasTerminalAssistantReplyForTurn(
    messages: [ChatMessage],
    turn: Int?,
    sessionId: String?,
    afterMessageId: String? = nil,
    turnId: String? = nil
) -> Bool {
    guard !messages.isEmpty else { return false }
    var targetTurn = turn ?? 0
    var targetSid = fastTrimWhitespace(sessionId ?? "")
    if (targetSid.isEmpty || targetTurn <= 0), let parsed = parseTurnIdentityFromTurnId(turnId) {
        if targetSid.isEmpty { targetSid = parsed.sessionId }
        if targetTurn <= 0 { targetTurn = parsed.turn }
    }
    let afterId = fastTrimWhitespace(afterMessageId ?? "")
    guard targetTurn > 0 || !afterId.isEmpty else { return false }
    let incomingSteerEpoch = parseTurnSteerEpoch(turnId ?? "")
    var anchorIdx = -1
    var unnumberedCandidateIdx = -1
    var steeredTurnCandidateIdx = -1
    for idx in stride(from: messages.count - 1, through: 0, by: -1) {
        let m = messages[idx]
        if !afterId.isEmpty && m.id == afterId {
            anchorIdx = idx
            break
        }
        if m.role == "context_rotation" { break }
        let mSid = fastTrimWhitespace(m.sessionId ?? "")
        let sameOrUnscopedSession = targetSid.isEmpty || mSid.isEmpty || mSid == targetSid
        let mTurn = m.turn ?? 0
        if targetTurn > 0 && mTurn > 0 && mTurn < targetTurn && sameOrUnscopedSession {
            break
        }
        if afterId.isEmpty && incomingSteerEpoch > 0 && m.role == "user" && m.steered == true && sameOrUnscopedSession && (targetTurn <= 0 || mTurn <= 0 || mTurn == targetTurn) {
            break
        }
        if isTurnFinalAssistantMessage(m) && sameOrUnscopedSession {
            if targetTurn > 0 && mTurn > 0 {
                if mTurn == targetTurn {
                    if incomingSteerEpoch > 0 && !afterId.isEmpty {
                        if steeredTurnCandidateIdx < 0 { steeredTurnCandidateIdx = idx }
                    } else {
                        return true
                    }
                }
            } else if !afterId.isEmpty && unnumberedCandidateIdx < 0 {
                unnumberedCandidateIdx = idx
            }
        }
    }
    if steeredTurnCandidateIdx >= 0 {
        return anchorIdx >= 0 && steeredTurnCandidateIdx > anchorIdx
    }
    if unnumberedCandidateIdx >= 0 {
        return anchorIdx >= 0 && unnumberedCandidateIdx > anchorIdx
    }
    return false
}

struct UTF16OffsetMergeResult: Equatable {
    var text: String
    var nextOffset: Int?
    var appended: String
}

/// Drops the first `skipUTF16` UTF-16 code units from `chunk`, snapping safely to a
/// `UnicodeScalar` boundary if an offset ever lands inside a surrogate pair.
func utf16Suffix(of chunk: String, droppingUTF16Prefix skipUTF16: Int) -> String {
    guard skipUTF16 > 0 else { return chunk }
    let utf16 = chunk.utf16
    let total = utf16.count
    guard skipUTF16 < total else { return "" }
    let cutIdx = utf16.index(utf16.startIndex, offsetBy: skipUTF16)
    if let scalarIdx = cutIdx.samePosition(in: chunk.unicodeScalars) {
        return String(chunk[scalarIdx...])
    }
    if let nextIdx = utf16.index(cutIdx, offsetBy: 1, limitedBy: utf16.endIndex),
       let scalarIdx = nextIdx.samePosition(in: chunk.unicodeScalars) {
        return String(chunk[scalarIdx...])
    }
    return ""
}

/// Idempotently merges a streaming `chunk` into `existing` using UTF-16 code-unit offsets.
/// Backward compatible with older servers that omit `chunkOffset` (`nil`).
func mergeStreamChunkByUTF16Offset(
    existing: String,
    currentOffset: Int?,
    chunk: String,
    chunkOffset: Int?,
    maxChars: Int
) -> UTF16OffsetMergeResult {
    guard !chunk.isEmpty else {
        return UTF16OffsetMergeResult(text: existing, nextOffset: currentOffset, appended: "")
    }
    let chunkUTF16Len = chunk.utf16.count
    guard let offset = chunkOffset, offset >= 0 else {
        var out = existing
        fastBoundedSuffixAppendInPlace(&out, chunk: chunk, maxChars: maxChars)
        let nextOff = currentOffset.map { $0 + chunkUTF16Len }
        return UTF16OffsetMergeResult(text: out, nextOffset: nextOff, appended: chunk)
    }
    let curEnd = max(currentOffset ?? 0, existing.utf16.count)
    let chunkEnd = offset + chunkUTF16Len
    if chunkEnd <= curEnd {
        return UTF16OffsetMergeResult(text: existing, nextOffset: curEnd, appended: "")
    }
    let toAppend: String
    if offset <= curEnd {
        toAppend = utf16Suffix(of: chunk, droppingUTF16Prefix: curEnd - offset)
    } else {
        toAppend = chunk
    }
    guard !toAppend.isEmpty else {
        return UTF16OffsetMergeResult(text: existing, nextOffset: max(curEnd, chunkEnd), appended: "")
    }
    var out = existing
    fastBoundedSuffixAppendInPlace(&out, chunk: toAppend, maxChars: maxChars)
    return UTF16OffsetMergeResult(text: out, nextOffset: max(curEnd, chunkEnd), appended: toAppend)
}

func hasDurableReplyForLiveTurn(messages: [ChatMessage], liveTurn: LiveTurn?) -> Bool {
    guard !messages.isEmpty, let lt = liveTurn else { return false }
    let afterId = fastTrimWhitespace(lt.afterMessageId ?? "")
    let ltTurn = lt.turn ?? 0
    let ltSid = fastTrimWhitespace(lt.sessionId ?? "")
    for idx in stride(from: messages.count - 1, through: 0, by: -1) {
        let m = messages[idx]
        if !afterId.isEmpty && m.id == afterId { return false }
        if m.role == "context_rotation" { return false }
        let mSid = fastTrimWhitespace(m.sessionId ?? "")
        let sameOrUnscopedSession = ltSid.isEmpty || mSid.isEmpty || mSid == ltSid
        let mTurn = m.turn ?? 0
        if ltTurn > 0 && mTurn > 0 && mTurn < ltTurn && sameOrUnscopedSession {
            return false
        }
        if (m.role == "assistant" || m.role == "agent_reply") &&
            (ltTurn <= 0 || mTurn <= 0 || mTurn == ltTurn) &&
            sameOrUnscopedSession {
            return true
        }
    }
    return false
}

func durableAssistantIdForLiveTurn(messages: [ChatMessage], liveTurn: LiveTurn?) -> String? {
    guard !messages.isEmpty, let lt = liveTurn else { return nil }
    let afterId = fastTrimWhitespace(lt.afterMessageId ?? "")
    let ltTurn = lt.turn ?? 0
    let ltSid = fastTrimWhitespace(lt.sessionId ?? "")
    for idx in stride(from: messages.count - 1, through: 0, by: -1) {
        let m = messages[idx]
        if !afterId.isEmpty && m.id == afterId { return nil }
        if m.role == "context_rotation" { return nil }
        let mSid = fastTrimWhitespace(m.sessionId ?? "")
        let sameOrUnscopedSession = ltSid.isEmpty || mSid.isEmpty || mSid == ltSid
        let mTurn = m.turn ?? 0
        if ltTurn > 0 && mTurn > 0 && mTurn < ltTurn && sameOrUnscopedSession {
            return nil
        }
        if m.role == "assistant" &&
            !m.id.isEmpty &&
            (ltTurn <= 0 || mTurn <= 0 || mTurn == ltTurn) &&
            sameOrUnscopedSession {
            return m.id
        }
    }
    return nil
}

enum LiveProseFoldState {
    static let keyPrefix = "live-prose:"

    static func turnScope(botId: String, turnId: String) -> String {
        let trimmed = fastTrimWhitespace(turnId)
        return trimmed.isEmpty ? "bot:\(botId)" : trimmed
    }

    static func expandKey(botId: String, turnId: String, seq: Int) -> String {
        "\(keyPrefix)\(turnScope(botId: botId, turnId: turnId)):\(max(0, seq))"
    }

    static func turnPrefix(botId: String, turnId: String) -> String {
        "\(keyPrefix)\(turnScope(botId: botId, turnId: turnId)):"
    }

    static func trailingProseSeq(for live: LiveTurn) -> Int? {
        let items = buildLiveTimeline(for: live)
        for item in items.reversed() {
            if case let .prose(_, seq, _, _, _) = item {
                return seq
            }
        }
        return nil
    }

    static func migrateTurnKeys(
        botId: String,
        fromTurnId: String,
        toTurnId: String,
        expandedBubbleIds: inout Set<String>
    ) {
        let oldPrefix = turnPrefix(botId: botId, turnId: fromTurnId)
        let newPrefix = turnPrefix(botId: botId, turnId: toTurnId)
        guard oldPrefix != newPrefix, !expandedBubbleIds.isEmpty else { return }
        var migrated: [String] = []
        for key in expandedBubbleIds where key.hasPrefix(oldPrefix) {
            migrated.append(key)
        }
        guard !migrated.isEmpty else { return }
        for oldKey in migrated {
            expandedBubbleIds.remove(oldKey)
            let suffix = oldKey.dropFirst(oldPrefix.count)
            expandedBubbleIds.insert(newPrefix + suffix)
        }
    }

    @discardableResult
    static func finishLiveTurn(
        botId: String,
        liveTurn: LiveTurn,
        settledAssistantId: String?,
        expandedBubbleIds: inout Set<String>
    ) -> Bool {
        let prefix = turnPrefix(botId: botId, turnId: liveTurn.turnId)
        let trailingKey = trailingProseSeq(for: liveTurn).map {
            expandKey(botId: botId, turnId: liveTurn.turnId, seq: $0)
        }
        let wasTrailingExpanded = trailingKey.map { expandedBubbleIds.contains($0) } ?? false
        if !expandedBubbleIds.isEmpty {
            var toRemove: [String] = []
            for key in expandedBubbleIds where key.hasPrefix(prefix) {
                toRemove.append(key)
            }
            for key in toRemove {
                expandedBubbleIds.remove(key)
            }
        }
        if wasTrailingExpanded,
           let assistantId = settledAssistantId,
           !assistantId.isEmpty {
            expandedBubbleIds.insert(assistantId)
            return true
        }
        return false
    }
}

@MainActor
func runLiveTurnHandoff(
    delaysMs: [Int] = liveTurnHandoffProbeDelaysMs,
    sleep: @escaping @MainActor (Int) async throws -> Void = { ms in
        if ms > 0 { try await Task.sleep(for: .milliseconds(ms)) }
    },
    isStillHolding: @escaping @MainActor () -> Bool,
    hasDurableReply: @escaping @MainActor () -> Bool,
    refreshMessages: @escaping @MainActor () async -> Void,
    clearLiveTurn: @escaping @MainActor () -> Void
) async {
    for delayMs in delaysMs {
        do {
            try await sleep(delayMs)
        } catch {
            return
        }
        guard !Task.isCancelled else { return }
        guard isStillHolding() else { return }
        if hasDurableReply() {
            clearLiveTurn()
            return
        }
        await refreshMessages()
        guard !Task.isCancelled else { return }
        guard isStillHolding() else { return }
        if hasDurableReply() {
            clearLiveTurn()
            return
        }
    }
    guard !Task.isCancelled else { return }
    if isStillHolding() {
        clearLiveTurn()
    }
}
func findLiveTurnInsertIndex(count: Int, messageAt: (Int) -> ChatMessage?, collabMessageAt: ((Int) -> ChatMessage?)? = nil, live: LiveTurn?, isBusy: Bool, queuedCount: Int, isCompacting: Bool, deterministicAnchor: Bool = false) -> Int {
    guard !isCompacting else { return count }; let queued = max(0, queuedCount)
    let targetAfterId = fastTrimWhitespace(live?.afterMessageId ?? "")
    var afterBoundaryIdx = -1
    if !targetAfterId.isEmpty && count > 0 {
        for i in stride(from: count - 1, through: 0, by: -1) {
            if let m = messageAt(i), m.id == targetAfterId {
                afterBoundaryIdx = i
                break
            }
            if let cm = collabMessageAt?(i), cm.id == targetAfterId {
                afterBoundaryIdx = i
                break
            }
        }
    }
    if deterministicAnchor && !targetAfterId.isEmpty {
        // New protocol (chat.live_turn_anchor): anchor directly after afterMessageId when present,
        // or fall back safely to the tail if afterMessageId slid out of the 200-message window.
        return afterBoundaryIdx >= 0 ? (afterBoundaryIdx + 1) : count
    }
    if let live, (live.turn ?? 0) > 0 || afterBoundaryIdx >= 0 {
        let liveTurnNum = live.turn ?? 0; let hasTurn = liveTurnNum > 0
        let targetSession = live.sessionId ?? ""; func matchesSession(_ m: ChatMessage) -> Bool { targetSession.isEmpty || (m.sessionId ?? "") == targetSession }; func matchesSessionOrEmpty(_ m: ChatMessage) -> Bool { targetSession.isEmpty || (m.sessionId ?? "").isEmpty || (m.sessionId ?? "") == targetSession }
        func hasEarlierCurrentTurnEntry(before beforeIdx: Int) -> Bool { var i = beforeIdx - 1; while i >= 0 { if afterBoundaryIdx >= 0 && i <= afterBoundaryIdx { return true }; if let pm = messageAt(i) { guard pm.role == "user" || pm.role == "assistant" || pm.role == "stage" || pm.role == "card" else { return false }; guard matchesSessionOrEmpty(pm) else { return false }; if !hasTurn { return pm.role == "user" }; let pmTurn = pm.turn ?? 0; if pmTurn == liveTurnNum { return true }; if pm.role == "user" && (pmTurn > liveTurnNum || pmTurn == 0) { i -= 1; continue }; return false }; if let collabFirst = collabMessageAt?(i) { return hasTurn && matchesSession(collabFirst) && (collabFirst.turn ?? 0) == liveTurnNum }; return false }; return false }
        let startedMs: Int64? = {
            if let sa = live.startedAt, sa > 0 { return sa }
            if let d = live.startedDate { return Int64(d.timeIntervalSince1970 * 1000.0) }
            return nil
        }()
        var remainingQueued = queued
        func isAtOrBeforeLiveStart(_ m: ChatMessage) -> Bool {
            if afterBoundaryIdx >= 0 || deterministicAnchor { return false }
            guard let startedMs, let msgMs = fastEpochMs(m.createdAt) else { return false }
            return msgMs <= startedMs
        }
        var idx = count
        while idx > 0 {
            if afterBoundaryIdx >= 0 && idx - 1 <= afterBoundaryIdx { break }
            if let collabFirst = collabMessageAt?(idx - 1) { if hasTurn && matchesSession(collabFirst) && (collabFirst.turn ?? 0) == liveTurnNum && !isAtOrBeforeLiveStart(collabFirst) { idx -= 1; continue }; break }
            guard let m = messageAt(idx - 1) else { break }; let mTurn = m.turn ?? 0
            if (m.role == "assistant" || m.role == "stage" || m.role == "card"),
               hasTurn,
               mTurn == liveTurnNum,
               matchesSession(m),
               !isAtOrBeforeLiveStart(m) { idx -= 1; continue }
            if m.role == "user" { if m.steered == true { break }; if hasTurn && mTurn > liveTurnNum && matchesSession(m) { idx -= 1; if remainingQueued > 0 { remainingQueued -= 1 }; continue }; if (!hasTurn || mTurn == 0 || mTurn == liveTurnNum) && matchesSessionOrEmpty(m) { let afterLiveStart: Bool = { guard !deterministicAnchor, let startedMs, let msgMs = fastEpochMs(m.createdAt) else { return false }; return (msgMs - startedMs) > 100 }(); let queuedByCount = remainingQueued > 0 && hasEarlierCurrentTurnEntry(before: idx - 1); if queuedByCount || afterLiveStart { idx -= 1; if remainingQueued > 0 { remainingQueued -= 1 }; continue } } }
            break
        }
        return idx
    }
    if isBusy && queued > 0 { var trailingUsers = 0; var scan = count; while scan > 0 { guard let m = messageAt(scan - 1), m.role == "user" else { break }; trailingUsers += 1; scan -= 1 }; if trailingUsers > 1 { return count - min(queued, trailingUsers - 1) } }
    return count
}
func upsertBotTaskOrdered(_ existing: [BotTask], _ task: BotTask) -> [BotTask] {
    func taskCreatedMs(_ iso: String?) -> Int64 {
        guard let iso, !iso.isEmpty else { return Int64.min }
        if let ms = parseFastRFC3339EpochMs(iso) { return ms }
        if let d = parseISO(iso) { return Int64(d.timeIntervalSince1970 * 1000.0) }
        return Int64.min
    }
    func comesBefore(_ lhs: BotTask, _ rhs: BotTask) -> Bool {
        let lMs = taskCreatedMs(lhs.createdAt)
        let rMs = taskCreatedMs(rhs.createdAt)
        if lMs != rMs { return lMs > rMs }
        return lhs.id > rhs.id
    }
    var list = existing
    if let idx = list.firstIndex(where: { $0.id == task.id }) {
        let sameTs = taskCreatedMs(list[idx].createdAt) == taskCreatedMs(task.createdAt)
        if sameTs {
            list[idx] = task
            return list
        }
        list.remove(at: idx)
    }
    var insertAt = list.count
    for i in list.indices {
        if comesBefore(task, list[i]) {
            insertAt = i
            break
        }
    }
    list.insert(task, at: insertAt)
    return list
}
func visibleUserQueuedItems(_ items: [QueuedItem]) -> [QueuedItem] {
    items.filter(\.isUserItem)
}
func effectiveUserQueuedCount(items: [QueuedItem], rawQueuedCount: Int) -> Int {
    items.isEmpty ? max(0, rawQueuedCount) : visibleUserQueuedItems(items).count
}
func filterUnpersistedQueuedItems(_ queuedItems: [QueuedItem], durableMessages: [ChatMessage]) -> [QueuedItem] {
    guard !queuedItems.isEmpty, !durableMessages.isEmpty else { return queuedItems }
    var durableClientIds = Set<String>()
    durableClientIds.reserveCapacity(durableMessages.count)
    for m in durableMessages where !m.isLocalOutboxPlaceholder && !isSyntheticLocalMessage(m) {
        if let raw = m.clientMsgId, !raw.isEmpty {
            let cid = fastTrimWhitespace(raw)
            if !cid.isEmpty { durableClientIds.insert(cid) }
        }
    }
    guard !durableClientIds.isEmpty else { return queuedItems }
    return queuedItems.filter { q in
        guard let raw = q.clientMsgId, !raw.isEmpty else { return true }
        let cid = fastTrimWhitespace(raw)
        return cid.isEmpty || !durableClientIds.contains(cid)
    }
}
func filterUnpersistedTaskQueuedItems(_ queuedItems: [QueuedItem], events: [BotTaskEvent]) -> [QueuedItem] {
    guard !queuedItems.isEmpty, !events.isEmpty else { return queuedItems }
    var eventClientIds = Set<String>()
    for ev in events {
        if let cid = MessageOutboxLogic.extractTaskEventClientMsgId(ev) {
            eventClientIds.insert(cid)
        }
    }
    guard !eventClientIds.isEmpty else { return queuedItems }
    return queuedItems.filter { q in
        guard let raw = q.clientMsgId, !raw.isEmpty else { return true }
        let cid = fastTrimWhitespace(raw)
        return cid.isEmpty || !eventClientIds.contains(cid)
    }
}
func findTimelineOverlayInsertIndex(count: Int, entryDateAt: (Int) -> Date?, overlayCreatedAt: String?) -> Int {
    guard count > 0, let overlayDate = parseISO(overlayCreatedAt) else { return count }
    var sawAnyDate = false
    for idx in stride(from: count - 1, through: 0, by: -1) {
        guard let entryDate = entryDateAt(idx) else { continue }
        sawAnyDate = true
        if entryDate <= overlayDate { return idx + 1 }
    }
    return sawAnyDate ? 0 : count
}
enum TimelineAnchoredOverlay: Identifiable {
    case task(BotTask)
    case approval(PendingApproval)
    case question(PendingQuestion)
    case secret(PendingSecretRequest)
    var id: String {
        switch self {
        case let .task(tk): return "live-task-\(tk.id)"
        case let .approval(apr): return "approval-\(apr.id)"
        case let .question(q): return "question-\(q.id)"
        case let .secret(sec): return "secret-\(sec.id)"
        }
    }
    var createdAt: String? {
        switch self {
        case let .task(tk): return tk.createdAt
        case let .approval(apr): return apr.createdAt
        case let .question(q): return q.createdAt
        case let .secret(sec): return sec.createdAt
        }
    }
    var isBlockingPrompt: Bool {
        switch self {
        case .task: return false
        case .approval, .question, .secret: return true
        }
    }
}
struct SubBotTaskCardState: Equatable {
    let id: String
    let botId: String
    let alias: String?
    let title: String?
    let status: String
    let harness: String?
    let error: String?
    let durationMs: Double?
    let isActive: Bool
    let createdAt: String?
    let startedAt: String?
    let rippleId: String?
    let lastProgressAt: String?
    let currentAction: String?
    let stalledAt: String?
    let recoveryState: String?
    let recoverySummary: String?
    let pendingSummary: Bool
    let isWaitingOnDeps: Bool
    let hasDependencies: Bool
    let permissionClamp: PermissionClampInfo?
    let statusReason: LocalizedNotice?

    init(task: BotTask) {
        self.id = task.id
        self.botId = task.botId
        self.alias = task.alias
        self.title = task.title
        self.status = task.status
        self.harness = task.harness
        self.error = task.error
        self.durationMs = task.durationMs
        self.isActive = task.isActive
        self.createdAt = task.createdAt
        self.startedAt = task.startedAt
        self.rippleId = task.rippleId
        self.lastProgressAt = task.lastProgressAt
        self.currentAction = task.currentAction
        self.stalledAt = task.stalledAt
        self.recoveryState = task.recoveryState
        self.recoverySummary = task.recoverySummary
        self.pendingSummary = task.pendingSummary == true
        self.isWaitingOnDeps = task.isWaitingOnDeps
        self.hasDependencies = !(task.dependsOn ?? []).isEmpty
        self.permissionClamp = task.permissionClamp
        self.statusReason = task.statusReason
    }

    var isStalled: Bool {
        status == "running" && !(stalledAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    var isPendingSummary: Bool {
        status == "completed" && pendingSummary
    }

    var displayTitle: String {
        let t = (title ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !t.isEmpty { return t }
        return id
    }
}
struct TimelineOverlayPlan {
    let byRowIndex: [Int: [TimelineAnchoredOverlay]]
    let trailing: [TimelineAnchoredOverlay]
}
func groupTimelineOverlays(
    count: Int,
    entryDateAt: (Int) -> Date?,
    startIdx: Int,
    tasks: [BotTask],
    approvals: [PendingApproval],
    questions: [PendingQuestion],
    secrets: [PendingSecretRequest]
) -> TimelineOverlayPlan {
    if tasks.isEmpty && approvals.isEmpty && questions.isEmpty && secrets.isEmpty {
        return TimelineOverlayPlan(byRowIndex: [:], trailing: [])
    }
    let clampedStart = max(0, min(startIdx, count))
    var cachedDates = [Date?](repeating: nil, count: count)
    var computedDates = [Bool](repeating: false, count: count)
    func resolvedEntryDate(_ idx: Int) -> Date? {
        if !computedDates[idx] {
            computedDates[idx] = true
            cachedDates[idx] = entryDateAt(idx)
        }
        return cachedDates[idx]
    }
    var candidates: [(item: TimelineAnchoredOverlay, date: Date?)] = []
    candidates.reserveCapacity(tasks.count + approvals.count + questions.count + secrets.count)
    for tk in tasks { candidates.append((.task(tk), parseISO(tk.createdAt))) }
    for apr in approvals { candidates.append((.approval(apr), parseISO(apr.createdAt))) }
    for q in questions { candidates.append((.question(q), parseISO(q.createdAt))) }
    for sec in secrets { candidates.append((.secret(sec), parseISO(sec.createdAt))) }
    var byRow: [Int: [(item: TimelineAnchoredOverlay, date: Date?)]] = [:]
    var trailing: [(item: TimelineAnchoredOverlay, date: Date?)] = []
    for entry in candidates {
        var slot: Int
        if count <= 0 || entry.date == nil {
            slot = count
        } else {
            let overlayDate = entry.date!
            var sawAnyDate = false
            slot = count
            for idx in stride(from: count - 1, through: 0, by: -1) {
                guard let entryDate = resolvedEntryDate(idx) else { continue }
                sawAnyDate = true
                if entryDate <= overlayDate {
                    slot = idx + 1
                    break
                }
                slot = 0
            }
            if !sawAnyDate { slot = count }
        }
        if slot < clampedStart {
            if entry.item.isBlockingPrompt {
                slot = clampedStart
            } else {
                continue
            }
        }
        if slot >= count {
            trailing.append(entry)
        } else {
            byRow[slot, default: []].append(entry)
        }
    }
    let sortOverlays: ((item: TimelineAnchoredOverlay, date: Date?), (item: TimelineAnchoredOverlay, date: Date?)) -> Bool = { lhs, rhs in
        switch (lhs.date, rhs.date) {
        case let (l?, r?) where l != r: return l < r
        case (_?, nil): return true
        case (nil, _?): return false
        default: return lhs.item.id < rhs.item.id
        }
    }
    var byRowOut: [Int: [TimelineAnchoredOverlay]] = [:]
    byRowOut.reserveCapacity(byRow.count)
    for (key, var arr) in byRow {
        if arr.count > 1 { arr.sort(by: sortOverlays) }
        byRowOut[key] = arr.map(\.item)
    }
    if trailing.count > 1 { trailing.sort(by: sortOverlays) }
    return TimelineOverlayPlan(byRowIndex: byRowOut, trailing: trailing.map(\.item))
}
enum LiveTimelineItem: Equatable, Identifiable {
    case thought(id: String, seq: Int, text: String, isStreaming: Bool, createdAt: Int64?)
    case prose(id: String, seq: Int, text: String, isStreaming: Bool, createdAt: Int64?)
    case toolBurst(id: String, chips: [String], stepCount: Int, latestTool: String, isActive: Bool)
    var id: String {
        switch self {
        case let .thought(id, _, _, _, _): return id
        case let .prose(id, _, _, _, _): return id
        case let .toolBurst(id, _, _, _, _): return id
        }
    }
}
private enum RawLiveTimelineEntry {
    case segment(seg: LiveTurnSegment, isStreaming: Bool, isTailFallback: Bool)
    case step(LiveTurnStep)
    var order: Int64 {
        switch self {
        case let .segment(seg, _, _): return seg.order ?? 0
        case let .step(step): return step.order ?? 0
        }
    }
    var createdAt: Int64 {
        switch self {
        case let .segment(seg, _, _): return seg.createdAt ?? 0
        case let .step(step): return step.createdAt ?? 0
        }
    }
    var seq: Int {
        switch self {
        case let .segment(seg, _, _): return seg.seq
        case let .step(step): return step.seq
        }
    }
    var isTailFallback: Bool {
        if case let .segment(_, _, tail) = self { return tail }
        return false
    }
    var kindPriority: Int {
        switch self {
        case .segment: return 0
        case .step: return 1
        }
    }
}
private func isThoughtKind(_ raw: String) -> Bool {
    let u = raw.utf8
    var start = u.startIndex
    var end = u.endIndex
    while start < end {
        let b = u[start]
        if b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D { start = u.index(after: start) } else { break }
    }
    while end > start {
        let prev = u.index(before: end)
        let b = u[prev]
        if b == 0x20 || b == 0x09 || b == 0x0A || b == 0x0D { end = prev } else { break }
    }
    guard u.distance(from: start, to: end) == 7 else { return false }
    let target: (UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8) = (116, 104, 111, 117, 103, 104, 116) // "thought"
    var i = start
    @inline(__always) func eqLower(_ expected: UInt8) -> Bool {
        var b = u[i]
        if b >= 65 && b <= 90 { b &+= 32 }
        i = u.index(after: i)
        return b == expected
    }
    return eqLower(target.0) && eqLower(target.1) && eqLower(target.2) && eqLower(target.3) && eqLower(target.4) && eqLower(target.5) && eqLower(target.6)
}
func mergeLiveTurnSteps(existing: [LiveTurnStep], incoming: [LiveTurnStep], maxSteps: Int = 200) -> [LiveTurnStep] {
    guard !incoming.isEmpty else {
        if existing.count > maxSteps {
            var trimmed = existing
            trimmed.removeFirst(trimmed.count - maxSteps)
            return trimmed
        }
        return existing
    }
    var steps = existing
    if incoming.count == 1 {
        var s = incoming[0]
        if steps.isEmpty {
            if s.seq <= 0 { s.seq = 1 }
            steps.append(s)
            return steps
        }
        var isMonotonic = true
        var maxSeq = steps[0].seq
        for i in 1..<steps.count {
            let cur = steps[i].seq
            if cur < steps[i - 1].seq { isMonotonic = false }
            if cur > maxSeq { maxSeq = cur }
        }
        if isMonotonic {
            if s.seq <= 0 {
                s.seq = maxSeq + 1
                steps.append(s)
                if steps.count > maxSteps { steps.removeFirst(steps.count - maxSteps) }
                return steps
            }
            if let last = steps.last {
                if s.seq > last.seq {
                    steps.append(s)
                    if steps.count > maxSteps { steps.removeFirst(steps.count - maxSteps) }
                    return steps
                } else if s.seq == last.seq {
                    if (last.order ?? 0) <= 0, let inOrder = s.order, inOrder > 0 { steps[steps.count - 1].order = inOrder }
                    if steps.count > maxSteps { steps.removeFirst(steps.count - maxSteps) }
                    return steps
                }
            }
        }
    }
    var maxSeq = steps.last?.seq ?? 0
    var indexBySeq: [Int: Int] = [:]
    indexBySeq.reserveCapacity(steps.count + incoming.count)
    for (idx, st) in steps.enumerated() {
        indexBySeq[st.seq] = idx
        if st.seq > maxSeq { maxSeq = st.seq }
    }
    var needsSort = false
    for rawStep in incoming {
        var s = rawStep
        if s.seq <= 0 { maxSeq += 1; s.seq = maxSeq }
        if let existingIdx = indexBySeq[s.seq] {
            if (steps[existingIdx].order ?? 0) <= 0, let inOrder = s.order, inOrder > 0 { steps[existingIdx].order = inOrder }
        } else {
            if let lastSeq = steps.last?.seq, s.seq < lastSeq { needsSort = true }
            indexBySeq[s.seq] = steps.count
            steps.append(s)
            if s.seq > maxSeq { maxSeq = s.seq }
        }
    }
    if needsSort {
        steps.sort { $0.seq < $1.seq }
    }
    if steps.count > maxSteps { steps.removeFirst(steps.count - maxSteps) }
    return steps
}
func mergeLiveTurnSegments(existing: [LiveTurnSegment], incoming: [LiveTurnSegment], maxSegments: Int = 40) -> [LiveTurnSegment] {
    guard !incoming.isEmpty else {
        if existing.count > maxSegments {
            var trimmed = existing
            trimmed.removeFirst(trimmed.count - maxSegments)
            return trimmed
        }
        return existing
    }
    var out = existing
    if incoming.count == 1 {
        var seg = incoming[0]
        guard !fastTrimWhitespace(seg.text).isEmpty else {
            if out.count > maxSegments { out.removeFirst(out.count - maxSegments) }
            return out
        }
        if let last = out.last {
            if seg.seq > last.seq {
                out.append(seg)
                if out.count > maxSegments { out.removeFirst(out.count - maxSegments) }
                return out
            } else if seg.seq == last.seq {
                if (seg.order ?? 0) <= 0, let existingOrder = last.order, existingOrder > 0 { seg.order = existingOrder }
                out[out.count - 1] = seg
                if out.count > maxSegments { out.removeFirst(out.count - maxSegments) }
                return out
            }
        } else {
            out.append(seg)
            return out
        }
    }
    var bySeqIdx: [Int: Int] = [:]
    bySeqIdx.reserveCapacity(out.count + incoming.count)
    for (i, seg) in out.enumerated() { bySeqIdx[seg.seq] = i }
    var needsSort = false
    for var seg in incoming where !fastTrimWhitespace(seg.text).isEmpty {
        if let idx = bySeqIdx[seg.seq] {
            if (seg.order ?? 0) <= 0, let existingOrder = out[idx].order, existingOrder > 0 { seg.order = existingOrder }
            out[idx] = seg
        } else {
            if let lastSeq = out.last?.seq, seg.seq < lastSeq { needsSort = true }
            bySeqIdx[seg.seq] = out.count
            out.append(seg)
        }
    }
    if needsSort { out.sort { $0.seq < $1.seq } }
    if out.count > maxSegments { out.removeFirst(out.count - maxSegments) }
    return out
}
private let noReplyUpperBytes: (UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8, UInt8) = (
    0x4E, 0x4F, 0x5F, 0x52, 0x45, 0x50, 0x4C, 0x59 // "NO_REPLY"
)
@inline(__always)
private func isNoReplyTrimByte(_ b: UInt8) -> Bool {
    switch b {
    case 0x20, 0x09, 0x0D, 0x0A, 0x60, 0x2A, 0x5F, 0x22, 0x27, 0x2E, 0x21: // " \t\r\n`*_\"'.!"
        return true
    default:
        return false
    }
}
@inline(__always)
private func noReplyTrimmedRange(_ utf8: String.UTF8View) -> (String.Index, String.Index) {
    var start = utf8.startIndex
    var end = utf8.endIndex
    while start < end {
        let b = utf8[start]
        if isNoReplyTrimByte(b) {
            start = utf8.index(after: start)
        } else if b == 0xE3 {
            let i1 = utf8.index(after: start)
            if i1 < end, utf8[i1] == 0x80 {
                let i2 = utf8.index(after: i1)
                if i2 < end, utf8[i2] == 0x82 { // U+3002 "。"
                    start = utf8.index(after: i2)
                    continue
                }
            }
            break
        } else {
            break
        }
    }
    while end > start {
        let prev = utf8.index(before: end)
        let b = utf8[prev]
        if isNoReplyTrimByte(b) {
            end = prev
        } else if b == 0x82, prev > start {
            let prev2 = utf8.index(before: prev)
            if utf8[prev2] == 0x80, prev2 > start {
                let prev3 = utf8.index(before: prev2)
                if utf8[prev3] == 0xE3 { // U+3002 "。"
                    end = prev3
                    continue
                }
            }
            break
        } else {
            break
        }
    }
    return (start, end)
}
@inline(__always)
private func noReplyTargetByte(_ index: Int) -> UInt8 {
    switch index {
    case 0: return noReplyUpperBytes.0
    case 1: return noReplyUpperBytes.1
    case 2: return noReplyUpperBytes.2
    case 3: return noReplyUpperBytes.3
    case 4: return noReplyUpperBytes.4
    case 5: return noReplyUpperBytes.5
    case 6: return noReplyUpperBytes.6
    default: return noReplyUpperBytes.7
    }
}
func isNoReplyMarker(_ text: String) -> Bool {
    let utf8 = text.utf8
    let (start, end) = noReplyTrimmedRange(utf8)
    guard utf8.distance(from: start, to: end) == 8 else { return false }
    var idx = start
    for i in 0..<8 {
        var b = utf8[idx]
        if b >= 0x61 && b <= 0x7A { b &-= 0x20 }
        if b != noReplyTargetByte(i) { return false }
        idx = utf8.index(after: idx)
    }
    return true
}
func isNoReplyMarkerOrPrefix(_ text: String) -> Bool {
    let utf8 = text.utf8
    let (start, end) = noReplyTrimmedRange(utf8)
    let len = utf8.distance(from: start, to: end)
    if len == 0 { return true }
    guard len <= 8 else { return false }
    var idx = start
    for i in 0..<len {
        var b = utf8[idx]
        if b >= 0x61 && b <= 0x7A { b &-= 0x20 }
        if b != noReplyTargetByte(i) { return false }
        idx = utf8.index(after: idx)
    }
    return true
}
func buildLiveTimeline(for live: LiveTurn, preSortedSteps: [LiveTurnStep]? = nil) -> [LiveTimelineItem] {
    let archivedSegments = live.sortedSegments
    let steps = preSortedSteps ?? live.sortedSteps
    var raw: [RawLiveTimelineEntry] = []
    raw.reserveCapacity(archivedSegments.count + steps.count + 1)
    var archivedSeqs: Set<Int>? = archivedSegments.isEmpty ? nil : Set<Int>(minimumCapacity: archivedSegments.count)
    var lastArchivedKind: String? = nil
    var lastArchivedText: String? = nil
    for seg in archivedSegments {
        let trimmed = fastTrimWhitespace(seg.text)
        guard !trimmed.isEmpty else { continue }
        let normKind = isThoughtKind(seg.kind) ? "thought" : "prose"
        if normKind == "prose" && isNoReplyMarker(trimmed) { continue }
        archivedSeqs?.insert(seg.seq)
        let cleanSeg = (seg.kind == normKind && trimmed.utf8.count == seg.text.utf8.count)
            ? seg
            : LiveTurnSegment(seq: seg.seq, kind: normKind, text: trimmed, createdAt: seg.createdAt, order: seg.order)
        raw.append(.segment(seg: cleanSeg, isStreaming: false, isTailFallback: false))
        lastArchivedKind = normKind
        lastArchivedText = trimmed
    }
    for step in steps {
        let rawTool = step.tool ?? ""
        let toolName = normalizeToolLabel(rawTool)
        guard !toolName.isEmpty else { continue }
        let cleanStep = (toolName == rawTool)
            ? step
            : LiveTurnStep(seq: step.seq, kind: step.kind, tool: toolName, createdAt: step.createdAt, order: step.order)
        raw.append(.step(cleanStep))
    }
    let trimmedInterim = fastTrimWhitespace(live.interimText ?? "")
    let fallbackText = trimmedInterim.isEmpty && archivedSegments.isEmpty ? fastTrimWhitespace(live.text ?? "") : ""
    let activeText = trimmedInterim.isEmpty ? fallbackText : trimmedInterim
    var hasActiveStreaming = false
    if !activeText.isEmpty {
        let activeKind = isThoughtKind(live.interimKind ?? "") ? "thought" : "prose"
        if activeKind == "prose" && isNoReplyMarker(activeText) {
            // Suppress silent NO_REPLY sentinel on live streaming turns (defense-in-depth).
        } else {
            let activeSeq = live.segmentSeq ?? ((archivedSegments.last?.seq ?? 0) + 1)
            let dupBySeq = (live.segmentSeq ?? 0) > 0 && (archivedSeqs?.contains(activeSeq) == true)
            let dupByLast: Bool = {
                guard let lastKind = lastArchivedKind, let lastText = lastArchivedText else { return false }
                return lastKind == activeKind && lastText == activeText
            }()
            if !dupBySeq && !dupByLast {
                let activeOrder = (live.interimOrder ?? 0) > 0 ? live.interimOrder : nil
                let seg = LiveTurnSegment(seq: activeSeq, kind: activeKind, text: activeText, createdAt: live.startedAt, order: activeOrder)
                raw.append(.segment(seg: seg, isStreaming: true, isTailFallback: activeOrder == nil))
                hasActiveStreaming = true
            }
        }
    }
    @inline(__always) func comesBefore(_ a: RawLiveTimelineEntry, _ b: RawLiveTimelineEntry) -> Bool {
        if a.isTailFallback != b.isTailFallback { return !a.isTailFallback }
        if a.order > 0 && b.order > 0 && a.order != b.order { return a.order < b.order }
        if a.createdAt > 0 && b.createdAt > 0 && a.createdAt != b.createdAt { return a.createdAt < b.createdAt }
        if a.seq != b.seq { return a.seq < b.seq }
        return a.kindPriority < b.kindPriority
    }
    if raw.count > 1 {
        var needsSort = false
        for i in 1..<raw.count {
            if comesBefore(raw[i], raw[i - 1]) {
                needsSort = true
                break
            }
        }
        if needsSort {
            raw.sort(by: comesBefore)
        }
    }
    var items: [LiveTimelineItem] = []
    items.reserveCapacity(archivedSegments.count + 4)
    var pendingTools: [LiveTurnStep] = []
    var toolOrder: [String] = []
    var toolCounts: [String: Int] = [:]
    func flushTools(isTail: Bool) {
        guard !pendingTools.isEmpty else { return }
        // Steps in pendingTools already have non-empty normalized tool labels.
        toolOrder.removeAll(keepingCapacity: true)
        toolCounts.removeAll(keepingCapacity: true)
        if toolOrder.capacity < min(pendingTools.count, 16) {
            toolOrder.reserveCapacity(min(pendingTools.count, 16))
            toolCounts.reserveCapacity(min(pendingTools.count, 16))
        }
        for step in pendingTools {
            let name = step.tool ?? ""
            guard !name.isEmpty else { continue }
            if toolCounts[name] == nil { toolOrder.append(name) }
            toolCounts[name, default: 0] &+= 1
        }
        guard !toolOrder.isEmpty else { pendingTools.removeAll(keepingCapacity: true); return }
        let chips = toolOrder.map { name -> String in
            let n = toolCounts[name] ?? 1
            return n > 1 ? "\(name) \u{00d7}\(n)" : name
        }
        let firstSeq = pendingTools.first?.seq ?? items.count
        let latestTool = pendingTools.last?.tool ?? ""
        items.append(.toolBurst(id: "tools-\(firstSeq)", chips: chips, stepCount: pendingTools.count, latestTool: latestTool, isActive: isTail && !hasActiveStreaming))
        pendingTools.removeAll(keepingCapacity: true)
    }
    for entry in raw {
        switch entry {
        case let .step(step):
            pendingTools.append(step)
        case let .segment(seg, isStreaming, _):
            flushTools(isTail: false)
            let segId = seg.seq > 0 ? "seg-\(seg.seq)-\(seg.kind)" : "seg-interim-\(seg.kind)"
            if seg.kind == "thought" {
                items.append(.thought(id: segId, seq: seg.seq, text: seg.text, isStreaming: isStreaming, createdAt: seg.createdAt))
            } else {
                items.append(.prose(id: segId, seq: seg.seq, text: seg.text, isStreaming: isStreaming, createdAt: seg.createdAt))
            }
        }
    }
    flushTools(isTail: true)
    if steps.isEmpty, let fallbackTools = live.tools, !fallbackTools.isEmpty {
        let chips = aggregateToolChips(steps: [], fallbackTools: fallbackTools)
        if !chips.isEmpty {
            let burst = LiveTimelineItem.toolBurst(id: "tools-fallback", chips: chips, stepCount: countToolCalls(fallbackTools), latestTool: normalizeToolLabel(live.lastTool ?? ""), isActive: !hasActiveStreaming)
            if hasActiveStreaming, !items.isEmpty {
                items.insert(burst, at: items.count - 1)
            } else {
                items.append(burst)
            }
        }
    }
    return items
}
func filterLiveTimelineItems(_ items: [LiveTimelineItem], showThinking: Bool) -> [LiveTimelineItem] {
    guard !showThinking else { return items }
    return items.filter { item in
        if case .thought = item { return false }
        return true
    }
}
func visibleLiveTimelineItems(from items: [LiveTimelineItem], expanded: Bool, showThinking: Bool = true) -> [LiveTimelineItem] {
    let scoped = filterLiveTimelineItems(items, showThinking: showThinking)
    guard !expanded, scoped.count > 1 else { return scoped }
    let lastIdx = scoped.count - 1
    var pairedThoughtIdx = -1
    if case .toolBurst = scoped[lastIdx] {
        var i = lastIdx - 1
        while i >= 0 {
            if case .thought = scoped[i] {
                pairedThoughtIdx = i
                break
            }
            if case .prose = scoped[i] {
                break
            }
            i -= 1
        }
    }
    var visible: [LiveTimelineItem] = []
    visible.reserveCapacity(scoped.count)
    for (idx, item) in scoped.enumerated() {
        switch item {
        case .prose:
            visible.append(item)
        case .thought, .toolBurst:
            if idx == lastIdx || idx == pairedThoughtIdx {
                visible.append(item)
            }
        }
    }
    return visible
}

/// Adaptive character drip pacer for Scheme C (pebble-rise) live prose bubbles.
/// Keeps streaming cadence steady at ~54 chars/s, accelerates smoothly when backlog
/// builds up (>28 / >96 chars), and snaps immediately when streaming ends or Reduce Motion is enabled.
enum StreamDripPacer {
    static let defaultCharsPerSec: Double = 54

    struct Step: Equatable {
        let count: Int
        let nextCarry: Double
    }

    struct AdvanceResult: Equatable {
        let displayed: String
        let nextCarry: Double
        let done: Bool
    }

    static func computeStep(
        backlog: Int,
        dtMs: Double,
        carry: Double = 0,
        baseCharsPerSec: Double = defaultCharsPerSec
    ) -> Step {
        guard backlog > 0 else { return Step(count: 0, nextCarry: 0) }
        let clampedDt = min(50, max(1, dtMs.isFinite ? dtMs : 16.67))
        let safeBase = max(10, baseCharsPerSec.isFinite ? baseCharsPerSec : defaultCharsPerSec)
        let rate: Double
        if backlog > 96 {
            rate = max(safeBase * 2.4, Double(backlog) * 15)
        } else if backlog > 28 {
            rate = max(safeBase * 1.5, 90)
        } else {
            rate = safeBase
        }
        let total = max(0, carry) + (rate * clampedDt) / 1000.0
        let count = min(backlog, Int(floor(total)))
        let nextCarry = count >= backlog ? 0 : (total - Double(count))
        return Step(count: count, nextCarry: nextCarry)
    }

    static func advance(
        displayed: String,
        target: String,
        dtMs: Double,
        carry: Double,
        isActive: Bool,
        reduceMotion: Bool,
        baseCharsPerSec: Double = defaultCharsPerSec
    ) -> AdvanceResult {
        if !isActive || reduceMotion {
            return AdvanceResult(displayed: target, nextCarry: 0, done: true)
        }
        let displayedCount = displayed.count
        let targetCount = target.count
        if targetCount <= displayedCount || !target.hasPrefix(displayed) {
            return AdvanceResult(displayed: target, nextCarry: 0, done: true)
        }
        let backlog = targetCount - displayedCount
        let step = computeStep(backlog: backlog, dtMs: dtMs, carry: carry, baseCharsPerSec: baseCharsPerSec)
        if step.count <= 0 {
            return AdvanceResult(displayed: displayed, nextCarry: step.nextCarry, done: false)
        }
        let nextCount = min(targetCount, displayedCount + step.count)
        let nextDisplayed = String(target.prefix(nextCount))
        let done = nextCount >= targetCount
        return AdvanceResult(displayed: nextDisplayed, nextCarry: done ? 0 : step.nextCarry, done: done)
    }

    struct CursorState {
        var target: String = ""
        var index: String.Index
        var charOffset: Int = 0
        var displayedUtf8Count: Int = 0
        var targetUtf8Count: Int = 0
        var targetCharCount: Int = 0
        var targetFirstByte: UInt8 = 0
        var targetLastByte: UInt8 = 0
        var targetMidByte: UInt8 = 0
        var didReset: Bool = false

        init(target: String = "") {
            self.target = target
            self.index = target.startIndex
            let utf8 = target.utf8
            let count = utf8.count
            self.targetUtf8Count = count
            self.targetCharCount = target.count
            if count > 0 {
                self.targetFirstByte = utf8[utf8.startIndex]
                self.targetLastByte = utf8[utf8.index(utf8.startIndex, offsetBy: count - 1)]
                self.targetMidByte = utf8[utf8.index(utf8.startIndex, offsetBy: count >> 1)]
            }
        }
    }

    /// O(step) streaming advancement avoiding per-frame O(N) String.count / hasPrefix / prefix scans.
    static func advanceCursor(
        state: inout CursorState,
        target: String,
        dtMs: Double,
        carry: Double,
        isActive: Bool,
        reduceMotion: Bool,
        baseCharsPerSec: Double = defaultCharsPerSec
    ) -> AdvanceResult {
        if !isActive || reduceMotion {
            state = CursorState(target: target)
            state.index = target.endIndex
            state.charOffset = state.targetCharCount
            state.displayedUtf8Count = state.targetUtf8Count
            state.didReset = true
            return AdvanceResult(displayed: target, nextCarry: 0, done: true)
        }
        let targetUtf8View = target.utf8
        let targetUtf8 = targetUtf8View.count
        let prevUtf8 = state.targetUtf8Count
        let prevTargetChanged: Bool
        if targetUtf8 != prevUtf8 {
            prevTargetChanged = true
        } else if targetUtf8 == 0 {
            prevTargetChanged = false
        } else if targetUtf8View[targetUtf8View.startIndex] != state.targetFirstByte
            || targetUtf8View[targetUtf8View.index(targetUtf8View.startIndex, offsetBy: targetUtf8 - 1)] != state.targetLastByte
            || targetUtf8View[targetUtf8View.index(targetUtf8View.startIndex, offsetBy: targetUtf8 >> 1)] != state.targetMidByte {
            prevTargetChanged = true
        } else {
            prevTargetChanged = (target != state.target)
        }
        if prevTargetChanged {
            let isMonotonicAppend: Bool
            if prevUtf8 == 0 {
                isMonotonicAppend = true
            } else if targetUtf8 > prevUtf8 {
                let firstMatches = targetUtf8View[targetUtf8View.startIndex] == state.targetFirstByte
                let prevLastMatches = targetUtf8View[targetUtf8View.index(targetUtf8View.startIndex, offsetBy: prevUtf8 - 1)] == state.targetLastByte
                if !firstMatches || !prevLastMatches {
                    isMonotonicAppend = false
                } else if targetUtf8View[targetUtf8View.index(targetUtf8View.startIndex, offsetBy: prevUtf8 >> 1)] != state.targetMidByte {
                    isMonotonicAppend = false
                } else if prevUtf8 <= 128 {
                    isMonotonicAppend = target.hasPrefix(state.target)
                } else {
                    isMonotonicAppend = true
                }
            } else {
                isMonotonicAppend = false
            }
            if isMonotonicAppend {
                let tailStart = targetUtf8View.index(targetUtf8View.startIndex, offsetBy: prevUtf8)
                let addedChars = target[tailStart...].count
                let newTargetCharCount = state.targetCharCount + addedChars
                let prevDisplayedUtf8 = min(state.displayedUtf8Count, targetUtf8)
                state.target = target
                state.targetUtf8Count = targetUtf8
                state.targetCharCount = newTargetCharCount
                if targetUtf8 > 0 {
                    state.targetFirstByte = targetUtf8View[targetUtf8View.startIndex]
                    state.targetLastByte = targetUtf8View[targetUtf8View.index(targetUtf8View.startIndex, offsetBy: targetUtf8 - 1)]
                    state.targetMidByte = targetUtf8View[targetUtf8View.index(targetUtf8View.startIndex, offsetBy: targetUtf8 >> 1)]
                }
                state.didReset = false
                state.index = targetUtf8View.index(targetUtf8View.startIndex, offsetBy: prevDisplayedUtf8)
            } else {
                state = CursorState(target: target)
                state.index = target.endIndex
                state.charOffset = state.targetCharCount
                state.displayedUtf8Count = state.targetUtf8Count
                state.didReset = true
                return AdvanceResult(displayed: target, nextCarry: 0, done: true)
            }
        } else {
            state.didReset = false
        }
        let backlog = state.targetCharCount - state.charOffset
        if backlog <= 0 {
            return AdvanceResult(displayed: target, nextCarry: 0, done: true)
        }
        let step = computeStep(backlog: backlog, dtMs: dtMs, carry: carry, baseCharsPerSec: baseCharsPerSec)
        if step.count <= 0 {
            return AdvanceResult(displayed: String(state.target[..<state.index]), nextCarry: step.nextCarry, done: false)
        }
        let nextIndex = state.target.index(state.index, offsetBy: step.count, limitedBy: state.target.endIndex) ?? state.target.endIndex
        state.index = nextIndex
        state.charOffset = min(state.targetCharCount, state.charOffset + step.count)
        state.displayedUtf8Count = state.target.utf8.distance(from: state.target.utf8.startIndex, to: nextIndex)
        let done = state.charOffset >= state.targetCharCount || nextIndex == state.target.endIndex
        return AdvanceResult(
            displayed: done ? state.target : String(state.target[..<nextIndex]),
            nextCarry: done ? 0 : step.nextCarry,
            done: done
        )
    }
}
/// Maintains an ascending-by-seq array with O(1) in-order append and O(log N) binary-search upsert/insert (no O(N log N) re-sort).
/// Returns true if the array was mutated.
@discardableResult
func upsertSortedBySeq<T, S: Comparable>(_ list: inout [T], item: T, seq: (T) -> S, replaceExisting: Bool) -> Bool {
    let target = seq(item)
    if let last = list.last {
        let lastSeq = seq(last)
        if target > lastSeq {
            list.append(item)
            return true
        }
        if target == lastSeq {
            if replaceExisting {
                list[list.count - 1] = item
                return true
            }
            return false
        }
    } else {
        list.append(item)
        return true
    }
    var lo = 0
    var hi = list.count
    while lo < hi {
        let mid = lo &+ ((hi &- lo) >> 1)
        if seq(list[mid]) < target {
            lo = mid &+ 1
        } else {
            hi = mid
        }
    }
    if lo < list.count && seq(list[lo]) == target {
        if replaceExisting {
            list[lo] = item
            return true
        }
        return false
    }
    list.insert(item, at: lo)
    return true
}

struct RippleMembersSnapshot {
    let members: [BotTask]
    let workers: [BotTask]
    let reviews: [BotTask]
    let blockedMembers: [BotTask]
    let landableMembers: [BotTask]
    let completedWorkersCount: Int
    let runningReviewsCount: Int
    let runningAnyCount: Int

    static func isReviewerRole(_ role: String?) -> Bool {
        let r = (role ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return r == "reviewer" || r == "verifier"
    }

    static func canLandMember(_ m: BotTask) -> Bool {
        m.isolation == "worktree"
            && !(m.worktreePath ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
            && (m.status == "completed" || m.status == "waiting" || m.status == "paused_quota" || m.status == "paused_offline")
    }

    static func isWaitingOnDeps(_ m: BotTask) -> Bool {
        guard m.status == "queued" else { return false }
        if let deps = m.waitingOnDeps, !deps.isEmpty { return true }
        return (m.currentAction ?? "").trimmingCharacters(in: .whitespacesAndNewlines) == "waiting_deps"
    }

    static func waitingDepsSummary(_ m: BotTask, baseLabel: String) -> String {
        let deps = (m.waitingOnDeps ?? []).map { raw -> String in
            var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            while s.hasPrefix("@") { s.removeFirst() }
            return s
        }.filter { !$0.isEmpty }
        return deps.isEmpty ? baseLabel : "\(baseLabel): " + deps.map { "@\($0)" }.joined(separator: ", ")
    }

    static func repoBadge(member: BotTask, ripple: Ripple?) -> String {
        let trimPath: (String?) -> String = { raw in
            var s = (raw ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            while s.hasSuffix("/") || s.hasSuffix("\\") { s.removeLast() }
            return s
        }
        let baseName: (String) -> String = { path in
            guard !path.isEmpty else { return "" }
            return path.split(whereSeparator: { $0 == "/" || $0 == "\\" }).last.map(String.init) ?? path
        }
        let mProj = (member.projectId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let rProj = (ripple?.projectId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let mWorkdir = trimPath(member.workdir)
        let rWorkdir = trimPath(ripple?.workdir ?? ripple?.repoRoot)
        let mTarget = (member.targetBranch ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let rTarget = (ripple?.targetBranch ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        let diffProj = !mProj.isEmpty && mProj != rProj
        let diffWorkdir = !mWorkdir.isEmpty && mWorkdir != rWorkdir
        let diffTarget = !mTarget.isEmpty && mTarget != rTarget
        let repoLabel = diffProj ? mProj : (diffWorkdir ? baseName(mWorkdir) : "")
        if !repoLabel.isEmpty && diffTarget { return "\(repoLabel) · \(mTarget)" }
        if !repoLabel.isEmpty { return repoLabel }
        if diffTarget { return mTarget }
        return ""
    }

    private static func isRunningStatus(_ status: String) -> Bool {
        status == "running"
    }

    private static func isBlockedStatus(_ status: String) -> Bool {
        status == "waiting_approval" || status == "waiting_question" || status == "waiting_secret" || status == "waiting_takeover" || status == "paused_quota" || status == "paused_offline"
    }

    static func build(tasks: [BotTask], fallbackMembers: [BotTask], rippleId: String) -> RippleMembersSnapshot {
        var raw: [BotTask] = []
        raw.reserveCapacity(min(tasks.count, 16))
        for t in tasks where t.rippleId == rippleId { raw.append(t) }
        var members = raw.isEmpty ? fallbackMembers : raw
        if members.count > 1 {
            var needsSort = false
            for i in 1..<members.count {
                if (members[i].createdAt ?? "") < (members[i - 1].createdAt ?? "") {
                    needsSort = true
                    break
                }
            }
            if needsSort {
                members.sort { ($0.createdAt ?? "") < ($1.createdAt ?? "") }
            }
        }
        var workers: [BotTask] = []
        var reviews: [BotTask] = []
        var blocked: [BotTask] = []
        var landable: [BotTask] = []
        workers.reserveCapacity(members.count)
        var completedWorkers = 0
        var runningReviews = 0
        var runningAny = 0
        for m in members {
            let isRev = isReviewerRole(m.role)
            let running = !isWaitingOnDeps(m) && isRunningStatus(m.status)
            if isRev {
                reviews.append(m)
                if running { runningReviews &+= 1 }
            } else {
                workers.append(m)
                if m.status == "completed" { completedWorkers &+= 1 }
            }
            if running { runningAny &+= 1 }
            if isBlockedStatus(m.status) { blocked.append(m) }
            if canLandMember(m) { landable.append(m) }
        }
        return RippleMembersSnapshot(
            members: members,
            workers: workers,
            reviews: reviews,
            blockedMembers: blocked,
            landableMembers: landable,
            completedWorkersCount: completedWorkers,
            runningReviewsCount: runningReviews,
            runningAnyCount: runningAny
        )
    }
}

func rippleFirstReadableLine(_ raw: String?, maxLen: Int) -> String {
    guard let raw, !raw.isEmpty, maxLen > 0 else { return "" }
    var out = ""
    out.reserveCapacity(min(raw.utf8.count, maxLen + 4))
    var count = 0
    var pendingSpace = false
    for ch in raw {
        if ch == "\r" || ch == "\n" || ch == "#" || ch == "`" || ch == "*" || ch.isWhitespace {
            if count > 0 { pendingSpace = true }
            continue
        }
        if pendingSpace {
            if count >= maxLen {
                if maxLen == 1 { return "…" }
                out.removeLast(count - (maxLen - 1))
                out.append("…")
                return out
            }
            out.append(" ")
            count &+= 1
            pendingSpace = false
        }
        if count >= maxLen {
            if maxLen == 1 { return "…" }
            out.removeLast(count - (maxLen - 1))
            out.append("…")
            return out
        }
        out.append(ch)
        count &+= 1
    }
    return out
}

func firstTwoLinesPreview(_ text: String) -> String {
    let u = text.utf8
    var linesFound = 0
    var firstEnd: String.UTF8View.Index? = nil
    var secondStart: String.UTF8View.Index? = nil
    var secondEnd = u.endIndex
    var i = u.startIndex
    while i < u.endIndex {
        let b = u[i]
        if b == 0x0A || b == 0x0D {
            if linesFound == 0 {
                firstEnd = i
                linesFound = 1
                let next = u.index(after: i)
                if b == 0x0D && next < u.endIndex && u[next] == 0x0A {
                    i = u.index(after: next)
                } else {
                    i = next
                }
                secondStart = i
                continue
            } else {
                secondEnd = i
                break
            }
        }
        i = u.index(after: i)
    }
    guard let firstEnd else { return text + "…" }
    let l1 = String(text[..<firstEnd])
    let l2 = secondStart.map { String(text[$0..<secondEnd]) } ?? ""
    return "\(l1) \(l2)…"
}

func combineDeltaMessagesList(existing: [ChatMessage], delta: [ChatMessage], limit: Int = 200) -> [ChatMessage] {
    if delta.isEmpty { return existing }
    var deltaClientMsgIds = Set<String>()
    var hasLegacyDeltaUser = false
    for m in delta where !m.isLocalOutboxPlaceholder && !isSyntheticLocalMessage(m) {
        if let cid = m.clientMsgId?.trimmingCharacters(in: .whitespacesAndNewlines), !cid.isEmpty {
            deltaClientMsgIds.insert(cid)
        } else if m.role == "user" {
            hasLegacyDeltaUser = true
        }
    }
    let fallbackMatchedExisting = hasLegacyDeltaUser
        ? MessageOutboxLogic.findFallbackMatchedLocalIndices(candidates: existing, againstServerMessages: delta)
        : Set<Int>()
    let cleanedExisting: [ChatMessage]
    if deltaClientMsgIds.isEmpty && fallbackMatchedExisting.isEmpty {
        cleanedExisting = existing
    } else {
        var filtered: [ChatMessage] = []
        filtered.reserveCapacity(existing.count)
        for (idx, m) in existing.enumerated() {
            if m.isLocalOutboxPlaceholder {
                if let cid = MessageOutboxLogic.normalizedClientMsgId(of: m), !cid.isEmpty, deltaClientMsgIds.contains(cid) {
                    continue
                }
                if fallbackMatchedExisting.contains(idx) {
                    continue
                }
            }
            filtered.append(m)
        }
        cleanedExisting = filtered
    }
    var uniqueDelta: [ChatMessage] = []
    uniqueDelta.reserveCapacity(delta.count)
    if delta.count <= 8 {
        // Fast path for typical small delta syncs (1-8 messages): avoid allocating & hashing
        // a Set<String> of all ~200 existing message IDs on every poll/reconnect.
        for m in delta {
            let id = m.id
            if !id.isEmpty {
                var dup = false
                for idx in stride(from: cleanedExisting.count - 1, through: 0, by: -1) {
                    if cleanedExisting[idx].id == id { dup = true; break }
                }
                if dup { continue }
                for prev in uniqueDelta where prev.id == id {
                    dup = true; break
                }
                if dup { continue }
            }
            uniqueDelta.append(m)
        }
    } else {
        var seen = Set<String>(minimumCapacity: cleanedExisting.count + delta.count)
        for m in cleanedExisting where !m.id.isEmpty {
            seen.insert(m.id)
        }
        for m in delta {
            if !m.id.isEmpty && !seen.insert(m.id).inserted { continue }
            uniqueDelta.append(m)
        }
    }
    if uniqueDelta.isEmpty {
        return cleanedExisting.count > limit ? Array(cleanedExisting.suffix(limit)) : cleanedExisting
    }
    let total = cleanedExisting.count + uniqueDelta.count
    let keepCount = min(total, limit)
    let dropFromExisting = max(0, total - limit)
    var out: [ChatMessage] = []
    out.reserveCapacity(keepCount)
    if dropFromExisting < cleanedExisting.count {
        out.append(contentsOf: cleanedExisting[dropFromExisting...])
        out.append(contentsOf: uniqueDelta)
    } else {
        let dropFromDelta = dropFromExisting - cleanedExisting.count
        if dropFromDelta < uniqueDelta.count {
            out.append(contentsOf: uniqueDelta[dropFromDelta...])
        }
    }
    return out
}

struct TaskStepEntry: Identifiable, Equatable {
    let id: String; let toolName: String?; let text: String; let createdAt: String?
}
enum TaskStreamItem: Identifiable, Equatable {
    case user(id: String, text: String, media: [MessageMedia], createdAt: String?, delegated: Bool, steered: Bool, botReadAt: String)
    case assistant(id: String, text: String, media: [MessageMedia], createdAt: String?)
    case steps(id: String, tools: [String], entries: [TaskStepEntry], createdAt: String?)
    case error(id: String, text: String, createdAt: String?)
    var id: String {
        switch self {
        case let .user(id, _, _, _, _, _, _): return id
        case let .assistant(id, _, _, _): return id
        case let .steps(id, _, _, _): return id
        case let .error(id, _, _): return id
        }
    }
    var createdAt: String? {
        switch self {
        case let .user(_, _, _, ts, _, _, _): return ts
        case let .assistant(_, _, _, ts): return ts
        case let .steps(_, _, _, ts): return ts
        case let .error(_, _, ts): return ts
        }
    }
}
extension ImageGalleryBuilder {
    static func build(taskItems: [TaskStreamItem], fallbackName: String) -> [ImageGalleryItem] {
        var out: [ImageGalleryItem] = []
        for entry in taskItems {
            let itemId: String
            let text: String
            let mediaList: [MessageMedia]
            switch entry {
            case let .user(id, t, m, _, _, _, _):
                itemId = id; text = t; mediaList = m
            case let .assistant(id, t, m, _):
                itemId = id; text = t; mediaList = m
            case .steps, .error:
                continue
            }
            for (idx, m) in mediaList.enumerated() where m.isImage && !m.url.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                out.append(item(from: m, messageId: itemId, canForward: false, index: idx, fallbackName: fallbackName))
            }
            if text.contains("![") {
                let mdImgs = extractMarkdownImages(from: text)
                for (idx, img) in mdImgs.enumerated() {
                    let requiresAuth = img.url.hasPrefix("/")
                    out.append(ImageGalleryItem(
                        id: "md:\(itemId):\(idx)",
                        sourceKind: .markdownInline,
                        url: img.url,
                        thumbURL: requiresAuth ? "\(img.url)\(img.url.contains("?") ? "&" : "?")thumb=480" : nil,
                        localData: nil,
                        localPreviewImage: nil,
                        fileName: deriveFileName(url: img.url, name: nil, fallback: img.alt.isEmpty ? fallbackName : img.alt),
                        mimeType: nil,
                        alt: img.alt.isEmpty ? nil : img.alt,
                        requiresAuth: requiresAuth,
                        mediaId: nil,
                        messageId: itemId,
                        canForward: false
                    ))
                }
            }
        }
        return out
    }
}
@MainActor final class TaskStreamItemsCache {
    static let shared = TaskStreamItemsCache()
    private struct Entry {
        let prompt: String
        let createdAt: String?
        let output: String?
        let finishedAt: String?
        let startedAt: String?
        let lang: String
        let nodesSig: Int
        var eventsCount: Int
        var firstSeq: Int64?
        var lastSeq: Int64?
        let trimmedPrompt: String
        let trimmedOutput: String
        var hadFirstMessage: Bool
        var hasAssistantMsg: Bool
        var hasSyntheticOutput: Bool
        var items: [TaskStreamItem]
    }
    private var entries: [String: Entry] = [:]
    private let maxEntries = 32
    func resetForTesting() { entries.removeAll() }
    func clear() { entries.removeAll(keepingCapacity: false) }
    func items(
        task: BotTask,
        events: [BotTaskEvent],
        lang: String,
        nodesSig: Int,
        translate: (String) -> String,
        statusText: (String) -> String,
        placementDetail: (TaskPlacementView) -> String?
    ) -> [TaskStreamItem] {
        let curCount = events.count
        let curFirstSeq = events.first?.seq
        let curLastSeq = events.last?.seq
        if var cached = entries[task.id],
           cached.prompt == task.prompt,
           cached.createdAt == task.createdAt,
           cached.output == task.output,
           cached.finishedAt == task.finishedAt,
           cached.startedAt == task.startedAt,
           cached.lang == lang,
           cached.nodesSig == nodesSig {
            if cached.eventsCount == curCount && cached.firstSeq == curFirstSeq && cached.lastSeq == curLastSeq {
                return cached.items
            }
            if curCount == cached.eventsCount + 1,
               (cached.eventsCount == 0 || (curFirstSeq == cached.firstSeq && events[curCount - 2].seq == cached.lastSeq)),
               let appended = Self.tryAppendEvent(
                   events[curCount - 1],
                   task: task,
                   entry: &cached,
                   translate: translate,
                   statusText: statusText,
                   placementDetail: placementDetail
               ) {
                cached.eventsCount = curCount
                cached.firstSeq = curFirstSeq
                cached.lastSeq = curLastSeq
                entries[task.id] = cached
                return appended
            }
        }
        let rebuilt = Self.buildEntry(
            task: task,
            events: events,
            lang: lang,
            nodesSig: nodesSig,
            translate: translate,
            statusText: statusText,
            placementDetail: placementDetail
        )
        if entries.count >= maxEntries && entries[task.id] == nil {
            entries.removeAll(keepingCapacity: true)
        }
        entries[task.id] = rebuilt
        return rebuilt.items
    }
    private static func tryAppendEvent(
        _ ev: BotTaskEvent,
        task: BotTask,
        entry: inout Entry,
        translate: (String) -> String,
        statusText: (String) -> String,
        placementDetail: (TaskPlacementView) -> String?
    ) -> [TaskStreamItem]? {
        if ev.eventType == "chunk" {
            return entry.items
        }
        if ev.eventType == "message" {
            let role = eventField(ev.payload, "role") ?? "assistant"
            let txt = (eventField(ev.payload, "text") ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !entry.hadFirstMessage {
                if role == "user" && txt == entry.trimmedPrompt && !entry.trimmedPrompt.isEmpty {
                    return nil
                }
                entry.hadFirstMessage = true
            }
            let media = parseEventMedia(ev.payload)
            guard !txt.isEmpty || !media.isEmpty else { return entry.items }
            if entry.hasSyntheticOutput {
                entry.items.removeLast()
                entry.hasSyntheticOutput = false
            }
            if role == "user" {
                let isSteered = (eventField(ev.payload, "intent") ?? "") == "steer"
                let readAt = (eventField(ev.payload, "botReadAt") ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                entry.items.append(.user(id: "msg_\(ev.seq)", text: txt, media: media, createdAt: ev.createdAt, delegated: false, steered: isSteered, botReadAt: readAt))
            } else {
                entry.hasAssistantMsg = true
                entry.items.append(.assistant(id: "msg_\(ev.seq)", text: txt, media: media, createdAt: ev.createdAt))
            }
            if !entry.hasAssistantMsg && !entry.trimmedOutput.isEmpty {
                entry.items.append(.assistant(id: "out_\(task.id)", text: entry.trimmedOutput, media: [], createdAt: task.finishedAt ?? task.startedAt))
                entry.hasSyntheticOutput = true
            }
            return entry.items
        }
        if ev.eventType == "error" {
            if entry.hasSyntheticOutput {
                entry.items.removeLast()
                entry.hasSyntheticOutput = false
            }
            let msg = eventField(ev.payload, "error") ?? translate("opFailed")
            entry.items.append(.error(id: "err_\(ev.seq)", text: msg, createdAt: ev.createdAt))
            if !entry.hasAssistantMsg && !entry.trimmedOutput.isEmpty {
                entry.items.append(.assistant(id: "out_\(task.id)", text: entry.trimmedOutput, media: [], createdAt: task.finishedAt ?? task.startedAt))
                entry.hasSyntheticOutput = true
            }
            return entry.items
        }
        if entry.hasSyntheticOutput {
            entry.items.removeLast()
            entry.hasSyntheticOutput = false
        }
        let (txt, toolName) = formatStep(ev, translate: translate, statusText: statusText, placementDetail: placementDetail)
        let step = TaskStepEntry(id: "\(ev.seq)", toolName: toolName, text: txt, createdAt: ev.createdAt)
        if case let .steps(gid, tools, stepEntries, ts) = entry.items.last {
            var nextTools = tools
            if let toolName { nextTools.append(toolName) }
            var nextEntries = stepEntries
            nextEntries.append(step)
            entry.items[entry.items.count - 1] = .steps(id: gid, tools: nextTools, entries: nextEntries, createdAt: ts)
        } else {
            entry.items.append(.steps(id: "steps_\(step.id)", tools: toolName.map { [$0] } ?? [], entries: [step], createdAt: step.createdAt))
        }
        if !entry.hasAssistantMsg && !entry.trimmedOutput.isEmpty {
            entry.items.append(.assistant(id: "out_\(task.id)", text: entry.trimmedOutput, media: [], createdAt: task.finishedAt ?? task.startedAt))
            entry.hasSyntheticOutput = true
        }
        return entry.items
    }
    private static func buildEntry(
        task: BotTask,
        events: [BotTaskEvent],
        lang: String,
        nodesSig: Int,
        translate: (String) -> String,
        statusText: (String) -> String,
        placementDetail: (TaskPlacementView) -> String?
    ) -> Entry {
        var items: [TaskStreamItem] = []
        items.reserveCapacity(min(events.count + 2, 128))
        var pendingSteps: [TaskStepEntry] = []
        var hasAssistantMsg = false
        func flushSteps() {
            guard !pendingSteps.isEmpty else { return }
            let tools = pendingSteps.compactMap(\.toolName)
            let gid = "steps_\(pendingSteps.first!.id)"
            items.append(.steps(id: gid, tools: tools, entries: pendingSteps, createdAt: pendingSteps.first?.createdAt))
            pendingSteps.removeAll(keepingCapacity: true)
        }
        let trimmedPrompt = task.prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        let firstMsg = events.first(where: { $0.eventType == "message" })
        let firstIsDupPrompt: Bool = {
            guard let fm = firstMsg else { return false }
            let role = eventField(fm.payload, "role") ?? ""
            let txt = (eventField(fm.payload, "text") ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            return role == "user" && txt == trimmedPrompt
        }()
        if !trimmedPrompt.isEmpty && !firstIsDupPrompt {
            items.append(.user(id: "prompt_\(task.id)", text: trimmedPrompt, media: [], createdAt: task.createdAt, delegated: true, steered: false, botReadAt: ""))
        }
        for ev in events {
            if ev.eventType == "chunk" { continue }
            if ev.eventType == "message" {
                flushSteps()
                let role = eventField(ev.payload, "role") ?? "assistant"
                let txt = (eventField(ev.payload, "text") ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let media = parseEventMedia(ev.payload)
                guard !txt.isEmpty || !media.isEmpty else { continue }
                if role == "user" {
                    let isSteered = (eventField(ev.payload, "intent") ?? "") == "steer"
                    let readAt = (eventField(ev.payload, "botReadAt") ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                    items.append(.user(id: "msg_\(ev.seq)", text: txt, media: media, createdAt: ev.createdAt, delegated: false, steered: isSteered, botReadAt: readAt))
                } else {
                    hasAssistantMsg = true
                    items.append(.assistant(id: "msg_\(ev.seq)", text: txt, media: media, createdAt: ev.createdAt))
                }
                continue
            }
            if ev.eventType == "error" {
                flushSteps()
                func tVars(_ k: String, _ vars: [String: String]) -> String {
                    vars.isEmpty ? translate(k) : L.interpolate(translate(k), vars: vars)
                }
                let code = (eventField(ev.payload, "code") ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                let rawErr = eventField(ev.payload, "error") ?? ""
                let localized = (!code.isEmpty ? formatTaskReasonCode(code, params: nil, t: tVars) : nil)
                    ?? (rawErr.isEmpty ? nil : localizeTaskReasonText(rawErr, t: tVars))
                    ?? translate("opFailed")
                items.append(.error(id: "err_\(ev.seq)", text: localized, createdAt: ev.createdAt))
                continue
            }
            let (txt, toolName) = formatStep(ev, translate: translate, statusText: statusText, placementDetail: placementDetail)
            pendingSteps.append(TaskStepEntry(id: "\(ev.seq)", toolName: toolName, text: txt, createdAt: ev.createdAt))
        }
        flushSteps()
        let trimmedOutput = task.output?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
        var hasSyntheticOutput = false
        if !hasAssistantMsg && !trimmedOutput.isEmpty {
            items.append(.assistant(id: "out_\(task.id)", text: trimmedOutput, media: [], createdAt: task.finishedAt ?? task.startedAt))
            hasSyntheticOutput = true
        }
        return Entry(
            prompt: task.prompt,
            createdAt: task.createdAt,
            output: task.output,
            finishedAt: task.finishedAt,
            startedAt: task.startedAt,
            lang: lang,
            nodesSig: nodesSig,
            eventsCount: events.count,
            firstSeq: events.first?.seq,
            lastSeq: events.last?.seq,
            trimmedPrompt: trimmedPrompt,
            trimmedOutput: trimmedOutput,
            hadFirstMessage: firstMsg != nil,
            hasAssistantMsg: hasAssistantMsg,
            hasSyntheticOutput: hasSyntheticOutput,
            items: items
        )
    }
    private static func eventField(_ payload: JSONValue?, _ key: String) -> String? {
        guard case let .object(dict) = payload else { return nil }
        return dict[key]?.stringValue
    }
    private static func parseEventMedia(_ payload: JSONValue?) -> [MessageMedia] {
        guard case let .object(dict) = payload, case let .array(arr) = dict["media"] else { return [] }
        var out: [MessageMedia] = []
        out.reserveCapacity(arr.count)
        for item in arr {
            guard case let .object(m) = item else { continue }
            let id = m["id"]?.stringValue ?? ""
            let url = m["url"]?.stringValue ?? ""
            guard !id.isEmpty || !url.isEmpty else { continue }
            let sizeVal: Int64? = {
                if case let .number(n) = m["size"] { return Int64(n) }
                return nil
            }()
            out.append(MessageMedia(id: id.isEmpty ? url : id, kind: m["kind"]?.stringValue, url: url.isEmpty ? "/api/media/\(id)" : url, mimeType: m["mimeType"]?.stringValue, name: m["name"]?.stringValue, alt: m["alt"]?.stringValue, size: sizeVal))
        }
        return out
    }
    private static func formatStep(
        _ ev: BotTaskEvent,
        translate: (String) -> String,
        statusText: (String) -> String,
        placementDetail: (TaskPlacementView) -> String?
    ) -> (String, String?) {
        func tVars(_ k: String, _ vars: [String: String]) -> String {
            vars.isEmpty ? translate(k) : L.interpolate(translate(k), vars: vars)
        }
        switch ev.eventType {
        case "status":
            let st = eventField(ev.payload, "status") ?? ""
            let curAction = eventField(ev.payload, "currentAction") ?? ""
            let label = (st == "queued" && curAction == "waiting_deps") ? translate("taskStatus_waiting_deps") : statusText(st)
            let base = "\(translate("taskEvent_status")): \(label)"
            let reasonCode = (eventField(ev.payload, "reasonCode") ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            var reasonParams: [String: String] = [:]
            if case let .object(dict) = ev.payload, case let .object(rp) = dict["reasonParams"] {
                for (k, v) in rp {
                    if let sv = v.stringValue, !sv.isEmpty { reasonParams[k] = sv }
                }
            }
            let reasonText: String? = !reasonCode.isEmpty
                ? formatTaskReasonCode(reasonCode, params: reasonParams, t: tVars)
                : (eventField(ev.payload, "reason").flatMap { r in r.isEmpty ? nil : localizeTaskReasonText(r, t: tVars) })
            if let reasonText, !reasonText.isEmpty {
                return ("\(base) · \(reasonText)", nil)
            }
            return (base, nil)
        case "tool_use":
            let tool = eventField(ev.payload, "tool") ?? "tool"
            return ("\(translate("taskEvent_tool_use")): \(tool)", tool)
        case "approval":
            let tool = eventField(ev.payload, "toolName") ?? eventField(ev.payload, "tool") ?? eventField(ev.payload, "title") ?? ""
            let toolLbl = tool.isEmpty ? translate("approvalTitle") : tool
            let decision = localizeTaskApprovalDecision(eventField(ev.payload, "decision"), t: tVars)
            if !decision.isEmpty {
                return ("\(translate("taskEvent_approval")) (\(decision)): \(toolLbl)", nil)
            }
            return ("\(translate("taskEvent_approval")): \(toolLbl)", nil)
        case "question":
            let title = eventField(ev.payload, "title") ?? translate("questionTitle")
            return ("\(translate("taskEvent_question")): \(title)", nil)
        case "takeover":
            let stateVal = eventField(ev.payload, "state")
            if let stateVal, !stateVal.isEmpty {
                return ("\(translate("taskEvent_takeover")): \(localizeTaskTakeoverState(stateVal, t: tVars))", nil)
            }
            let target = eventField(ev.payload, "target") ?? "local"
            return ("\(translate("taskEvent_takeover")): \(target)", nil)
        case "notice":
            return (formatTaskEventNoticePayload(ev.payload, t: tVars), nil)
        case "placement":
            let pv = TaskPlacementView(mode: eventField(ev.payload, "mode") ?? "", agentHostId: eventField(ev.payload, "agentHostId"), agentHostName: eventField(ev.payload, "agentHostName"), targetDeviceId: eventField(ev.payload, "targetDeviceId"), targetDeviceName: eventField(ev.payload, "targetDeviceName"))
            if let detail = placementDetail(pv) {
                return ("\(translate("taskRoutingLabel")): \(detail)", nil)
            }
            return (translate("taskRoutingLabel"), nil)
        case "permission_clamped":
            if let clamp = PermissionClampInfo.parse(from: ev.payload) {
                let text = formatPermissionClampBannerText(clamp, translate: { key, vars in
                    tVars(key, vars.mapValues { "\($0)" })
                })
                return (text, nil)
            }
            return (translate("permMode"), nil)
        default:
            return (ev.eventType, nil)
        }
    }
}

private let apiErrorCodeI18nMap: [String: String] = [
    "hub_draining": "apiErrHubDraining",
    "bot_not_found": "apiErrBotNotFound",
    "bot_queue_full": "apiErrBotQueueFull",
    "task_not_found": "apiErrTaskNotFound",
    "ripple_not_found": "apiErrRippleNotFound",
    "routine_not_found": "apiErrRoutineNotFound",
    "routine_already_running": "apiErrRoutineAlreadyRunning",
    "node_offline": "apiErrNodeOffline",
    "target_device_offline": "apiErrTargetDeviceOffline",
    "remote_task_unavailable": "apiErrRemoteTaskUnavailable",
    "remote_control_unavailable": "apiErrRemoteControlUnavailable",
    "attachment_expired": "apiErrAttachmentExpired",
    "forbidden": "apiErrForbidden",
    "peer_unreachable": "apiErrPeerUnreachable",
    "secret_origin_unavailable": "apiErrSecretOriginUnavailable",
    "worktree_unlanded_changes": "apiErrWorktreeUnlanded",
    "land_conflict": "apiErrLandConflict",
    "warm_route_ambiguous": "apiErrWarmRouteAmbiguous",
    "harness_auto_install_unsupported": "apiErrHarnessAutoInstallUnsupported",
    "webhook_secret_required": "apiErrWebhookSecretRequired",
    "message_required": "apiErrMessageRequired",
    "invalid_client_msg_id": "apiErrInvalidClientMsgId",
    "project_not_found": "apiErrProjectNotFound",
    "project_exists": "apiErrProjectExists",
    "repo_busy": "apiErrRepoBusy",
    "payload_too_large": "apiErrPayloadTooLarge",
    "message_too_large": "messageTooLarge",
    "update_approval_superseded": "apiErrUpdateApprovalSuperseded",
    "update_approval_timeout": "apiErrUpdateApprovalExpired",
    "update_approval_cancelled": "apiErrUpdateApprovalCancelled",
    "update_human_only": "apiErrUpdateHumanOnly",
]

func apiErrorCodeToI18nKey(_ code: String?) -> String? {
    let norm = (code ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    guard !norm.isEmpty else { return nil }
    return apiErrorCodeI18nMap[norm]
}

private let regexGroupsCacheLock = NSLock()
private var regexGroupsCache: [String: NSRegularExpression] = [:]
private var regexGroupsFailedCache: Set<String> = []
private let regexGroupsCacheLimit = 256

private func compiledRegexGroups(_ pattern: String) -> NSRegularExpression? {
    regexGroupsCacheLock.lock()
    if let cached = regexGroupsCache[pattern] {
        regexGroupsCacheLock.unlock()
        return cached
    }
    if regexGroupsFailedCache.contains(pattern) {
        regexGroupsCacheLock.unlock()
        return nil
    }
    regexGroupsCacheLock.unlock()

    guard let re = try? NSRegularExpression(pattern: pattern, options: [.caseInsensitive]) else {
        regexGroupsCacheLock.lock()
        if regexGroupsFailedCache.count >= regexGroupsCacheLimit { regexGroupsFailedCache.removeAll(keepingCapacity: true) }
        regexGroupsFailedCache.insert(pattern)
        regexGroupsCacheLock.unlock()
        return nil
    }

    regexGroupsCacheLock.lock()
    if regexGroupsCache.count >= regexGroupsCacheLimit { regexGroupsCache.removeAll(keepingCapacity: true) }
    regexGroupsCache[pattern] = re
    regexGroupsCacheLock.unlock()
    return re
}

private func regexGroups(_ pattern: String, in text: String) -> [String]? {
    guard let re = compiledRegexGroups(pattern) else { return nil }
    let ns = text as NSString
    guard let m = re.firstMatch(in: text, range: NSRange(location: 0, length: ns.length)) else { return nil }
    var groups: [String] = []
    groups.reserveCapacity(max(0, m.numberOfRanges - 1))
    for i in 1..<m.numberOfRanges {
        let r = m.range(at: i)
        groups.append(r.location != NSNotFound ? ns.substring(with: r) : "")
    }
    return groups
}

func formatLocalizedNotice(_ notice: LocalizedNotice?, fallbackText: String, t: (String, [String: String]) -> String) -> String {
    if let notice {
        let code = notice.code.trimmingCharacters(in: .whitespacesAndNewlines)
        let p = notice.params ?? [:]
        switch code {
        case "session_reset":
            return t("noticeSessionReset", ["sessionId": p["sessionId"] ?? ""])
        case "session_reset_none":
            return t("noticeSessionResetNone", [:])
        case "session_cleared":
            return t("noticeSessionCleared", ["sessionId": p["sessionId"] ?? ""])
        case "session_cleared_none":
            return t("noticeSessionClearedNone", [:])
        case "session_error_archived":
            return t("noticeSessionErrorArchived", ["sessionId": p["sessionId"] ?? ""])
        case "turn_stopped":
            return t("noticeTurnStopped", [:])
        case "no_response":
            return t("noticeNoResponse", [:])
        case "execution_interrupted_shutdown":
            return t("noticeExecutionInterruptedShutdown", [:])
        case "harness_switched":
            let from = p["from"] ?? ""
            if !from.isEmpty {
                return t("noticeHarnessSwitched", ["from": from, "to": p["to"] ?? "", "sessionId": p["sessionId"] ?? ""])
            }
            return t("noticeHarnessSwitchedTo", ["to": p["to"] ?? "", "sessionId": p["sessionId"] ?? ""])
        case "mode_switched":
            return t("noticeModeSwitched", ["name": p["name"] ?? "", "mode": p["mode"] ?? ""])
        case "approval_allowed_once":
            let summary = p["summary"] ?? ""
            if !summary.isEmpty {
                return t("noticeApprovalAllowedOnceSummary", ["tool": p["tool"] ?? "", "summary": summary])
            }
            return t("noticeApprovalAllowedOnce", ["tool": p["tool"] ?? ""])
        case "approval_allowed_session":
            return t("noticeApprovalAllowedSession", ["tool": p["tool"] ?? ""])
        case "approval_rejected":
            let reason = p["reason"] ?? ""
            if !reason.isEmpty { return t("noticeApprovalRejectedReason", ["tool": p["tool"] ?? "", "reason": reason]) }
            let summary = p["summary"] ?? ""
            if !summary.isEmpty { return t("noticeApprovalRejectedSummary", ["tool": p["tool"] ?? "", "summary": summary]) }
            return t("noticeApprovalRejected", ["tool": p["tool"] ?? ""])
        case "update_approval_superseded":
            return t("updateNoticeSuperseded", [:])
        case "update_approval_expired":
            return t("updateNoticeExpired", [:])
        case "update_approval_cancelled":
            return t("updateNoticeCancelled", [:])
        case "update_apply_cancelled":
            return t("updateNoticeApplyCancelled", [:])
        case "background_tasks_completed":
            let count = p["count"] ?? "1"
            if count == "1" || count.isEmpty {
                return t("noticeBackgroundTaskCompletedOne", ["labels": p["labels"] ?? ""])
            }
            return t("noticeBackgroundTasksCompletedMany", ["count": count, "labels": p["labels"] ?? ""])
        case "task_failed":
            let detail = p["detail"] ?? ""
            return detail.isEmpty ? t("chatErrorTaskFailedTitle", [:]) : t("chatErrorTaskFailed", ["summary": detail])
        case "task_cancelled":
            let detail = p["detail"] ?? ""
            return detail.isEmpty ? t("chatErrorTaskCancelledTitle", [:]) : t("chatErrorTaskCancelled", ["summary": detail])
        case "routine_failed":
            let name = p["name"] ?? ""
            if !name.isEmpty {
                let detail = p["detail"] ?? ""
                return detail.isEmpty ? t("chatErrorRoutineFailedTitle", ["name": name]) : t("chatErrorRoutineFailed", ["name": name, "summary": detail])
            }
        default:
            break
        }
    }
    let raw = fallbackText.trimmingCharacters(in: .whitespacesAndNewlines)
    if raw.isEmpty { return "" }
    if raw == "Stopped" { return t("noticeTurnStopped", [:]) }
    if raw == "No response returned." { return t("noticeNoResponse", [:]) }
    if raw == "No active session to reset." { return t("noticeSessionResetNone", [:]) }
    if raw == "No active session to clear." { return t("noticeSessionClearedNone", [:]) }
    if raw == "Execution failed: interrupted by hub shutdown" || raw == "interrupted by hub shutdown" {
        return t("noticeExecutionInterruptedShutdown", [:])
    }
    if let g = regexGroups(#"^Session reset \(previous:\s*([^)]+)\)\.\s*Workspace (?:and|&) memory\/ (?:are )?preserved\.?$"#, in: raw) {
        return t("noticeSessionReset", ["sessionId": g[0].trimmingCharacters(in: .whitespaces)])
    }
    if let g = regexGroups(#"^Session cleared \(previous:\s*([^)]+)\)\.\s*No handoff carried forward\.?$"#, in: raw) {
        return t("noticeSessionCleared", ["sessionId": g[0].trimmingCharacters(in: .whitespaces)])
    }
    if let g = regexGroups(#"^Session error detected;\s*archived previous session \(([^)]+)\) and retrying in a new session\.?$"#, in: raw) {
        return t("noticeSessionErrorArchived", ["sessionId": g[0].trimmingCharacters(in: .whitespaces)])
    }
    if let g = regexGroups(#"^Switched harness from ([^\s]+) to ([^\s]+) \(continuing session ([^)]+)\)\.?$"#, in: raw) {
        return t("noticeHarnessSwitched", ["from": g[0], "to": g[1], "sessionId": g[2].trimmingCharacters(in: .whitespaces)])
    }
    if let g = regexGroups(#"^Switched harness to ([^\s]+) \(continuing session ([^)]+)\)\.?$"#, in: raw) {
        return t("noticeHarnessSwitchedTo", ["to": g[0], "sessionId": g[1].trimmingCharacters(in: .whitespaces)])
    }
    if let g = regexGroups(#"^Switched (.+) permission mode to ([^\s.]+)\.?$"#, in: raw) {
        return t("noticeModeSwitched", ["name": g[0].trimmingCharacters(in: .whitespaces), "mode": g[1].trimmingCharacters(in: .whitespaces)])
    }
    if let g = regexGroups(#"^Always allowed for this session:\s*(.+)$"#, in: raw) {
        return t("noticeApprovalAllowedSession", ["tool": g[0].trimmingCharacters(in: .whitespaces)])
    }
    if let g = regexGroups(#"^Approved\s+([^:]+?)(?::\s*(.+))?$"#, in: raw) {
        let sum = g[1].trimmingCharacters(in: .whitespaces)
        return sum.isEmpty
            ? t("noticeApprovalAllowedOnce", ["tool": g[0].trimmingCharacters(in: .whitespaces)])
            : t("noticeApprovalAllowedOnceSummary", ["tool": g[0].trimmingCharacters(in: .whitespaces), "summary": sum])
    }
    if let g = regexGroups(#"^Rejected\s+([^:(]+?)(?::\s*(.+?))?(?:\s*\(([^)]+)\))?$"#, in: raw) {
        let tool = g[0].trimmingCharacters(in: .whitespaces)
        let reason = g[2].trimmingCharacters(in: .whitespaces)
        let sum = g[1].trimmingCharacters(in: .whitespaces)
        if !reason.isEmpty { return t("noticeApprovalRejectedReason", ["tool": tool, "reason": reason]) }
        if !sum.isEmpty { return t("noticeApprovalRejectedSummary", ["tool": tool, "summary": sum]) }
        return t("noticeApprovalRejected", ["tool": tool])
    }
    if let g = regexGroups(#"^Background task "(.+)" completed\.\s*Open the task card to view full details\.?$"#, in: raw) {
        return t("noticeBackgroundTaskCompletedOne", ["labels": g[0].trimmingCharacters(in: .whitespaces)])
    }
    if let g = regexGroups(#"^(\d+) background tasks completed \((.+)\)\.\s*Open task details to view full output\.?$"#, in: raw) {
        return t("noticeBackgroundTasksCompletedMany", ["count": g[0], "labels": g[1].trimmingCharacters(in: .whitespaces)])
    }
    return fallbackText
}

func formatTaskReasonCode(_ code: String?, params: [String: String]?, t: (String, [String: String]) -> String) -> String? {
    let norm = (code ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    guard !norm.isEmpty else { return nil }
    let p = params ?? [:]
    switch norm {
    case "waiting_deps":
        return t("taskReasonWaitingDeps", [:])
    case "waiting_dep_offline":
        let host = p["host"] ?? ""
        if !host.isEmpty { return t("taskReasonWaitingDepOfflineHost", ["upstream": p["upstream"] ?? p["taskId"] ?? "", "host": host]) }
        return t("taskReasonWaitingDepOffline", ["upstream": p["upstream"] ?? p["taskId"] ?? ""])
    case "host_offline":
        let branch = p["branch"] ?? ""
        if !branch.isEmpty { return t("taskReasonHostOfflineBranch", ["host": p["host"] ?? "", "branch": branch]) }
        return t("taskReasonHostOffline", ["host": p["host"] ?? ""])
    case "cluster_restart_reconcile":
        return t("taskReasonClusterRestartReconcile", [:])
    case "quota_paused":
        let model = (p["model"] ?? "").isEmpty ? (p["harness"] ?? "") : (p["model"] ?? "")
        return model.isEmpty ? t("taskReasonQuotaPaused", [:]) : t("taskReasonQuotaPausedModel", ["model": model])
    case "cancelled_by_user":
        return t("taskReasonCancelledByUser", [:])
    case "cancelled_stalled":
        return t("taskReasonCancelledStalled", [:])
    case "auto_stopped_silent":
        let action = p["action"] ?? ""
        if !action.isEmpty { return t("taskReasonAutoStoppedSilentAction", ["duration": p["duration"] ?? "", "action": action]) }
        return t("taskReasonAutoStoppedSilent", ["duration": p["duration"] ?? ""])
    case "fenced_orphan":
        return t("taskReasonFencedOrphan", [:])
    case "dep_failed":
        return t("taskReasonDepFailed", ["dep": p["dep"] ?? p["taskId"] ?? ""])
    case "dep_cancelled":
        return t("taskReasonDepCancelled", ["dep": p["dep"] ?? p["taskId"] ?? ""])
    case "dep_not_found":
        return t("taskReasonDepNotFound", ["taskId": p["taskId"] ?? ""])
    case "interrupted_shutdown":
        return t("taskReasonInterruptedShutdown", [:])
    default:
        return nil
    }
}

func localizeTaskReasonText(_ rawText: String?, t: (String, [String: String]) -> String) -> String {
    let raw = (rawText ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    if raw.isEmpty { return "" }
    if raw == "Cancelled by user" { return t("taskReasonCancelledByUser", [:]) }
    if raw == "Cancelled by user (suspected stalled)" { return t("taskReasonCancelledStalled", [:]) }
    if raw == "task runner fenced out without an active replacement runner" { return t("taskReasonFencedOrphan", [:]) }
    if raw == "interrupted by hub shutdown" { return t("taskReasonInterruptedShutdown", [:]) }
    if let g = regexGroups(#"^Auto-stopped after ([^\s]+) with no progress(?:\s*\(last action:\s*([^)]+)\))?$"#, in: raw) {
        let act = g[1].trimmingCharacters(in: .whitespaces)
        return act.isEmpty
            ? t("taskReasonAutoStoppedSilent", ["duration": g[0]])
            : t("taskReasonAutoStoppedSilentAction", ["duration": g[0], "action": act])
    }
    if raw.lowercased().hasPrefix("node restarted in cluster; paused for cluster sync reconciliation") {
        let prefix = t("taskReasonClusterRestartReconcile", [:])
        if let sep = raw.range(of: " · ") { return "\(prefix)\(raw[sep.lowerBound...])" }
        return prefix
    }
    if let g = regexGroups(#"^Origin\/execution host "([^"]+)" went offline"#, in: raw) {
        return t("taskReasonHostOffline", ["host": g[0]])
    }
    if let g = regexGroups(#"^Interrupted when host ([^\s(]+) went offline(?:\s*\(may have unlanded worktree changes(?: on branch ([^)]+))?\))?"#, in: raw) {
        let br = g[1].trimmingCharacters(in: .whitespaces)
        let prefix = br.isEmpty ? t("taskReasonHostOffline", ["host": g[0]]) : t("taskReasonHostOfflineBranch", ["host": g[0], "branch": br])
        if let sep = raw.range(of: " · ") { return "\(prefix)\(raw[sep.lowerBound...])" }
        return prefix
    }
    if let g = regexGroups(#"^Paused waiting on offline-interrupted upstream ([^\s(]+)\s*\(([^)]+)\)"#, in: raw) {
        if let onRange = g[1].range(of: " on ") {
            let host = String(g[1][onRange.upperBound...]).trimmingCharacters(in: .whitespaces)
            return t("taskReasonWaitingDepOfflineHost", ["upstream": g[0], "host": host])
        }
        return t("taskReasonWaitingDepOffline", ["upstream": g[0]])
    }
    if let g = regexGroups(#"^dependency (?:(@[^\s]+)\s*\([^)]+\)|task ([^\s]+)) failed\b"#, in: raw) {
        return t("taskReasonDepFailed", ["dep": g[0].isEmpty ? g[1] : g[0]])
    }
    if let g = regexGroups(#"^dependency (?:(@[^\s]+)\s*\([^)]+\)|task ([^\s]+)) cancelled\b"#, in: raw) {
        return t("taskReasonDepCancelled", ["dep": g[0].isEmpty ? g[1] : g[0]])
    }
    if let g = regexGroups(#"^dependency task ([^\s]+) not found\b"#, in: raw) {
        return t("taskReasonDepNotFound", ["taskId": g[0]])
    }
    return raw
}

func formatTaskStatusReason(_ statusReason: LocalizedNotice?, fallbackText: String?, t: (String, [String: String]) -> String) -> String {
    if let sr = statusReason, let structured = formatTaskReasonCode(sr.code, params: sr.params, t: t) {
        return structured
    }
    return localizeTaskReasonText(fallbackText, t: t)
}

func localizeTaskApprovalDecision(_ decision: String?, t: (String, [String: String]) -> String) -> String {
    switch (decision ?? "").trimmingCharacters(in: .whitespacesAndNewlines) {
    case "allow_once": return t("taskApprovalDecisionAllowOnce", [:])
    case "allow_always": return t("taskApprovalDecisionAllowAlways", [:])
    case "reject": return t("taskApprovalDecisionReject", [:])
    default: return (decision ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }
}

func localizeTaskTakeoverState(_ state: String?, t: (String, [String: String]) -> String) -> String {
    switch (state ?? "").trimmingCharacters(in: .whitespacesAndNewlines).lowercased() {
    case "requested", "pending", "": return t("taskTakeoverStateRequested", [:])
    case "resolved", "completed": return t("taskTakeoverStateResolved", [:])
    case "cancelled", "dismissed": return t("taskTakeoverStateCancelled", [:])
    case "revoked": return t("taskTakeoverStateRevoked", [:])
    default: return (state ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }
}

func formatTaskEventNoticePayload(_ payload: JSONValue?, t: (String, [String: String]) -> String) -> String {
    guard case let .object(dict) = payload else { return t("taskEventNotice", [:]) }
    let kind = (dict["kind"]?.stringValue ?? dict["action"]?.stringValue ?? dict["code"]?.stringValue ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    if kind == "delivery_guardrail",
       let from = dict["requestedDelivery"]?.stringValue, !from.isEmpty,
       let to = dict["effectiveDelivery"]?.stringValue, !to.isEmpty {
        return t("taskEventDeliveryGuardrail", ["from": from, "to": to])
    }
    if kind == "worktree_takeover", let branch = dict["branch"]?.stringValue, !branch.isEmpty {
        return t("taskEventWorktreeTakeover", ["branch": branch])
    }
    if let msg = (dict["message"]?.stringValue ?? dict["warning"]?.stringValue)?.trimmingCharacters(in: .whitespacesAndNewlines), !msg.isEmpty {
        return "\(t("taskEventNotice", [:])): \(msg)"
    }
    return t("taskEventNotice", [:])
}

func applyContextRotationToSession(session: SessionRecord?, rotation rot: ContextRotationRecord?) -> SessionRecord? {
    guard let rot else { return session }
    let explicitId = (session?.id ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    let curId = explicitId.isEmpty ? (session?.sessionId ?? "").trimmingCharacters(in: .whitespacesAndNewlines) : explicitId
    let oldId = (rot.oldSessionId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    let newId = (rot.newSessionId ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    if !explicitId.isEmpty && !oldId.isEmpty && curId != oldId && (newId.isEmpty || curId != newId) {
        return session
    }
    let reason = rot.reason.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let actual = rot.actualFirstTurnContextTokens
    let est = rot.estSeedTokens
    let switchedSession = !newId.isEmpty && newId != oldId
    if switchedSession && curId == newId && actual <= 0 && (session?.lastContextTokens ?? 0) > 0 {
        return session
    }
    if actual > 0 {
        var next = session ?? SessionRecord()
        next.id = !newId.isEmpty ? newId : (session?.id ?? (oldId.isEmpty ? nil : oldId))
        next.sessionId = !newId.isEmpty ? newId : (session?.sessionId ?? (oldId.isEmpty ? nil : oldId))
        if switchedSession { next.turnCount = 1 }
        next.lastContextTokens = actual
        next.lastCacheTouchAt = nil
        return next
    }
    if reason == "auto_compact" {
        guard var next = session else { return nil }
        next.lastContextTokens = 0
        next.lastCacheTouchAt = nil
        return next
    }
    if reason != "manual" && est > 0 {
        var next = session ?? SessionRecord()
        if !newId.isEmpty {
            next.id = newId
            next.sessionId = newId
        }
        if switchedSession { next.turnCount = 0 }
        next.lastContextTokens = est
        next.lastCacheTouchAt = nil
        return next
    }
    if switchedSession {
        var next = session ?? SessionRecord()
        next.id = newId
        next.sessionId = newId
        next.turnCount = 0
        next.lastContextTokens = 0
        next.lastCacheTouchAt = nil
        return next
    }
    return nil
}
