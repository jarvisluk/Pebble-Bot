import Foundation

enum AppleDistributionChannel: String, Equatable, Sendable {
    case appStore
    case testFlight
    case sideload
    case macOS
}

enum StoreKitAppEnvironment: String, Equatable, Sendable {
    case production
    case sandbox
    case xcode
}

struct ClientUpdateAction: Equatable, Sendable {
    let url: URL
    let buttonKey: String
}

let platformAppStoreID = "6847233705"
let platformAppStoreURL = URL(string: "https://apps.apple.com/app/id6847233705")!
let platformAppStoreLookupURL = URL(string: "https://itunes.apple.com/lookup?id=6847233705")!
let platformGitHubReleasesURL = URL(string: "https://github.com/jarvisluk/Pebble-Bot/releases/latest")!

func resolveAppleDistributionChannel(
    isMacOS: Bool,
    isSimulator: Bool,
    isDebug: Bool,
    hasEmbeddedMobileProvision: Bool,
    appTransactionEnvironment: StoreKitAppEnvironment?,
    receiptLastPathComponent: String?
) -> AppleDistributionChannel {
    if isMacOS { return .macOS }
    if isSimulator || isDebug || hasEmbeddedMobileProvision {
        return .sideload
    }
    if let env = appTransactionEnvironment {
        switch env {
        case .production: return .appStore
        case .sandbox: return .testFlight
        case .xcode: return .sideload
        }
    }
    if receiptLastPathComponent == "sandboxReceipt" {
        return .testFlight
    }
    return .appStore
}

func platformClientUpdateAction(for channel: AppleDistributionChannel) -> ClientUpdateAction? {
    switch channel {
    case .appStore:
        return ClientUpdateAction(url: platformAppStoreURL, buttonKey: "clientUpdateAppStoreBtn")
    case .macOS:
        return ClientUpdateAction(url: platformGitHubReleasesURL, buttonKey: "clientUpdateDownloadBtn")
    case .testFlight, .sideload:
        return nil
    }
}

func isSemVerNewer(_ candidate: String, than current: String) -> Bool {
    func parse(_ raw: String) -> (Int, Int, Int, [String])? {
        var s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if s.hasPrefix("v") || s.hasPrefix("V") { s.removeFirst() }
        if s.isEmpty { return nil }
        if let plus = s.firstIndex(of: "+") { s = String(s[..<plus]) }
        let core: String
        let pre: [String]
        if let dash = s.firstIndex(of: "-") {
            core = String(s[..<dash])
            let p = String(s[s.index(after: dash)...])
            if p.isEmpty { return nil }
            pre = p.split(separator: ".", omittingEmptySubsequences: false).map(String.init)
            if pre.contains(where: { $0.isEmpty }) { return nil }
        } else {
            core = s
            pre = []
        }
        let nums = core.split(separator: ".", omittingEmptySubsequences: false)
        guard nums.count == 2 || nums.count == 3,
              let maj = Int(nums[0]), let min = Int(nums[1]),
              let pat = nums.count == 3 ? Int(nums[2]) : 0,
              maj >= 0, min >= 0, pat >= 0 else { return nil }
        return (maj, min, pat, pre)
    }
    guard let a = parse(candidate), let b = parse(current) else { return false }
    if a.0 != b.0 { return a.0 > b.0 }
    if a.1 != b.1 { return a.1 > b.1 }
    if a.2 != b.2 { return a.2 > b.2 }
    if a.3.isEmpty && b.3.isEmpty { return false }
    if a.3.isEmpty != b.3.isEmpty { return a.3.isEmpty }
    let limit = min(a.3.count, b.3.count)
    for i in 0..<limit {
        let ai = a.3[i], bi = b.3[i]
        if ai == bi { continue }
        let an = Int(ai), bn = Int(bi)
        switch (an, bn) {
        case let (x?, y?): return x > y
        case (_?, nil): return false
        case (nil, _?): return true
        default: return ai > bi
        }
    }
    return a.3.count > b.3.count
}

func publishedReleaseVersion(from latest: UpdateReleaseInfo?) -> String {
    guard let latest, latest.yanked != true else { return "" }
    let tag = latest.tag.trimmingCharacters(in: .whitespacesAndNewlines)
    guard tag.hasPrefix("v") || tag.hasPrefix("V") else { return "" }
    let ver = latest.version.trimmingCharacters(in: .whitespacesAndNewlines)
    if !ver.isEmpty { return ver }
    return String(tag.dropFirst()).trimmingCharacters(in: .whitespacesAndNewlines)
}

enum AppStoreLookupOutcome: Equatable, Sendable {
    case published(String)
    case notPublished
    case failed
}

enum AppStoreVersionLookup {
    static let cacheTTL: TimeInterval = 6 * 3600
    static let errorRetryCooldown: TimeInterval = 10 * 60
    static let cacheVersionKey = "pebble.appStoreLookup.version"
    static let cacheFetchedAtKey = "pebble.appStoreLookup.fetchedAt"

    private struct LookupResponse: Decodable {
        struct Item: Decodable {
            let version: String?
        }
        let resultCount: Int?
        let results: [Item]?
    }

    static func parseLookupResponse(from data: Data) -> AppStoreLookupOutcome {
        guard !data.isEmpty,
              let decoded = try? JSONDecoder().decode(LookupResponse.self, from: data) else {
            return .failed
        }
        let items = decoded.results ?? []
        let count = decoded.resultCount ?? items.count
        guard count > 0 else { return .notPublished }
        guard let rawVer = items.first?.version?.trimmingCharacters(in: .whitespacesAndNewlines),
              !rawVer.isEmpty else {
            return .notPublished
        }
        return .published(rawVer)
    }

    static func cachedOutcome(
        defaults: UserDefaults = .standard,
        now: Date = Date(),
        ttl: TimeInterval = cacheTTL
    ) -> AppStoreLookupOutcome? {
        let fetchedAt = defaults.double(forKey: cacheFetchedAtKey)
        guard fetchedAt > 0 else { return nil }
        let age = now.timeIntervalSince1970 - fetchedAt
        guard age >= 0, age < ttl else { return nil }
        let ver = (defaults.string(forKey: cacheVersionKey) ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return ver.isEmpty ? .notPublished : .published(ver)
    }

    static func saveCache(
        outcome: AppStoreLookupOutcome,
        defaults: UserDefaults = .standard,
        now: Date = Date()
    ) {
        switch outcome {
        case .published(let ver):
            defaults.set(ver, forKey: cacheVersionKey)
            defaults.set(now.timeIntervalSince1970, forKey: cacheFetchedAtKey)
        case .notPublished:
            defaults.set("", forKey: cacheVersionKey)
            defaults.set(now.timeIntervalSince1970, forKey: cacheFetchedAtKey)
        case .failed:
            break
        }
    }

    @Sendable static func defaultFetch(_ url: URL) async throws -> (Data, Int) {
        var req = URLRequest(url: url, cachePolicy: .reloadIgnoringLocalCacheData, timeoutInterval: 10)
        req.setValue("application/json", forHTTPHeaderField: "Accept")
        let (data, resp) = try await URLSession.shared.data(for: req)
        let status = (resp as? HTTPURLResponse)?.statusCode ?? 0
        return (data, status)
    }

    static func fetchPublishedVersion(
        lookupURL: URL = platformAppStoreLookupURL,
        defaults: UserDefaults? = .standard,
        now: Date = Date(),
        ttl: TimeInterval = cacheTTL,
        force: Bool = false,
        fetcher: @Sendable (URL) async throws -> (Data, Int) = defaultFetch
    ) async -> AppStoreLookupOutcome {
        if !force, let defaults, let cached = cachedOutcome(defaults: defaults, now: now, ttl: ttl) {
            return cached
        }
        do {
            let (data, statusCode) = try await fetcher(lookupURL)
            guard statusCode == 200 else { return .failed }
            let outcome = parseLookupResponse(from: data)
            if let defaults, outcome != .failed {
                saveCache(outcome: outcome, defaults: defaults, now: now)
            }
            return outcome
        } catch {
            return .failed
        }
    }
}

enum ClientCompatBannerReason: Equatable, Sendable {
    case none
    case hardCompatGate(minVersion: String)
    case protocolUpgradeRequired
    case softCompatGate(minVersion: String)
    case clientUpdateAvailable(version: String)
    case protocolNewerOnServer
    case protocolOlderOnServer
}

struct ClientUpdateEvaluation: Equatable, Sendable {
    let requiredMinClientVersion: String
    let isClientHardGatedByUpdate: Bool
    let isClientUpgradeRequired: Bool
    let clientUpdateTargetVersion: String
    let isClientOutdated: Bool
    let showCompatBanner: Bool
    let bannerReason: ClientCompatBannerReason
    let action: ClientUpdateAction?
}

enum ClientUpdatePolicy {
    static func evaluate(
        channel: AppleDistributionChannel,
        currentVersion: String,
        clientProtocol: Int = ClientProtocol.current,
        serverInfo: ServerInfo?,
        updateStatus: UpdateStatus?,
        appStorePublishedVersion: String?,
        dismissedCompatProto: Int = 0,
        dismissedCompatClientVer: String = ""
    ) -> ClientUpdateEvaluation {
        let curVer = currentVersion.trimmingCharacters(in: .whitespacesAndNewlines)
        let latest = updateStatus?.latest
        let publishedVer = publishedReleaseVersion(from: latest)
        let rawMinVer = (latest?.compat?.minClientVersion ?? latest?.minClientVersion ?? "")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        let requiredMinVer = (latest?.yanked == true) ? "" : rawMinVer
        let minNewer = !requiredMinVer.isEmpty && isSemVerNewer(requiredMinVer, than: curVer)
        let isHardGate = minNewer && (latest?.compat?.hardGate == true)
        let isProtoUpgradeReq = (serverInfo?.minClientProtocol ?? 1) > clientProtocol
        let isUpgradeReq = isProtoUpgradeReq || isHardGate

        let targetVer: String = {
            if isHardGate { return requiredMinVer }
            switch channel {
            case .appStore:
                if let storeVer = appStorePublishedVersion?.trimmingCharacters(in: .whitespacesAndNewlines),
                   !storeVer.isEmpty,
                   isSemVerNewer(storeVer, than: curVer) {
                    return storeVer
                }
                return ""
            case .testFlight, .macOS:
                if !publishedVer.isEmpty && isSemVerNewer(publishedVer, than: curVer) {
                    return publishedVer
                }
                if minNewer { return requiredMinVer }
                return ""
            case .sideload:
                return ""
            }
        }()

        let serverProto = serverInfo?.protocolVersion ?? 0
        let isProtoNewerOnServer = serverProto > clientProtocol
        let isProtoOlderOnServer = serverProto > 0 && serverProto < clientProtocol
        let isOutdated = isUpgradeReq || isProtoNewerOnServer || !targetVer.isEmpty
        let action = platformClientUpdateAction(for: channel)

        let (showBanner, reason): (Bool, ClientCompatBannerReason) = {
            if isHardGate {
                return (true, .hardCompatGate(minVersion: requiredMinVer))
            }
            if isProtoUpgradeReq {
                return (true, .protocolUpgradeRequired)
            }
            if channel == .sideload {
                return (false, .none)
            }
            if !targetVer.isEmpty {
                let r: ClientCompatBannerReason = (channel != .appStore && minNewer)
                    ? .softCompatGate(minVersion: requiredMinVer)
                    : .clientUpdateAvailable(version: targetVer)
                return (dismissedCompatClientVer != targetVer, r)
            }
            if isProtoNewerOnServer {
                return (dismissedCompatProto != serverProto, .protocolNewerOnServer)
            }
            if isProtoOlderOnServer {
                return (dismissedCompatProto != serverProto, .protocolOlderOnServer)
            }
            return (false, .none)
        }()

        return ClientUpdateEvaluation(
            requiredMinClientVersion: requiredMinVer,
            isClientHardGatedByUpdate: isHardGate,
            isClientUpgradeRequired: isUpgradeReq,
            clientUpdateTargetVersion: targetVer,
            isClientOutdated: isOutdated,
            showCompatBanner: showBanner,
            bannerReason: reason,
            action: action
        )
    }
}
