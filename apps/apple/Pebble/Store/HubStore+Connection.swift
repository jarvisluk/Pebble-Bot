import Foundation
#if canImport(UIKit)
import UIKit
#endif
extension HubStore {
    static let meshHintTTL: TimeInterval = ProfileRouteHintsStore.defaultTTL
    private func routeHintsRecord(for profile: ServerProfile, now: TimeInterval = Date().timeIntervalSince1970) -> ProfileRouteHintRecord? {
        guard !ephemeralPrefs, !profile.id.isEmpty else { return nil }
        let primaryClean = normalizeAddress(profile.address).cleanAddress
        return ProfileRouteHintsStore.shared.load(
            profileId: profile.id,
            legacyHintKey: profileDirectHintKey(profile),
            legacyDirectKey: primaryClean,
            now: now
        )
    }
    private func meshEntryHints(for profile: ServerProfile, now: TimeInterval = Date().timeIntervalSince1970) -> [String] {
        guard !ephemeralPrefs, !profile.id.isEmpty else { return [] }
        let primaryClean = normalizeAddress(profile.address).cleanAddress
        return ProfileRouteHintsStore.shared.orderedMeshLinks(
            profileId: profile.id,
            legacyHintKey: profileDirectHintKey(profile),
            legacyDirectKey: primaryClean,
            now: now
        )
    }
    private func demotePeerRouteHint(matchingPeerShortID rawShortID: String, for profile: ServerProfile) {
        guard !ephemeralPrefs, !profile.id.isEmpty else { return }
        ProfileRouteHintsStore.shared.demotePeer(profileId: profile.id, peerId: rawShortID)
    }
    nonisolated static func extractUnauthorizedPeerShortID(from error: Error) -> String? {
        if let he = error as? HubError {
            if let pid = he.peerId?.trimmingCharacters(in: .whitespacesAndNewlines), !pid.isEmpty {
                return pid.lowercased()
            }
        }
        // legacy-compat: older libbothub FFI without structured peerId
        let msg = ((error as? HubError)?.message ?? error.localizedDescription).lowercased()
        guard msg.contains("race health probe unauthorized status 401")
                || msg.contains("race health probe unauthorized status 403"),
              let range = msg.range(of: "from peer:") else {
            return nil
        }
        let rest = msg[range.upperBound...]
        let end = rest.firstIndex { !$0.isLetter && !$0.isNumber } ?? rest.endIndex
        let id = String(rest[..<end]).trimmingCharacters(in: .whitespacesAndNewlines)
        return id.isEmpty ? nil : id
    }
    nonisolated static func isSiblingPeerUnauthorizedError(_ error: Error, primaryAddress: String) -> Bool {
        if let he = error as? HubError {
            if he.isPeerTokenMismatch { return true }
            if he.code == HubError.codeAuthRevoked { return false }
        }
        guard (error as? HubError)?.unauthorized == true,
              let offendingShortID = extractUnauthorizedPeerShortID(from: error)?.lowercased(),
              !offendingShortID.isEmpty,
              let primaryPeerID = PebbleMeshURL.extractPeerID(primaryAddress)?.lowercased(),
              !primaryPeerID.isEmpty else {
            return false
        }
        return !primaryPeerID.hasPrefix(offendingShortID) && !offendingShortID.hasPrefix(primaryPeerID)
    }
    func saveMeshEntryHints(_ links: [String]?, fallbackDirect: String?, for profile: ServerProfile, verifiedCanonicalMesh: Bool = false) {
        guard !ephemeralPrefs, !profile.id.isEmpty else { return }
        let canonLinks = (links ?? []).compactMap { raw -> String? in
            let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            return PebbleMeshURL.isAnyMesh(s) ? PebbleMeshURL.canonicalize(s) : nil
        }
        let canonDirect: String? = {
            guard let d = fallbackDirect?.trimmingCharacters(in: .whitespacesAndNewlines), PebbleMeshURL.isAnyMesh(d) else { return nil }
            return PebbleMeshURL.canonicalize(d)
        }()
        ProfileRouteHintsStore.shared.saveMeshHints(
            profileId: profile.id,
            links: canonLinks,
            directMeshLink: canonDirect
        )
        upgradeLegacyServerAddressIfNeeded(meshEntryLinks: links, directMeshLink: fallbackDirect, for: profile, verifiedCanonicalMesh: verifiedCanonicalMesh)
    }
    /// Selects the canonical `pebble://mesh/...` URL to auto-upgrade a legacy `tailcat://` or
    /// bare `mesh://` saved server address on connect without losing WAN reachability.
    static func preferredUpgradedMeshAddress(
        currentAddress: String,
        meshEntryLinks: [String]?,
        directMeshLink: String?
    ) -> String? {
        PebbleMeshURL.preferredUpgradedAddress(
            currentAddress: currentAddress,
            meshEntryLinks: meshEntryLinks,
            directMeshLink: directMeshLink
        )
    }
    private func upgradeLegacyServerAddressIfNeeded(meshEntryLinks: [String]?, directMeshLink: String?, for profile: ServerProfile, verifiedCanonicalMesh: Bool = false) {
        guard !ephemeralPrefs, ephemeralServer?.id != profile.id else { return }
        guard verifiedCanonicalMesh else { return }
        guard let upgraded = Self.preferredUpgradedMeshAddress(
            currentAddress: profile.address,
            meshEntryLinks: meshEntryLinks,
            directMeshLink: directMeshLink
        ) else { return }
        guard let i = servers.firstIndex(where: { $0.id == profile.id }) else { return }
        guard PebbleMeshURL.isLegacyPrefix(servers[i].address) else { return }
        servers[i].address = upgraded
        persistServers()
    }
    private func promoteMeshEntryHint(_ matchedLink: String, for profile: ServerProfile) {
        guard !ephemeralPrefs, !profile.id.isEmpty else { return }
        let clean = matchedLink.trimmingCharacters(in: .whitespacesAndNewlines)
        guard PebbleMeshURL.isAnyMesh(clean) else { return }
        ProfileRouteHintsStore.shared.promoteMeshLink(profileId: profile.id, matchedLink: PebbleMeshURL.canonicalize(clean))
    }
    private func hasDualPathMeshLink(_ cleanAddress: String) -> Bool {
        guard PebbleMeshURL.isAnyMesh(cleanAddress) else { return false }
        let lower = cleanAddress.lowercased()
        return lower.contains("tailcat=") || lower.contains("relay=") || lower.contains("addr=")
    }
    nonisolated static func legacyMeshFallbackCandidates(from candidates: [(link: String, token: String)]) -> [(link: String, token: String)] {
        var changed = false
        let out: [(link: String, token: String)] = candidates.map { item in
            guard PebbleMeshURL.isCanonicalMesh(item.link),
                  let rest = PebbleMeshURL.stripMeshPrefix(item.link) else {
                return item
            }
            changed = true
            return (PebbleMeshURL.legacyMeshPrefix + rest, item.token)
        }
        return changed ? out : []
    }
    nonisolated static func legacyMeshFallbackLink(_ link: String) -> String? {
        guard PebbleMeshURL.isCanonicalMesh(link),
              let rest = PebbleMeshURL.stripMeshPrefix(link) else {
            return nil
        }
        return PebbleMeshURL.legacyMeshPrefix + rest
    }
    nonisolated static func isNoValidTunnelCandidatesError(_ error: Error) -> Bool {
        guard let e = error as? HubError else { return false }
        return e.message.lowercased().contains("no valid tunnel race candidates")
    }
    nonisolated static func isRetryableTransientTunnelError(_ error: Error) -> Bool {
        if let he = error as? HubError {
            if he.isAuthRevoked { return false }
            if he.isTunnelTransient || he.isPeerTokenMismatch { return true }
        }
        if error is CancellationError { return false }
        let msg = ((error as? HubError)?.message ?? error.localizedDescription).lowercased()
        return msg.contains("tailcat dial udp")
            || msg.contains("context deadline exceeded")
            || msg.contains("host health probe timed out")
            || msg.contains("connection reset by peer")
            || msg.contains("broken pipe")
            || msg.contains("unexpected eof")
    }
    private func buildRaceCandidates(
        profile: ServerProfile,
        fallbackCandidates: [(String, String)],
        includeDirectHint: Bool = true,
        extraMeshLinks: [String] = []
    ) -> [(link: String, token: String)] {
        var out: [(link: String, token: String)] = []
        var seen: [String: Int] = [:]
        func addCandidate(_ rawAddr: String, token: String, isExplicitToken: Bool) {
            let norm = normalizeAddress(rawAddr)
            guard !norm.cleanAddress.isEmpty, (norm.isMesh || norm.isTailcat || norm.isTailscale) else { return }
            let trimmedToken = token.trimmingCharacters(in: .whitespacesAndNewlines)
            let normToken = norm.token.trimmingCharacters(in: .whitespacesAndNewlines)
            let effectiveTok = trimmedToken.isEmpty ? (normToken.isEmpty ? profile.token : normToken) : trimmedToken
            let hasExplicit = isExplicitToken && (!trimmedToken.isEmpty || !normToken.isEmpty)
            if let idx = seen[norm.cleanAddress] {
                if hasExplicit && out[idx].token != effectiveTok {
                    out[idx].token = effectiveTok
                }
                return
            }
            seen[norm.cleanAddress] = out.count
            out.append((norm.cleanAddress, effectiveTok))
        }
        for link in extraMeshLinks {
            addCandidate(link, token: profile.token, isExplicitToken: false)
        }
        for link in meshEntryHints(for: profile) {
            addCandidate(link, token: profile.token, isExplicitToken: false)
        }
        if includeDirectHint, let d = routeHintsRecord(for: profile)?.directMeshLink {
            addCandidate(d, token: profile.token, isExplicitToken: false)
        }
        if platformSupportsEmbeddedTailscale && (tsBound || mobileTailscale?.state == "running"),
           let tsLink = routeHintsRecord(for: profile)?.tailscaleLink,
           !tsLink.isEmpty {
            addCandidate(tsLink, token: profile.token, isExplicitToken: false)
        }
        addCandidate(profile.address, token: profile.token, isExplicitToken: !profile.token.isEmpty)
        for item in fallbackCandidates {
            let tok = item.1.trimmingCharacters(in: .whitespacesAndNewlines)
            addCandidate(item.0, token: tok.isEmpty ? profile.token : tok, isExplicitToken: !tok.isEmpty)
        }
        return out
    }
    func saveHostTailscaleHint(_ status: HostTailscaleStatus?, for profile: ServerProfile?) {
        guard !ephemeralPrefs, let pid = profile?.id, !pid.isEmpty, let status else { return }
        if status.state == "running", let link = status.link, link.lowercased().hasPrefix("tailscale://") {
            ProfileRouteHintsStore.shared.saveTailscaleLink(profileId: pid, link: link)
        } else if status.state == "not_installed" || status.state == "disabled" || status.state == "stopped" {
            ProfileRouteHintsStore.shared.saveTailscaleLink(profileId: pid, link: nil)
        }
    }
    private func isTailscaleHTTPEndpoint(_ rawURL: String) -> Bool {
        guard let u = URL(string: rawURL), let host = u.host?.lowercased(), !host.isEmpty else { return false }
        if host.hasSuffix(".ts.net") { return true }
        let parts = host.split(separator: ".")
        if parts.count == 4, let b0 = Int(parts[0]), let b1 = Int(parts[1]), b0 == 100, (64...127).contains(b1) {
            return true
        }
        return false
    }
    private func isPrivateLANHTTPAddress(_ cleanAddress: String) -> Bool {
        guard let u = URL(string: cleanAddress),
              let scheme = u.scheme?.lowercased(), scheme == "http",
              let host = u.host?.lowercased(), !host.isEmpty else { return false }
        if host.hasSuffix(".local") { return true }
        if host.hasPrefix("192.168.") || host.hasPrefix("10.") { return true }
        if host.hasPrefix("172.") {
            let parts = host.split(separator: ".")
            if parts.count == 4, let b1 = Int(parts[1]), (16...31).contains(b1) { return true }
        }
        return false
    }
    private func profileDirectHintKey(_ profile: ServerProfile) -> String {
        let primary = normalizeAddress(profile.address).cleanAddress
        guard !profile.id.isEmpty, !primary.isEmpty else { return "" }
        return "profile:\(profile.id)|\(primary)"
    }
    private func saveDirectMeshHint(_ directLink: String?, for profile: ServerProfile, endpointAddress: String, isPrimaryOrStandby: Bool) {
        guard !ephemeralPrefs, !profile.id.isEmpty else { return }
        let clean = (directLink ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        guard PebbleMeshURL.isAnyMesh(clean) else { return }
        ProfileRouteHintsStore.shared.saveMeshHints(
            profileId: profile.id,
            links: nil,
            directMeshLink: PebbleMeshURL.canonicalize(clean)
        )
    }
    private struct RacedEndpointWinner: @unchecked Sendable {
        let norm: NormalizedAddress
        let url: String
        let token: String
        let isStandby: Bool
        let usesTunnel: Bool
        let matchedLink: String
        let data: BotsResp
        let boot: BootstrapResp?
        let routeEndpoint: String
    }

    private func fetchBootstrapSnapshotForRace(
        base: String,
        token: String,
        activeBot: String?,
        etag: String,
        afterId: String,
        timeout: TimeInterval
    ) async throws -> (BotsResp, BootstrapResp?) {
        let client = APIClient(base: base, token: token)
        do {
            let res = try await client.fetchBootstrapConditional(
                activeBot: activeBot,
                messagesLimit: 200,
                activeBotEtag: etag,
                activeBotAfterId: afterId,
                ifNoneMatch: "",
                timeout: timeout
            )
            switch res {
            case .modified(let boot, _):
                return (BotsResp(bots: boot.bots, server: boot.server, botPreviewsIncluded: boot.botPreviewsIncluded), boot)
            case .notModified:
                let d: BotsResp = try await client.call("/api/bots", timeout: timeout)
                return (d, nil)
            }
        } catch let e as HubError where e.isUnsupportedCapability {
            let d: BotsResp = try await client.call("/api/bots", timeout: timeout)
            return (d, nil)
        }
    }

    private func appendDirectTimeout(_ meshLink: String, ms: Int) -> String {
        meshLink.contains("?") ? "\(meshLink)&directTimeoutMs=\(ms)" : "\(meshLink)?directTimeoutMs=\(ms)"
    }
    func connectProfile(_ profile: ServerProfile, reusedTunnel: (url: String, matchedLink: String)? = nil, inlineBootstrap: BootstrapResp? = nil, silent: Bool = false, allowTransientRetry: Bool = true) async {
        let connectStartedAt = CFAbsoluteTimeGetCurrent()
        let targetScope: String? = (ephemeralPrefs || ephemeralServer != nil) ? nil : "profile:\(profile.id)"
        ClientDiagnosticsLogger.shared.log(
            "info",
            category: "conn",
            "connect start: \(profile.label)",
            fields: [
                "silent": silent ? "true" : "false",
                "reusedTunnel": reusedTunnel != nil ? "true" : "false",
                "hasToken": profile.token.isEmpty ? "false" : "true",
            ]
        )
        let keepConnectedDuringRace = silent && connState == .connected && !bots.isEmpty && targetScope == activeCacheScope
        connSeq += 1; let seq = connSeq; cancelAllMessageRetries(); stream.stop(); desktopStream.stopNow(); desktopStream.clearFallbackCache(); online = false; usingStandby = false
        if targetScope != activeCacheScope { composerPredEpochs.removeAll(keepingCapacity: false); resetComposerPredictionTriggerState(); cancelAllPersistTasks(); resetInMemoryOutbox(); derivedCache.resetAll(); bots = []; msgs = [:]; liveMessageIds = [:]; messageSyncSeq = [:]; loadingMessageBots = []; last = [:]; hydratedMessageBots = []; syncedMessageBots = []; messageGapBots = []; messageEtags = [:]; unread = [:]; routines = [:]; pinnedArtifacts = [:]; tasks = [:]; wakeupsByTarget = [:]; taskUnsequencedToolTick = [:]; taskFetchedMaxSeq = [:]; clearPendingStreamChunks(); clearAllBotLiveChannels(); clearAllTaskLiveChannels(includeEvents: true); expandedLiveTurnIds = []; expandedAgentReplyIds = []; expandedBubbleIds = []; ripples = [:]; ripplePosts = [:]; rippleEventSeq = [:]; activeCacheScope = targetScope; if let targetScope { prehydrateCachedScope(targetScope) } }
        var silentGraceTask: Task<Void, Never>? = nil
        if keepConnectedDuringRace {
            connError = ""
            let primaryNormForGrace = normalizeAddress(profile.address)
            let isMeshOrTunnel = isTailcat || isTailscale || primaryNormForGrace.isMesh || primaryNormForGrace.isTailcat || primaryNormForGrace.isTailscale
            let graceMs = ConnectionBannerPolicy.silentReconnectGraceMilliseconds(isMeshOrTailcat: isMeshOrTunnel)
            silentGraceTask = Task { @MainActor [weak self] in
                try? await Task.sleep(for: .milliseconds(graceMs))
                guard let self, !Task.isCancelled, self.connSeq == seq else { return }
                if self.connState == .connected && !self.online {
                    self.connState = .connecting
                }
            }
        } else {
            connState = .connecting; connError = ""; serverInfo = nil; clusterActiveHostId = ""; desktopClientSameHost = nil; unsupportedCaps = []; dismissedCompatProto = 0; updateStatus = nil; updateChecking = false; localEmbedStatus = nil; meshStatus = nil; clusterStatus = nil
        }
        defer { silentGraceTask?.cancel() }
        if let reused = reusedTunnel, !reused.url.isEmpty, !profile.token.isEmpty {
            do {
                let (data, boot, msgSnapshot): (BotsResp, BootstrapResp?, BootstrapMessageFetchSnapshot?)
                if let inline = inlineBootstrap {
                    data = BotsResp(bots: inline.bots, server: inline.server, botPreviewsIncluded: inline.botPreviewsIncluded)
                    boot = inline
                    msgSnapshot = nil
                } else {
                    let client = APIClient(base: reused.url, token: profile.token)
                    (data, boot, msgSnapshot) = try await fetchBootstrapOrBots(client: client, targetScope: targetScope, timeout: 12)
                }
                guard seq == connSeq else { return }
                let matchedNorm = normalizeAddress(reused.matchedLink.isEmpty ? profile.address : reused.matchedLink)
                if let learnedDirect = boot?.directMeshLink, !learnedDirect.isEmpty {
                    saveDirectMeshHint(learnedDirect, for: profile, endpointAddress: matchedNorm.cleanAddress, isPrimaryOrStandby: true)
                }
                saveMeshEntryHints(boot?.meshEntryLinks, fallbackDirect: boot?.directMeshLink, for: profile)
                await finishConnectedProfile(profile: profile, norm: matchedNorm, url: reused.url, tok: profile.token, isStandby: false, data: data, boot: boot, messageFetchSnapshot: msgSnapshot, nextScope: targetScope, seq: seq, connectStartedAt: connectStartedAt)
                return
            } catch {
                guard seq == connSeq else { return }
                if (error as? HubError)?.unauthorized == true {
                    ClientDiagnosticsLogger.shared.log("warn", category: "conn", "reused tunnel returned 401, falling through to full race")
                }
            }
        }
        var candidates: [(String, String)] = []; let sbAddr = (profile.standbyAddress ?? "").trimmingCharacters(in: .whitespacesAndNewlines); if !sbAddr.isEmpty { candidates.append((sbAddr, profile.standbyToken ?? "")) }
        for fb in (profile.fallbackHosts ?? []) { let addr = fb.address.trimmingCharacters(in: .whitespacesAndNewlines); if !addr.isEmpty && addr != sbAddr { candidates.append((addr, fb.token ?? "")) } }

        // Unified multi-tier Happy Eyeballs parallel race:
        // Tier 0 (0ms): last-known-good cached route winner for this profile
        // Tier 1 (0ms / 25ms): all private LAN HTTP endpoints + cached Bonjour LAN mesh peers + direct LAN mesh QUIC
        // Tier 2 (60ms stagger / immediate early-advance): WAN HTTP endpoints + full mesh/relay/tailcat/tailscale tunnel race
        let primaryNorm = normalizeAddress(profile.address)
        let isTunnelPrimary = primaryNorm.isMesh || primaryNorm.isTailcat || primaryNorm.isTailscale
        let cachedRoute = routeHintsRecord(for: profile)?.winner
        let activeBot = activeChat.flatMap { $0.isEmpty ? nil : $0 }
        let sameCachedScope = targetScope != nil && targetScope == activeCacheScope
        let hasSyncGap = activeBot.map { messageGapBots.contains($0) } ?? false
        let msgEtag = (activeBot != nil && sameCachedScope && !hasSyncGap) ? (messageEtags[activeBot!] ?? "") : ""
        let msgAfterId = activeBot.map { bid in
            sameCachedScope
                ? resolveMessageDeltaAfterId(etag: msgEtag, isHydrated: hydratedMessageBots.contains(bid), hasSyncGap: hasSyncGap, messages: msgs[bid] ?? [])
                : ""
        } ?? ""
        let raceMsgSnapshot = captureBootstrapMessageFetchSnapshot(for: activeBot)

        let baseRaceCandidates = buildRaceCandidates(profile: profile, fallbackCandidates: candidates)
        let allKnownAddrs = [profile.address] + candidates.map(\.0) + baseRaceCandidates.map(\.link)
        let cachedLanPeers = ephemeralPrefs ? [] : LANDiscoveryBrowser.cachedPeersSnapshot()
        let bonjourLANURLs = LANDiscoveryBrowser.matchingLANURLs(
            forProfileAddresses: allKnownAddrs,
            cachedPeers: cachedLanPeers
        )
        let bonjourLANMeshLinks = LANDiscoveryBrowser.matchingLANMeshLinks(
            forProfileAddresses: allKnownAddrs,
            cachedPeers: cachedLanPeers
        )
        let raceCandidates: [(link: String, token: String)] = {
            guard !bonjourLANMeshLinks.isEmpty else { return baseRaceCandidates }
            var merged: [(link: String, token: String)] = []
            merged.reserveCapacity(bonjourLANMeshLinks.count + baseRaceCandidates.count)
            var seen: [String: Int] = [:]
            seen.reserveCapacity(bonjourLANMeshLinks.count + baseRaceCandidates.count)
            for link in bonjourLANMeshLinks {
                let norm = normalizeAddress(link)
                guard !norm.cleanAddress.isEmpty, (norm.isMesh || norm.isTailcat || norm.isTailscale) else { continue }
                let trimmedTok = norm.token.trimmingCharacters(in: .whitespacesAndNewlines)
                let effTok = trimmedTok.isEmpty ? profile.token : trimmedTok
                if seen[norm.cleanAddress] == nil {
                    seen[norm.cleanAddress] = merged.count
                    merged.append((norm.cleanAddress, effTok))
                }
            }
            for item in baseRaceCandidates {
                if let idx = seen[item.link] {
                    if !item.token.isEmpty && merged[idx].token == profile.token && item.token != profile.token {
                        merged[idx].token = item.token
                    }
                } else {
                    seen[item.link] = merged.count
                    merged.append(item)
                }
            }
            return merged
        }()

        var mixedCandidates: [PebbleEndpointRaceCandidate<RacedEndpointWinner>] = []
        var seenHTTP = Set<String>()
        var privateLanCandidateIDs = Set<String>()

        func appendHTTPCandidate(id: String, rawAddr: String, rawToken: String, isStandby: Bool, forceCachedPriority: Bool = false) {
            let norm = normalizeAddress(rawAddr)
            guard !norm.cleanAddress.isEmpty, !(norm.isMesh || norm.isTailcat || norm.isTailscale) else { return }
            let dedupKey = norm.cleanAddress.lowercased()
            guard seenHTTP.insert(dedupKey).inserted else { return }
            let isLan = isPrivateLANHTTPAddress(norm.cleanAddress)
            if isLan {
                privateLanCandidateIDs.insert(id)
            }
            let priority: PebbleEndpointRacePriority = forceCachedPriority
                ? .cachedWinner
                : (isLan ? .lanDirect : .remoteFallback)
            let effTok = rawToken.isEmpty ? (norm.token.isEmpty ? profile.token : norm.token) : rawToken
            let probeTimeout: TimeInterval = isLan ? PebbleEndpointRacer.defaultLanProbeTimeoutSec : 10
            mixedCandidates.append(
                PebbleEndpointRaceCandidate(id: id, priority: priority) {
                    let (data, boot) = try await self.fetchBootstrapSnapshotForRace(
                        base: norm.cleanAddress,
                        token: effTok,
                        activeBot: activeBot,
                        etag: msgEtag,
                        afterId: msgAfterId,
                        timeout: probeTimeout
                    )
                    return RacedEndpointWinner(
                        norm: norm,
                        url: norm.cleanAddress,
                        token: effTok,
                        isStandby: isStandby,
                        usesTunnel: false,
                        matchedLink: "",
                        data: data,
                        boot: boot,
                        routeEndpoint: norm.cleanAddress
                    )
                }
            )
        }

        // Tier 0: cached last-winning HTTP route gets instant 0ms head-start.
        if let cachedRoute, !cachedRoute.isTunnel, !cachedRoute.endpoint.isEmpty {
            appendHTTPCandidate(
                id: "cached:\(cachedRoute.endpoint)",
                rawAddr: cachedRoute.endpoint,
                rawToken: profile.token,
                isStandby: cachedRoute.isStandby,
                forceCachedPriority: true
            )
        }

        // Primary HTTP endpoint (if not tunnel).
        if !isTunnelPrimary {
            appendHTTPCandidate(id: "primary:\(primaryNorm.cleanAddress)", rawAddr: profile.address, rawToken: profile.token, isStandby: false)
        }

        // Standby & fallback HTTP endpoints in parallel (no serial timeout loop).
        for (idx, item) in candidates.enumerated() {
            appendHTTPCandidate(id: "fallback:\(idx):\(item.0)", rawAddr: item.0, rawToken: item.1, isStandby: true)
        }

        // Cached Bonjour LAN peers matching this profile's mesh/peer IDs (0ms lookup).
        for (idx, lanURL) in bonjourLANURLs.enumerated() {
            appendHTTPCandidate(id: "bonjour:\(idx):\(lanURL)", rawAddr: lanURL, rawToken: profile.token, isStandby: true)
        }

        #if os(iOS)
        if !raceCandidates.isEmpty {
            let tunnelPriority: PebbleEndpointRacePriority = (cachedRoute?.isTunnel == true)
                ? .cachedWinner
                : (isTunnelPrimary ? .lanDirect : .remoteFallback)
            let directTimeoutMs = PebbleEndpointRacer.defaultDirectTimeoutMs
            let staggerMs = Int(PebbleEndpointRacer.defaultLanStaggerMs)
            let primaryPeerID = PebbleMeshURL.extractPeerID(primaryNorm.cleanAddress)
            mixedCandidates.append(
                PebbleEndpointRaceCandidate(id: "tunnel-race", priority: tunnelPriority) {
                    let r: (url: String, token: String, matchedLink: String)
                    do {
                        r = try await Tunnel.startRace(
                            candidates: raceCandidates,
                            defaultToken: profile.token,
                            directTimeoutMs: directTimeoutMs,
                            staggerMs: staggerMs,
                            directOnly: false,
                            onCellular: currentNetworkIsCellularOnly(),
                            probePath: "/api/health",
                            primaryPeerID: primaryPeerID
                        )
                    } catch {
                        let legacyCandidates = Self.legacyMeshFallbackCandidates(from: raceCandidates)
                        guard Self.isNoValidTunnelCandidatesError(error), !legacyCandidates.isEmpty else {
                            let rawDetail = (error as? HubError)?.detail ?? (error as? HubError)?.message ?? errText(error, L.t("connFailed"))
                            let errCode = (error as? HubError)?.code ?? ""
                            await ClientDiagnosticsLogger.shared.log(
                                (error as? HubError)?.unauthorized == true ? "error" : "warn",
                                category: "conn",
                                "tunnel race failed: \(rawDetail)",
                                fields: [
                                    "candidates": "\(raceCandidates.count)",
                                    "code": errCode,
                                    "unauthorized": (error as? HubError)?.unauthorized == true ? "true" : "false",
                                ]
                            )
                            throw error
                        }
                        await ClientDiagnosticsLogger.shared.log("warn", category: "conn", "tunnel race retrying legacy mesh candidates", fields: ["count": "\(legacyCandidates.count)"])
                        r = try await Tunnel.startRace(
                            candidates: legacyCandidates,
                            defaultToken: profile.token,
                            directTimeoutMs: directTimeoutMs,
                            staggerMs: staggerMs,
                            directOnly: false,
                            onCellular: currentNetworkIsCellularOnly(),
                            probePath: "/api/health",
                            primaryPeerID: primaryPeerID
                        )
                    }
                    let tok = r.token.isEmpty ? profile.token : r.token
                    let matchedLink = r.matchedLink.isEmpty ? profile.address : r.matchedLink
                    let matchedNorm = normalizeAddress(matchedLink)
                    let data: BotsResp
                    let boot: BootstrapResp?
                    do {
                        (data, boot) = try await self.fetchBootstrapSnapshotForRace(
                            base: r.url,
                            token: tok,
                            activeBot: activeBot,
                            etag: msgEtag,
                            afterId: msgAfterId,
                            timeout: 10
                        )
                    } catch let he as HubError where he.unauthorized {
                        if he.isPeerTokenMismatch || he.code == HubError.codeAuthRevoked { throw he }
                        if let matchedPeer = PebbleMeshURL.extractPeerID(matchedNorm.cleanAddress)?.lowercased(),
                           let primaryPID = primaryPeerID?.lowercased(),
                           !matchedPeer.isEmpty, !primaryPID.isEmpty,
                           !matchedPeer.hasPrefix(primaryPID) && !primaryPID.hasPrefix(matchedPeer) {
                            let st = he.status > 0 ? he.status : 401
                            throw HubError(message: he.message, unauthorized: true, status: st, code: HubError.codePeerTokenMismatch, peerId: matchedPeer, retryable: true)
                        }
                        throw he
                    }
                    return RacedEndpointWinner(
                        norm: matchedNorm,
                        url: r.url,
                        token: tok,
                        isStandby: !isTunnelPrimary,
                        usesTunnel: true,
                        matchedLink: r.matchedLink,
                        data: data,
                        boot: boot,
                        routeEndpoint: matchedLink
                    )
                }
            )
        }
        #endif

        if mixedCandidates.count > 1 || (mixedCandidates.count == 1 && (isTunnelPrimary || !bonjourLANURLs.isEmpty || cachedRoute != nil)) {
            do {
                let onCellular = currentNetworkIsCellularOnly()
                let hasRemoteCandidate = mixedCandidates.contains { !privateLanCandidateIDs.contains($0.id) }
                let effectiveCandidates = (onCellular && hasRemoteCandidate)
                    ? mixedCandidates.filter { !privateLanCandidateIDs.contains($0.id) }
                    : mixedCandidates
                let winner = try await PebbleEndpointRacer.race(
                    candidates: effectiveCandidates,
                    cachedHeadStartMs: PebbleEndpointRacer.defaultCachedHeadStartMs,
                    lanStaggerMs: PebbleEndpointRacer.defaultLanStaggerMs,
                    // Never abort a multi-host race on a single candidate's 401: sibling LAN/mesh
                    // peers can hold different per-host apiTokens, so other candidates must finish.
                    shouldAbortImmediately: { _ in false }
                )
                guard seq == connSeq else { return }
                if !winner.usesTunnel {
                    Task.detached(priority: .utility) { await Tunnel.stop() }
                }
                if !ephemeralPrefs, !profile.id.isEmpty {
                    ProfileRouteHintsStore.shared.recordWinner(
                        profileId: profile.id,
                        endpoint: winner.routeEndpoint,
                        isStandby: winner.isStandby,
                        isTunnel: winner.usesTunnel
                    )
                }
                if let learnedDirect = winner.boot?.directMeshLink, !learnedDirect.isEmpty {
                    saveDirectMeshHint(learnedDirect, for: profile, endpointAddress: winner.norm.cleanAddress, isPrimaryOrStandby: true)
                }
                saveMeshEntryHints(
                    winner.boot?.meshEntryLinks,
                    fallbackDirect: winner.boot?.directMeshLink,
                    for: profile,
                    verifiedCanonicalMesh: winner.usesTunnel && PebbleMeshURL.isCanonicalMesh(winner.matchedLink)
                )
                if !winner.matchedLink.isEmpty {
                    promoteMeshEntryHint(winner.matchedLink, for: profile)
                }
                await finishConnectedProfile(
                    profile: profile,
                    norm: winner.norm,
                    url: winner.url,
                    tok: winner.token,
                    isStandby: winner.isStandby,
                    data: winner.data,
                    boot: winner.boot,
                    messageFetchSnapshot: raceMsgSnapshot,
                    nextScope: targetScope,
                    seq: seq,
                    connectStartedAt: connectStartedAt
                )
                return
            } catch {
                guard seq == connSeq else { return }
                if !ephemeralPrefs, !profile.id.isEmpty {
                    ProfileRouteHintsStore.shared.invalidateWinner(profileId: profile.id)
                }
                // Never wipe all cached route hints on a single peer's 401
                // or a transient tunnel timeout — doing so collapses multi-candidate races to 1.
                if (error as? HubError)?.unauthorized == true || (error as? HubError)?.isPeerTokenMismatch == true {
                    if let offendingPeer = Self.extractUnauthorizedPeerShortID(from: error) {
                        demotePeerRouteHint(matchingPeerShortID: offendingPeer, for: profile)
                    }
                    if Self.isSiblingPeerUnauthorizedError(error, primaryAddress: primaryNorm.cleanAddress) {
                        ClientDiagnosticsLogger.shared.log(
                            "warn",
                            category: "conn",
                            "ignoring sibling peer 401/403 so primary profile stays signed in: \(errText(error, L.t("connFailed")))"
                        )
                        if allowTransientRetry {
                            await Tunnel.stop()
                            guard seq == connSeq else { return }
                            await connectProfile(
                                profile,
                                reusedTunnel: nil,
                                inlineBootstrap: nil,
                                silent: silent,
                                allowTransientRetry: false
                            )
                            return
                        }
                        handleConnectError(HubError(message: L.t("connFailed")))
                        return
                    }
                    handleConnectError(error)
                    return
                }
                if allowTransientRetry && Self.isRetryableTransientTunnelError(error) {
                    ClientDiagnosticsLogger.shared.log(
                        "warn",
                        category: "conn",
                        "transient tunnel error, retrying silently with preserved mesh hints: \(errText(error, L.t("connFailed")))"
                    )
                    await Tunnel.stop()
                    guard seq == connSeq else { return }
                    await connectProfile(
                        profile,
                        reusedTunnel: nil,
                        inlineBootstrap: nil,
                        silent: silent,
                        allowTransientRetry: false
                    )
                    return
                }
                // All parallel candidates already raced; report error directly without redundant serial timeouts.
                handleConnectError(error)
                return
            }
        }

        // Single-endpoint fallback (no standby/fallback/Bonjour/mesh candidates).
        do { try await connectEndpoint(profile: profile, rawAddress: profile.address, rawToken: profile.token, isStandby: false, hasFallback: false, skipDirectHint: false, seq: seq) } catch {
            guard seq == connSeq else { return }
            handleConnectError(error)
        }
    }
    #if os(iOS)
    private func tryConnectRace(profile: ServerProfile, candidates: [(link: String, token: String)], directOnly: Bool, seq: Int) async -> Bool {
        guard !candidates.isEmpty else { return false }
        let connectStartedAt = CFAbsoluteTimeGetCurrent()
        let nextScope: String? = (ephemeralPrefs || ephemeralServer != nil) ? nil : "profile:\(profile.id)"
        do {
            let primaryPeerID = PebbleMeshURL.extractPeerID(normalizeAddress(profile.address).cleanAddress)
            let r = try await Tunnel.startRace(candidates: candidates, defaultToken: profile.token, directTimeoutMs: 900, staggerMs: 120, directOnly: directOnly, onCellular: currentNetworkIsCellularOnly(), probePath: "/api/health", primaryPeerID: primaryPeerID)
            guard seq == connSeq else { return true }
            let tok = r.token.isEmpty ? profile.token : r.token
            let client = APIClient(base: r.url, token: tok)
            let (data, boot, msgSnapshot) = try await fetchBootstrapOrBots(client: client, targetScope: nextScope, timeout: directOnly ? 4 : 12)
            guard seq == connSeq else { return true }
            let matchedNorm = normalizeAddress(r.matchedLink.isEmpty ? profile.address : r.matchedLink)
            if let learnedDirect = boot?.directMeshLink, !learnedDirect.isEmpty {
                saveDirectMeshHint(learnedDirect, for: profile, endpointAddress: matchedNorm.cleanAddress, isPrimaryOrStandby: true)
            }
            saveMeshEntryHints(boot?.meshEntryLinks, fallbackDirect: boot?.directMeshLink, for: profile)
            if !r.matchedLink.isEmpty {
                promoteMeshEntryHint(r.matchedLink, for: profile)
            }
            await finishConnectedProfile(profile: profile, norm: matchedNorm, url: r.url, tok: tok, isStandby: false, data: data, boot: boot, messageFetchSnapshot: msgSnapshot, nextScope: nextScope, seq: seq, connectStartedAt: connectStartedAt)
            return true
        } catch {
            let rawDetail = (error as? HubError)?.detail ?? (error as? HubError)?.message ?? errText(error, L.t("connFailed"))
            ClientDiagnosticsLogger.shared.log("warn", category: "conn", "tryConnectRace failed: \(rawDetail)", fields: ["directOnly": directOnly ? "true" : "false", "candidates": "\(candidates.count)", "code": (error as? HubError)?.code ?? ""])
            return false
        }
    }
    #endif
    private func handleConnectError(_ error: Error) {
        usingStandby = false
        let rawDetail = (error as? HubError)?.detail ?? (error as? HubError)?.message ?? errText(error, L.t("connFailed"))
        let errCode = (error as? HubError)?.code ?? ""
        let isUnauth = (error as? HubError)?.unauthorized == true
        ClientDiagnosticsLogger.shared.log(
            isUnauth ? "error" : "warn",
            category: "conn",
            "connect failed: \(rawDetail)",
            fields: [
                "code": errCode,
                "unauthorized": isUnauth ? "true" : "false",
                "state": isUnauth ? "unauthorized" : "error",
            ]
        )
        if let e = error as? HubError, e.unauthorized {
            LiveActivityManager.shared.endAll()
            connState = .unauthorized
            let lower = e.message.lowercased()
            connError = (lower.contains("race health probe unauthorized") || e.message.isEmpty) ? L.t("invalidTokenErr") : e.message
        } else {
            connState = .error
            connError = errText(error, L.t("connFailed"))
        }
    }
    func handleRuntimeUnauthorized(seq: Int, usedToken: String, error: HubError? = nil) {
        guard seq == connSeq else { return }
        if !authToken.isEmpty && usedToken != authToken {
            if !baseURL.isEmpty {
                startStream(baseURL, authToken)
            }
            return
        }
        if let error, error.isAuthRevoked {
            online = false
            LiveActivityManager.shared.endAll()
            connState = .unauthorized
            connError = L.t("needsToken")
            stream.stop()
            return
        }
        if !ephemeralPrefs, let active = activeServer {
            if let offendingPeer = error.flatMap({ Self.extractUnauthorizedPeerShortID(from: $0) }) {
                demotePeerRouteHint(matchingPeerShortID: offendingPeer, for: active)
            }
            ClientDiagnosticsLogger.shared.log(
                "warn",
                category: "conn",
                "runtime peer mismatch / transient 401 on paired profile, triggering single-flight silent reconnect"
            )
            online = false
            stream.stop()
            Task { @MainActor [weak self] in
                guard let self, self.connSeq == seq else { return }
                _ = await self.runSilentReconnectOnce()
            }
            return
        }
        online = false
        LiveActivityManager.shared.endAll()
        connState = .unauthorized
        connError = L.t("needsToken")
        stream.stop()
    }
    private func captureBootstrapMessageFetchSnapshot(for activeBot: String?) -> BootstrapMessageFetchSnapshot? {
        guard let activeBot, !activeBot.isEmpty else { return nil }
        return BootstrapMessageFetchSnapshot(
            botId: activeBot,
            messages: msgs[activeBot] ?? [],
            updateSeq: messageUpdateSeq
        )
    }
    private func fetchBootstrapOrBots(client: APIClient, targetScope: String?, timeout: TimeInterval = 45) async throws -> (BotsResp, BootstrapResp?, BootstrapMessageFetchSnapshot?) {
        let activeBot = activeChat.flatMap { $0.isEmpty ? nil : $0 }
        let sameCachedScope = targetScope != nil && targetScope == activeCacheScope
        let hasSyncGap = activeBot.map { messageGapBots.contains($0) } ?? false
        let etag = (activeBot != nil && sameCachedScope && !hasSyncGap) ? (messageEtags[activeBot!] ?? "") : ""
        let afterId = activeBot.map { bid in
            sameCachedScope
                ? resolveMessageDeltaAfterId(etag: etag, isHydrated: hydratedMessageBots.contains(bid), hasSyncGap: hasSyncGap, messages: msgs[bid] ?? [])
                : ""
        } ?? ""
        let msgSnapshot = captureBootstrapMessageFetchSnapshot(for: activeBot)
        do {
            let res = try await client.fetchBootstrapConditional(activeBot: activeBot, messagesLimit: 200, activeBotEtag: etag, activeBotAfterId: afterId, ifNoneMatch: "", timeout: timeout)
            switch res {
            case .modified(let boot, let respEtag):
                if !respEtag.isEmpty { bootstrapEtag = respEtag }
                return (BotsResp(bots: boot.bots, server: boot.server, botPreviewsIncluded: boot.botPreviewsIncluded), boot, msgSnapshot)
            case .notModified:
                let d: BotsResp = try await client.call("/api/bots", timeout: timeout)
                return (d, nil, nil)
            }
        } catch let e as HubError where e.isUnsupportedCapability {
            bootstrapEtag = ""
            let d: BotsResp = try await client.call("/api/bots", timeout: timeout)
            return (d, nil, nil)
        }
    }
    @discardableResult
    func applyBootstrapSecondary(_ boot: BootstrapResp, bots list: [BotStatus], validIds: Set<String>, seq: Int, messageFetchSnapshot: BootstrapMessageFetchSnapshot? = nil) -> Bool {
        guard seq == connSeq else { return false }
        let botNameById = Dictionary(uniqueKeysWithValues: list.map { ($0.id, $0.displayName) })
        if let tasksByBot = boot.tasksByBot {
            for (bid, taskList) in tasksByBot where validIds.contains(bid) {
                tasks[bid] = taskList
                syncBotTaskChannels(for: bid, tasks: taskList)
                for tk in taskList { syncTaskLiveState(tk) }
                LiveActivityManager.shared.handleTasks(botId: bid, tasks: taskList, botName: botNameById[bid] ?? bid)
            }
        }
        if let ripplesByBot = boot.ripplesByBot {
            for (bid, rippleList) in ripplesByBot where validIds.contains(bid) {
                ripples[bid] = rippleList
            }
        }
        if let s = boot.settings { applySettings(s) } else { Task { guard seq == self.connSeq else { return }; if let s: SettingsData = try? await self.callAPI("/api/settings"), seq == self.connSeq { self.applySettings(s) } } }
        if let n = boot.nodes { nodes = n } else { Task { guard seq == self.connSeq else { return }; if let n: NodesResp = try? await self.callAPI("/api/nodes"), seq == self.connSeq { self.nodes = n.nodes ?? [] } } }
        if let t = boot.tailcat { tailcat = t } else { Task { guard seq == self.connSeq else { return }; if let t: TailcatStatus = try? await self.callAPI("/api/tailcat"), seq == self.connSeq { self.tailcat = t } } }
        if let ts = boot.tailscale { hostTailscale = ts; saveHostTailscaleHint(ts, for: activeServer) } else { Task { guard seq == self.connSeq else { return }; if let ts: HostTailscaleStatus = try? await self.callAPI("/api/tailscale"), seq == self.connSeq { self.hostTailscale = ts; self.saveHostTailscaleHint(ts, for: self.activeServer) } } }
        if let items = boot.takeovers { takeovers = items; syncTakeoverActivitiesAndNotifications(items) } else { Task { guard seq == self.connSeq else { return }; if let t: TakeoversResp = try? await self.callAPI("/api/desktop/takeovers"), seq == self.connSeq { let items = t.items ?? []; self.takeovers = items; self.syncTakeoverActivitiesAndNotifications(items) } } }
        if let d = boot.desktopTargets {
            desktopTargets = DesktopTargetHelpers.filterPhysicalTargets(d.targets ?? [])
            if let machines = d.machines { desktopMachines = machines }
            if let activeHost = d.clusterActiveHostId { clusterActiveHostId = activeHost }
            if let same = d.clientSameHost { desktopClientSameHost = same }
            if let at = d.activeTarget { activeDesktopTarget = at }
        } else {
            Task { guard seq == self.connSeq else { return }; if let d: TargetsResp = try? await self.callAPI("/api/desktop/targets"), seq == self.connSeq { self.desktopTargets = DesktopTargetHelpers.filterPhysicalTargets(d.targets ?? []); if let machines = d.machines { self.desktopMachines = machines }; if let activeHost = d.clusterActiveHostId { self.clusterActiveHostId = activeHost }; if let same = d.clientSameHost { self.desktopClientSameHost = same }; if let at = d.activeTarget { self.activeDesktopTarget = at } } }
        }
        if let q = boot.questions { questions = q } else { Task { guard seq == self.connSeq else { return }; if let q: QuestionsResp = try? await self.callAPI("/api/questions"), seq == self.connSeq { self.questions = q.items ?? [] } } }
        if let s = boot.secrets { secrets = s } else { Task { guard seq == self.connSeq else { return }; if let s: SecretsResp = try? await self.callAPI("/api/secrets"), seq == self.connSeq { self.secrets = s.items ?? [] } } }
        if let items = boot.approvals { approvals = items; LiveActivityManager.shared.handleApprovals(items, bots: list) } else { Task { guard seq == self.connSeq else { return }; if let a: ApprovalsResp = try? await self.callAPI("/api/approvals"), seq == self.connSeq { let items = a.items ?? []; self.approvals = items; LiveActivityManager.shared.handleApprovals(items, bots: self.bots) } } }
        if boot.tasksByBot != nil && boot.takeovers != nil && boot.approvals != nil {
            LiveActivityManager.shared.reconcileIdleEndIfNeeded()
        }
        if let u = boot.update { updateStatus = u } else { Task { guard seq == self.connSeq else { return }; if let u: UpdateStatus = try? await self.callAPI("/api/update"), seq == self.connSeq { self.updateStatus = u } } }
        if let jr = boot.lanJoinRequests { lanJoinRequests = jr } else { Task { guard seq == self.connSeq else { return }; await self.refreshLANJoinRequests() } }
        if let sa = boot.systemAlerts { systemAlerts = sa } else { Task { guard seq == self.connSeq else { return }; if let resp: SystemAlertsResp = try? await self.callAPI("/api/system/alerts"), seq == self.connSeq { self.systemAlerts = resp.alerts ?? [] } } }
        if let activeBot = boot.activeBotId, !activeBot.isEmpty, activeBot == activeChat, validIds.contains(activeBot) {
            let etag = boot.activeMessagesEtag ?? ""
            let cur = msgs[activeBot] ?? []
            let matchingSnapshot = (messageFetchSnapshot?.botId == activeBot) ? messageFetchSnapshot : nil
            let preFetchIds = matchingSnapshot?.preFetchIds ?? []
            let updatedIds = matchingSnapshot.map { collectUpdatedSince(cur, sinceVer: $0.fetchStartUpdateSeq) } ?? []
            if boot.activeMessagesNotModified == true {
                hydrateBotOutbox(activeBot)
                let hasConcurrent = hasConcurrentDurableChangesSinceBootstrapStart(
                    current: cur,
                    preFetchIds: preFetchIds,
                    updatedIds: updatedIds
                )
                messageGapBots.remove(activeBot)
                cancelMessageRetry(for: activeBot)
                hydratedMessageBots.insert(activeBot)
                if online { syncedMessageBots.insert(activeBot) }
                if hasConcurrent {
                    messageEtags.removeValue(forKey: activeBot)
                } else if !etag.isEmpty {
                    messageEtags[activeBot] = etag
                }
                if messageSyncSeq[activeBot] == nil { messageSyncSeq[activeBot] = 1 }
                reconcileLiveTurnWithDurableMessages(botId: activeBot, messages: msgs[activeBot] ?? [])
                if effectiveVisibleActiveChatId == activeBot {
                    scheduleComposerPredictionTrigger(for: activeBot, debounceMs: 0, resetHold: false)
                }
                return true
            } else if let activeMsgs = boot.activeMessages {
                let pendingIds = acceptedPendingIds(for: activeBot)
                let mergeResult = resolveBootstrapActiveMessagesMerge(
                    fetched: activeMsgs,
                    isDelta: boot.activeMessagesDelta == true,
                    etag: etag,
                    current: cur,
                    preFetchIds: preFetchIds,
                    updatedIds: updatedIds,
                    protectedIds: pendingIds.serverMsgIds,
                    protectedClientMsgIds: pendingIds.clientMsgIds,
                    serverSupportsClientMsgIDEcho: serverSupportsClientMsgIDEcho,
                    combineDelta: { existing, delta in
                        self.combineDeltaMessages(existing: existing, delta: delta, limit: 200)
                    }
                )
                let merged = reconcileBotOutbox(botId: activeBot, messages: mergeResult.messages, queuedItems: nil)
                let effectiveEtag = mergeResult.effectiveEtag
                if !effectiveEtag.isEmpty { messageEtags[activeBot] = effectiveEtag } else { messageEtags.removeValue(forKey: activeBot) }
                messageGapBots.remove(activeBot)
                cancelMessageRetry(for: activeBot)
                hydratedMessageBots.insert(activeBot)
                if online { syncedMessageBots.insert(activeBot) }
                if var live = liveMessageIds[activeBot], !live.isEmpty { live.formIntersection(Set(merged.map(\.id))); liveMessageIds[activeBot] = live.isEmpty ? nil : live }
                if msgs[activeBot] != merged { msgs[activeBot] = merged }
                updateMessageWindowFromLatest(
                    activeBot,
                    hasMoreBefore: boot.activeMessagesHasMoreBefore,
                    hasMoreAfter: false,
                    oldestId: ChatPaginationLogic.firstDurableServerMessageId(in: merged),
                    newestId: ChatPaginationLogic.lastDurableServerMessage(in: merged)?.id,
                    preserveHasMoreBeforeIfNil: boot.activeMessagesDelta == true
                )
                prewarmRecentMarkdown(for: activeBot, limit: 16)
                reconcileLiveTurnWithDurableMessages(botId: activeBot, messages: merged)
                if let m = pickLastPreviewMessage(from: merged) {
                    if last[activeBot] != m { last[activeBot] = m }
                } else if let curLast = last[activeBot], preFetchIds.contains(curLast.id) {
                    last.removeValue(forKey: activeBot)
                }
                messageSyncSeq[activeBot] = (messageSyncSeq[activeBot] ?? 0) + 1
                persistBotCacheImmediate(botId: activeBot, messages: merged, etag: effectiveEtag)
                if effectiveVisibleActiveChatId == activeBot {
                    scheduleComposerPredictionTrigger(for: activeBot, debounceMs: 0, resetHold: false)
                }
                return true
            }
        }
        return false
    }
    private func connectEndpoint(profile: ServerProfile, rawAddress: String, rawToken: String, isStandby: Bool, hasFallback: Bool = false, skipDirectHint: Bool = false, seq: Int) async throws {
        let connectStartedAt = CFAbsoluteTimeGetCurrent()
        let norm = normalizeAddress(rawAddress); var tok = rawToken.isEmpty ? norm.token : rawToken; var url = norm.cleanAddress
        let nextScope: String? = (ephemeralPrefs || ephemeralServer != nil) ? nil : "profile:\(profile.id)"
        do {
            var fetchedPair: (BotsResp, BootstrapResp?, BootstrapMessageFetchSnapshot?)? = nil
            #if os(iOS)
            let cachedDirect = skipDirectHint ? nil : routeHintsRecord(for: profile)?.directMeshLink
            if let cachedDirect,
               cachedDirect != norm.cleanAddress,
               (norm.isTailcat || norm.isTailscale || norm.isMesh || isPrivateLANHTTPAddress(norm.cleanAddress)) {
                do {
                    let fastLink = appendDirectTimeout(cachedDirect, ms: 900)
                    let r = try await Tunnel.start(link: fastLink, token: tok)
                    guard seq == connSeq else { return }
                    let fastTok = tok.isEmpty && !r.token.isEmpty ? r.token : tok
                    let fastClient = APIClient(base: r.url, token: fastTok)
                    fetchedPair = try await fetchBootstrapOrBots(client: fastClient, targetScope: nextScope, timeout: 4)
                    url = r.url
                    tok = fastTok
                } catch {
                    guard seq == connSeq else { return }
                    if !ephemeralPrefs, !profile.id.isEmpty {
                        ProfileRouteHintsStore.shared.invalidateWinner(profileId: profile.id)
                    }
                }
            }
            #endif
            if fetchedPair == nil {
                if norm.isTailscale {
                    if mobileTailscale?.state != "running" {
                        let st = await Tunnel.tailscaleStart(controlUrl: tsControlUrl)
                        handleMobileTailscaleStatus(st, allowAutoPresent: true)
                        if st.state == "starting" || st.state == "needs_login" {
                            startTailscaleLoginWatcherIfNeeded()
                        }
                    }
                    let r = try await Tunnel.start(link: norm.cleanAddress, token: tok)
                    if tsAuthBrowser.isPresented {
                        let st = await Tunnel.tailscaleStatus(includePeers: false)
                        handleMobileTailscaleStatus(st, allowAutoPresent: false)
                    }
                    guard seq == connSeq else { return }
                    url = r.url
                    if tok.isEmpty, !r.token.isEmpty { tok = r.token }
                } else if norm.isMesh || norm.isTailcat { let r: (url: String, token: String); do { r = try await Tunnel.start(link: norm.cleanAddress, token: tok) } catch { guard let legacyLink = Self.legacyMeshFallbackLink(norm.cleanAddress) else { throw error }; r = try await Tunnel.start(link: legacyLink, token: tok) }; guard seq == connSeq else { return }; url = r.url; if tok.isEmpty, !r.token.isEmpty { tok = r.token } } else { Task.detached(priority: .utility) { await Tunnel.stop() } }
                guard seq == connSeq else { return }
                let client = APIClient(base: url, token: tok)
                let bootTimeout: TimeInterval = hasFallback
                    ? (isPrivateLANHTTPAddress(norm.cleanAddress) ? 2.5 : 8)
                    : (isPrivateLANHTTPAddress(norm.cleanAddress) ? 4 : 10)
                fetchedPair = try await fetchBootstrapOrBots(client: client, targetScope: nextScope, timeout: bootTimeout)
            }
            guard seq == connSeq, let (data, boot, msgSnapshot) = fetchedPair else { return }
            if let learnedDirect = boot?.directMeshLink, !learnedDirect.isEmpty {
                let sbNorm = normalizeAddress(profile.standbyAddress ?? "").cleanAddress
                saveDirectMeshHint(learnedDirect, for: profile, endpointAddress: norm.cleanAddress, isPrimaryOrStandby: !isStandby || (!sbNorm.isEmpty && norm.cleanAddress == sbNorm))
            }
            saveMeshEntryHints(boot?.meshEntryLinks, fallbackDirect: boot?.directMeshLink, for: profile)
            if !isStandby, tok != profile.token || norm.cleanAddress != profile.address { if ephemeralServer?.id == profile.id { ephemeralServer?.address = norm.cleanAddress; ephemeralServer?.token = tok } else if !ephemeralPrefs, let i = servers.firstIndex(where: { $0.id == profile.id }) { servers[i].address = norm.cleanAddress; servers[i].token = tok; persistServers() } }
            await finishConnectedProfile(profile: profile, norm: norm, url: url, tok: tok, isStandby: isStandby, data: data, boot: boot, messageFetchSnapshot: msgSnapshot, nextScope: nextScope, seq: seq, connectStartedAt: connectStartedAt)
        } catch { guard seq == connSeq else { throw error }; throw error }
    }
    private func finishConnectedProfile(profile: ServerProfile, norm: NormalizedAddress, url: String, tok: String, isStandby: Bool, data: BotsResp, boot: BootstrapResp?, messageFetchSnapshot: BootstrapMessageFetchSnapshot? = nil, nextScope: String?, seq: Int, connectStartedAt: CFAbsoluteTime? = nil) async {
        isTailcat = norm.isTailcat; isTailscale = norm.isTailscale || isTailscaleHTTPEndpoint(url); baseURL = url; authToken = tok; serverInfo = data.server; unsupportedCaps = []; let list = data.bots ?? []; let prevScope = activeCacheScope; let sameScope = (nextScope != nil && nextScope == prevScope); let switchingScope = (prevScope != nil && prevScope != nextScope); let validIds = Set(list.map(\.id)); bots = list
        if switchingScope { pendingPinnedSync = nil; pinnedSyncTask?.cancel(); pinnedSyncTask = nil; pinnedBotIds = []; settings = nil } else if let s = settings { reconcilePinnedBotsFromSettings(s) }
        if !sameScope { cancelAllPersistTasks(); resetInMemoryOutbox(); derivedCache.resetAll(); msgs = [:]; liveMessageIds = [:]; messageSyncSeq = [:]; loadingMessageBots = []; last = [:]; hydratedMessageBots = []; messageGapBots = []; messageEtags = [:] } else { for key in Array(msgs.keys) where !validIds.contains(key) { msgs.removeValue(forKey: key) }; for key in Array(messageSyncSeq.keys) where !validIds.contains(key) { messageSyncSeq.removeValue(forKey: key) }; loadingMessageBots = loadingMessageBots.intersection(validIds); for key in Array(last.keys) where !validIds.contains(key) { last.removeValue(forKey: key) }; hydratedMessageBots = hydratedMessageBots.intersection(validIds); messageGapBots = messageGapBots.intersection(validIds); messageEtags = messageEtags.filter { validIds.contains($0.key) } }
        sseGen += 1; syncedMessageBots = []; activeCacheScope = nextScope
        if !sameScope { unread = [:]; resetAllTelegramP0State() } else { unread = unread.filter { validIds.contains($0.key) }; resetAllTelegramP0State(keepValidBotIds: validIds); for b in list { reconcileBotOutboxFromQueuedItems(botId: b.id, queuedItems: b.queuedItems) } }
        syncReadStatesFromBots(list)
        routines = [:]; pinnedArtifacts = [:]; tasks = [:]; wakeupsByTarget = [:]; taskUnsequencedToolTick = [:]; taskFetchedMaxSeq = [:]; clearPendingStreamChunks(); clearAllBotLiveChannels(); clearAllTaskLiveChannels(includeEvents: true); expandedLiveTurnIds = []; expandedAgentReplyIds = []; expandedBubbleIds = []; syncLiveTurns(from: list); for b in list { if let pw = b.pendingWakeups { wakeupsByTarget[wakeupKey(targetKind: "bot", targetId: b.id)] = pw } }; ripples = [:]; ripplePosts = [:]; rippleEventSeq = [:]; rippleFetchedMaxSeq = [:]; cacheWindowProfiles = []; activeCacheProbes = []; contextStats = nil; projects = []; projectStatuses = [:]; projectsLoading = false; projectsSyncingIds = []; projectsSyncingAll = false; vaultStatus = nil; vaultItems = []; vaultLoading = false; resetModelsCache(); usingStandby = isStandby; connState = .connected; connError = ""
        // Seed SSE cursor from bootstrap snapshot so cold-start SSE seamlessly resumes without gap.
        if let boot {
            stream.seedBootstrapCursor(base: url, eventCursor: boot.eventCursor, eventSeq: boot.eventSeq)
        }
        // Start live SSE and apply active chat messages immediately before diagnostics, push registration, or disk snapshot persist.
        startStream(url, tok)
        if let boot {
            let activeHandled = applyBootstrapSecondary(boot, bots: list, validIds: validIds, seq: seq, messageFetchSnapshot: messageFetchSnapshot)
            if !activeHandled, let bid = activeChat, validIds.contains(bid) { scheduleMessageLoadWithRetry(bid, force: true) }
        } else {
            if let bid = activeChat, validIds.contains(bid) { scheduleMessageLoadWithRetry(bid, force: true) }
            refreshSecondaryState(bots: list, seq: seq, skipPreviewFor: activeChat, previewsIncluded: data.botPreviewsIncluded == true)
        }
        applyBotPreviews(from: list)
        ClientDiagnosticsLogger.shared.attach(hub: self)
        ClientDiagnosticsLogger.shared.log("info", category: "conn", "connected to hub", fields: ["standby": isStandby ? "true" : "false", "tailcat": norm.isTailcat ? "true" : "false", "tailscale": norm.isTailscale ? "true" : "false"]); if let connectStartedAt { let connectMs = max(0, Int((CFAbsoluteTimeGetCurrent() - connectStartedAt) * 1000)); let transport = norm.isTailcat ? "tailcat" : (norm.isTailscale ? "tailscale" : (norm.isMesh ? "mesh" : "direct")); ClientDiagnosticsLogger.shared.log(connectMs >= 1500 ? "warn" : "info", category: "perf", "hub_connect_perf (\(connectMs)ms)", fields: ["connectMs": "\(connectMs)", "transport": transport, "standby": isStandby ? "true" : "false"]) }; ClientDiagnosticsLogger.shared.recordColdStartIfNeeded(stage: "hub_connected"); mergePendingRemoteUnread(validBotIds: validIds); syncAppBadge(); refreshPresence(force: true)
        if !ephemeralPrefs { PushManager.shared.activeChatBotId = { [weak self] in self?.activeChat }; PushManager.shared.configureConnection(base: url, token: tok); LiveActivityManager.shared.startObservingTokens(); LiveActivityManager.shared.syncBots(list, deferIdleEnd: boot == nil) }
        persistBotSnapshotImmediate()
        scheduleBackgroundChatCacheHydration(scope: nextScope, bots: list, seq: seq)
        if !ephemeralPrefs && !managedMode && profile.id != "__ephemeral__" && boot?.canUpgradeDeviceToken == true && !tok.hasPrefix("pbd_") {
            scheduleLegacyTokenUpgradeIfNeeded(profileId: profile.id, url: url, currentToken: tok, seq: seq)
        }
    }
    private func scheduleLegacyTokenUpgradeIfNeeded(profileId: String, url: String, currentToken: String, seq: Int) {
        guard !url.isEmpty, !currentToken.isEmpty, !currentToken.hasPrefix("pbd_") else { return }
        Task { [weak self] in
            guard let self, seq == self.connSeq else { return }
            #if os(iOS)
            let deviceName = UIDevice.current.name
            let platform = "ios"
            #else
            let deviceName = Host.current().localizedName ?? "Mac"
            let platform = "macos"
            #endif
            let client = APIClient(base: url, token: currentToken)
            guard let resp: UpgradeDeviceTokenResp = try? await client.call(
                "/api/auth/upgrade-device-token",
                method: "POST",
                body: ["deviceName": deviceName, "platform": platform],
                timeout: 10
            ),
                  let newTok = resp.token?.trimmingCharacters(in: .whitespacesAndNewlines),
                  newTok.hasPrefix("pbd_") else {
                return
            }
            guard seq == self.connSeq else { return }
            if let idx = self.servers.firstIndex(where: { $0.id == profileId }) {
                self.servers[idx].token = newTok
                self.persistServers()
            }
            self.authToken = newTok
            if self.baseURL == url {
                self.startStream(url, newTok)
            }
            if !self.ephemeralPrefs {
                PushManager.shared.configureConnection(base: url, token: newTok)
            }
            ClientDiagnosticsLogger.shared.log(
                "info",
                category: "conn",
                "upgraded legacy apiToken to cluster deviceToken",
                fields: ["tokenId": resp.tokenId ?? ""]
            )
        }
    }
    private func isExistingPreviewNewer(currentCreatedAt: String?, incomingCreatedAt: String?) -> Bool {
        guard let curRaw = currentCreatedAt, !curRaw.isEmpty,
              let inRaw = incomingCreatedAt, !inRaw.isEmpty else { return false }
        if let curMs = parseFastRFC3339EpochMs(curRaw),
           let inMs = parseFastRFC3339EpochMs(inRaw) {
            return curMs > inMs
        }
        guard let curD = parseISO(curRaw),
              let inD = parseISO(inRaw) else { return false }
        return curD > inD
    }
    private func fetchSecondaryBotData(for b: BotStatus, seq: Int, fetchPreview: Bool) async {
        guard seq == self.connSeq else { return }
        if fetchPreview {
            if let r: MessagesResp = try? await self.callAPI("/api/bots/\(enc(b.id))/messages?limit=10"),
               seq == self.connSeq {
                let items = r.messages ?? []
                if items.count < 10 && !self.hydratedMessageBots.contains(b.id) {
                    let inMem = self.msgs[b.id] ?? []
                    let (merged, _) = mergeCachedWithInMemory(cached: items, inMemory: inMem)
                    let withOutbox = self.reconcileBotOutbox(botId: b.id, messages: merged, queuedItems: b.queuedItems)
                    self.hydratedMessageBots.insert(b.id)
                    if self.msgs[b.id] != withOutbox { self.msgs[b.id] = withOutbox }
                    self.persistBotCacheImmediate(botId: b.id, messages: withOutbox, etag: "")
                }
                if let m = pickLastPreviewMessage(from: items), self.last[b.id] != m {
                    let existingIsNewer = self.last[b.id].map { self.isExistingPreviewNewer(currentCreatedAt: $0.createdAt, incomingCreatedAt: m.createdAt) } ?? false
                    if !existingIsNewer { self.last[b.id] = m; self.scheduleBotSnapshotPersist() }
                }
            }
        }
        guard seq == self.connSeq else { return }
        if let t: TasksResp = try? await self.callAPI("/api/bots/\(enc(b.id))/tasks?limit=50"),
           seq == self.connSeq {
            let taskList = t.tasks ?? []
            self.tasks[b.id] = taskList
            self.syncBotTaskChannels(for: b.id, tasks: taskList)
            for tk in taskList { self.syncTaskLiveState(tk) }
            LiveActivityManager.shared.handleTasks(botId: b.id, tasks: taskList, botName: b.displayName)
        }
        guard seq == self.connSeq else { return }
        if let r: RipplesResp = try? await self.callAPI("/api/bots/\(enc(b.id))/ripples?limit=20"),
           seq == self.connSeq {
            self.ripples[b.id] = r.ripples ?? []
        }
    }
    private func refreshSecondaryState(bots list: [BotStatus], seq: Int, skipPreviewFor: String? = nil, previewsIncluded: Bool = false) {
        let activeBotId = skipPreviewFor ?? activeChat
        var deferredBots: [BotStatus] = []
        deferredBots.reserveCapacity(list.count)
        for b in list {
            if b.id == activeBotId {
                // Active bot first-screen hydration: keep tasks/ripples immediate without starving previews.
                Task {
                    guard seq == self.connSeq else { return }
                    await self.fetchSecondaryBotData(for: b, seq: seq, fetchPreview: !previewsIncluded && b.id != skipPreviewFor)
                }
            } else {
                deferredBots.append(b)
            }
        }
        if !deferredBots.isEmpty {
            let maxConcurrentBots = 3
            Task { [weak self] in
                guard let self, seq == self.connSeq else { return }
                await withTaskGroup(of: Void.self) { group in
                    var nextIndex = 0
                    let initialCount = min(maxConcurrentBots, deferredBots.count)
                    for _ in 0..<initialCount {
                        let bot = deferredBots[nextIndex]
                        nextIndex += 1
                        group.addTask { [weak self] in
                            await self?.fetchSecondaryBotData(for: bot, seq: seq, fetchPreview: !previewsIncluded && bot.id != skipPreviewFor)
                        }
                    }
                    while await group.next() != nil {
                        guard seq == self.connSeq else {
                            group.cancelAll()
                            return
                        }
                        if nextIndex < deferredBots.count {
                            let bot = deferredBots[nextIndex]
                            nextIndex += 1
                            group.addTask { [weak self] in
                                await self?.fetchSecondaryBotData(for: bot, seq: seq, fetchPreview: !previewsIncluded && bot.id != skipPreviewFor)
                            }
                        }
                    }
                }
            }
        }
        Task { guard seq == self.connSeq else { return }; if let s: SettingsData = try? await self.callAPI("/api/settings"), seq == self.connSeq { self.applySettings(s) } }
        Task { guard seq == self.connSeq else { return }; if let n: NodesResp = try? await self.callAPI("/api/nodes"), seq == self.connSeq { self.nodes = n.nodes ?? [] } }
        Task { guard seq == self.connSeq else { return }; if let t: TailcatStatus = try? await self.callAPI("/api/tailcat"), seq == self.connSeq { self.tailcat = t } }
        Task { guard seq == self.connSeq else { return }; if let ts: HostTailscaleStatus = try? await self.callAPI("/api/tailscale"), seq == self.connSeq { self.hostTailscale = ts; self.saveHostTailscaleHint(ts, for: self.activeServer) } }
        Task { guard seq == self.connSeq else { return }; if let t: TakeoversResp = try? await self.callAPI("/api/desktop/takeovers"), seq == self.connSeq { let items = t.items ?? []; self.takeovers = items; self.syncTakeoverActivitiesAndNotifications(items) } }
        Task { guard seq == self.connSeq else { return }; if let d: TargetsResp = try? await self.callAPI("/api/desktop/targets"), seq == self.connSeq { self.desktopTargets = DesktopTargetHelpers.filterPhysicalTargets(d.targets ?? []); if let machines = d.machines { self.desktopMachines = machines }; if let activeHost = d.clusterActiveHostId { self.clusterActiveHostId = activeHost }; if let same = d.clientSameHost { self.desktopClientSameHost = same }; if let at = d.activeTarget { self.activeDesktopTarget = at } } }
        Task { guard seq == self.connSeq else { return }; if let q: QuestionsResp = try? await self.callAPI("/api/questions"), seq == self.connSeq { self.questions = q.items ?? [] } }
        Task { guard seq == self.connSeq else { return }; if let s: SecretsResp = try? await self.callAPI("/api/secrets"), seq == self.connSeq { self.secrets = s.items ?? [] } }
        Task { guard seq == self.connSeq else { return }; if let a: ApprovalsResp = try? await self.callAPI("/api/approvals"), seq == self.connSeq { let items = a.items ?? []; self.approvals = items; LiveActivityManager.shared.handleApprovals(items, bots: self.bots) } }
        Task { guard seq == self.connSeq else { return }; if let u: UpdateStatus = try? await self.callAPI("/api/update"), seq == self.connSeq { self.updateStatus = u } }
        Task { guard seq == self.connSeq else { return }; await self.refreshLANJoinRequests() }
    }
    func resume() async {
        if !ephemeralPrefs {
            Task { [weak self] in await self?.refreshDistributionChannelAndStoreVersion() }
        }
        guard !baseURL.isEmpty, (managedMode || activeServer != nil) else { return }
        if resumeInFlight { resumePending = true; return }
        resumeInFlight = true
        defer { resumeInFlight = false; resumePending = false }
        repeat {
            resumePending = false
            guard !baseURL.isEmpty, (managedMode || activeServer != nil) else { break }
            let seq = connSeq
            do {
                let client = APIClient(base: baseURL, token: authToken)
                let isLoopbackTunnel = baseURL.hasPrefix("http://127.0.0.1:") || baseURL.hasPrefix("http://localhost:")
                let isLanHTTP = isPrivateLANHTTPAddress(baseURL)
                let timeout: TimeInterval = managedMode ? 10 : (isLanHTTP ? 1.8 : ((isLoopbackTunnel && !online) ? 3.5 : 4.0))
                // Prioritize the active chat's lightweight delta fetch in parallel with full bootstrap so new messages
                // arriving while backgrounded never wait behind manifest/secondary hydration.
                let resumeActiveBot = activeChat.flatMap { $0.isEmpty ? nil : $0 }
                if let resumeActiveBot {
                    scheduleMessageLoadWithRetry(resumeActiveBot, force: true)
                }
                if !online || stream.isStale(threshold: 10) {
                    sseGen += 1
                    startStream(baseURL, authToken)
                }
                let d: BotsResp
                let boot: BootstrapResp?
                let msgSnapshot: BootstrapMessageFetchSnapshot?
                if !bots.isEmpty, !bootstrapEtag.isEmpty {
                    let activeBot = activeChat.flatMap { $0.isEmpty ? nil : $0 }
                    let hasSyncGap = activeBot.map { messageGapBots.contains($0) } ?? false
                    let msgEtag = (activeBot != nil && !hasSyncGap) ? (messageEtags[activeBot!] ?? "") : ""
                    let afterId = activeBot.map { bid in
                        resolveMessageDeltaAfterId(etag: msgEtag, isHydrated: hydratedMessageBots.contains(bid), hasSyncGap: hasSyncGap, messages: msgs[bid] ?? [])
                    } ?? ""
                    let capturedSnapshot = captureBootstrapMessageFetchSnapshot(for: activeBot)
                    do {
                        switch try await client.fetchBootstrapConditional(activeBot: activeBot, messagesLimit: 200, activeBotEtag: msgEtag, activeBotAfterId: afterId, ifNoneMatch: bootstrapEtag, timeout: timeout) {
                        case .notModified(let respEtag):
                            guard seq == connSeq else { return }
                            if !respEtag.isEmpty { bootstrapEtag = respEtag }
                            if !online || stream.isStale(threshold: 10) { sseGen += 1; startStream(baseURL, authToken) }
                            continue
                        case .modified(let b, let respEtag):
                            if !respEtag.isEmpty { bootstrapEtag = respEtag }
                            d = BotsResp(bots: b.bots, server: b.server, botPreviewsIncluded: b.botPreviewsIncluded)
                            boot = b
                            msgSnapshot = capturedSnapshot
                        }
                    } catch let e as HubError where e.isUnsupportedCapability {
                        bootstrapEtag = ""
                        d = try await client.call("/api/bots", timeout: timeout)
                        boot = nil
                        msgSnapshot = nil
                    }
                } else {
                    (d, boot, msgSnapshot) = try await fetchBootstrapOrBots(client: client, targetScope: activeCacheScope, timeout: timeout)
                }
                guard seq == connSeq else { return }
                if let profile = activeServer {
                    if let learnedDirect = boot?.directMeshLink, !learnedDirect.isEmpty {
                        let addr = normalizeAddress(usingStandby ? (profile.standbyAddress ?? profile.address) : profile.address).cleanAddress
                        saveDirectMeshHint(learnedDirect, for: profile, endpointAddress: addr, isPrimaryOrStandby: true)
                    }
                    saveMeshEntryHints(boot?.meshEntryLinks, fallbackDirect: boot?.directMeshLink, for: profile)
                }
                serverInfo = d.server; let list = ComposerPredictionLogic.reconcileBotList(d.bots ?? [], epochs: &composerPredEpochs); let validIds = Set(list.map(\.id)); bots = list; syncReadStatesFromBots(list); for b in list { reconcileBotOutboxFromQueuedItems(botId: b.id, queuedItems: b.queuedItems) }; applyBotPreviews(from: list); syncLiveTurns(from: list); LiveActivityManager.shared.syncBots(list, deferIdleEnd: true)
                if let boot {
                    stream.seedBootstrapCursor(base: baseURL, eventCursor: boot.eventCursor, eventSeq: boot.eventSeq)
                }
                if !online || stream.isStale(threshold: 10) { sseGen += 1; invalidateSyncedMessages(); startStream(baseURL, authToken) }; refreshPresence(force: true)
                if let boot {
                    let activeHandled = applyBootstrapSecondary(boot, bots: list, validIds: validIds, seq: seq, messageFetchSnapshot: msgSnapshot)
                    if !activeHandled, let bid = activeChat { try await loadMessages(bid, force: true); guard seq == connSeq else { return } }
                } else {
                    refreshSecondaryState(bots: list, seq: seq, skipPreviewFor: activeChat, previewsIncluded: d.botPreviewsIncluded == true)
                    if let bid = activeChat { try await loadMessages(bid, force: true); guard seq == connSeq else { return } }
                }
            } catch {
                guard seq == connSeq else { return }
                ClientDiagnosticsLogger.shared.log("warn", category: "conn", "resume failed, triggering silent reconnect: \(errText(error, L.t("connFailed")))")
                await reconnect(silent: true)
                break
            }
        } while resumePending && !baseURL.isEmpty && (managedMode || activeServer != nil)
    }
    func resyncSnapshot() async {
        guard !baseURL.isEmpty, connState == .connected else { return }; if resyncInFlight { resyncPending = true; return }; resyncInFlight = true; defer { resyncInFlight = false; resyncPending = false }
        repeat {
            resyncPending = false; guard !baseURL.isEmpty, connState == .connected else { break }; let seq = connSeq
            let client = APIClient(base: baseURL, token: authToken)
            guard let (d, boot, msgSnapshot) = try? await fetchBootstrapOrBots(client: client, targetScope: activeCacheScope) else {
                if seq == connSeq, let bid = activeChat, !bid.isEmpty {
                    messageGapBots.insert(bid)
                    messageEtags.removeValue(forKey: bid)
                    scheduleMessageLoadWithRetry(bid, force: true)
                }
                continue
            }
            guard seq == connSeq else { break }
            if let profile = activeServer {
                if let learnedDirect = boot?.directMeshLink, !learnedDirect.isEmpty {
                    let addr = normalizeAddress(usingStandby ? (profile.standbyAddress ?? profile.address) : profile.address).cleanAddress
                    saveDirectMeshHint(learnedDirect, for: profile, endpointAddress: addr, isPrimaryOrStandby: true)
                }
                saveMeshEntryHints(boot?.meshEntryLinks, fallbackDirect: boot?.directMeshLink, for: profile)
            }
            serverInfo = d.server; let list = ComposerPredictionLogic.reconcileBotList(d.bots ?? [], epochs: &composerPredEpochs); let validIds = Set(list.map(\.id)); bots = list; syncReadStatesFromBots(list); for b in list { reconcileBotOutboxFromQueuedItems(botId: b.id, queuedItems: b.queuedItems) }; applyBotPreviews(from: list); syncLiveTurns(from: list); LiveActivityManager.shared.syncBots(list, deferIdleEnd: true); sseGen += 1; invalidateSyncedMessages(); refreshPresence(force: true)
            if let boot {
                stream.seedBootstrapCursor(base: baseURL, eventCursor: boot.eventCursor, eventSeq: boot.eventSeq)
                let activeHandled = applyBootstrapSecondary(boot, bots: list, validIds: validIds, seq: seq, messageFetchSnapshot: msgSnapshot)
                if !activeHandled, let bid = activeChat { await loadMessagesWithRetry(bid, force: true); guard seq == connSeq else { break } }
            } else {
                if let bid = activeChat { await loadMessagesWithRetry(bid, force: true); guard seq == connSeq else { break } }
                refreshSecondaryState(bots: list, seq: seq, skipPreviewFor: activeChat, previewsIncluded: d.botPreviewsIncluded == true)
            }
        } while resyncPending && connState == .connected && !baseURL.isEmpty
    }
    func connectEphemeralServer(address: String, token: String) async throws {
        let norm = normalizeAddress(address); if norm.cleanAddress.isEmpty { throw HubError(message: L.t("enterValidAddr")) }; let tok = (token.isEmpty ? norm.token : token).trimmingCharacters(in: .whitespaces); ephemeralPrefs = true
        let def = norm.isTailcat ? L.t("remoteHostDefault")
            : stripHTTPPrefix(norm.cleanAddress)
        let profile = ServerProfile(id: "__ephemeral__", label: def, address: norm.cleanAddress, token: tok, standbyAddress: nil, standbyToken: nil, fallbackHosts: nil); ephemeralServer = profile; await connectProfile(profile)
    }
    func addAndConnectServer(label: String, address: String, token: String, standbyAddress: String? = nil, standbyToken: String? = nil, reusedTunnel: (url: String, matchedLink: String)? = nil, inlineBootstrap: BootstrapResp? = nil) async throws {
        ephemeralServer = nil; let norm = normalizeAddress(address); if norm.cleanAddress.isEmpty { throw HubError(message: L.t("enterValidAddr")) }; let tok = (token.isEmpty ? norm.token : token).trimmingCharacters(in: .whitespaces); let lbl = label.trimmingCharacters(in: .whitespaces); let sbTokTrim = (standbyToken ?? "").trimmingCharacters(in: .whitespaces)
        let sbParts = (standbyAddress ?? "").split { $0 == "," || $0 == "\n" }.map { String($0).trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
        var fallbacks: [FallbackHost] = []
        for part in sbParts { let fn = normalizeAddress(part); if !fn.cleanAddress.isEmpty { let ft = !sbTokTrim.isEmpty ? sbTokTrim : (fn.token.isEmpty ? nil : fn.token); fallbacks.append(FallbackHost(label: nil, address: fn.cleanAddress, token: ft)) } }
        let sbAddr = fallbacks.first?.address; let sbTok = fallbacks.first?.token; var target: ServerProfile
        if let i = servers.firstIndex(where: { $0.address == norm.cleanAddress }) { target = servers[i]; if !lbl.isEmpty { target.label = lbl }; if !tok.isEmpty { target.token = tok }; if let sbAddr, !sbAddr.isEmpty { target.standbyAddress = sbAddr }; if let sbTok, !sbTok.isEmpty { target.standbyToken = sbTok }; if !fallbacks.isEmpty { target.fallbackHosts = fallbacks }; servers[i] = target } else {
            let def = norm.isTailcat ? L.t("remoteHostDefault")
                : stripHTTPPrefix(norm.cleanAddress)
            target = ServerProfile(id: "\(Int(Date().timeIntervalSince1970 * 1000))", label: lbl.isEmpty ? def : lbl, address: norm.cleanAddress, token: tok, standbyAddress: (sbAddr?.isEmpty == false ? sbAddr : nil), standbyToken: sbTok, fallbackHosts: fallbacks.isEmpty ? nil : fallbacks); servers.insert(target, at: 0)
        }
        let switchingServer = activeServerId != target.id || ephemeralServer != nil; ephemeralServer = nil; activeServerId = target.id; persistServers(); if switchingServer { LiveActivityManager.shared.endAll() }; await connectProfile(target, reusedTunnel: reusedTunnel, inlineBootstrap: inlineBootstrap)
    }
    func selectServer(_ id: String) async { guard let target = servers.first(where: { $0.id == id }) else { return }; let switchingServer = activeServerId != id || ephemeralServer != nil; ephemeralServer = nil; if switchingServer { ClientDiagnosticsLogger.shared.log("info", category: "conn", "switching server to \(target.label)"); LiveActivityManager.shared.endAll() }; activeServerId = id; persistServers(); await connectProfile(target) }
    func removeServer(_ id: String) async {
        servers.removeAll { $0.id == id }; let cache = chatCache; let outbox = messageOutbox; Task { await cache.removeScope("profile:\(id)"); outbox.removeScope("profile:\(id)") }; let removingActive = activeServerId == id; if removingActive { activeServerId = servers.first?.id }; persistServers(); guard removingActive else { return }; LiveActivityManager.shared.endAll()
        if let next = servers.first { await connectProfile(next) } else {
            stopPresenceHeartbeat(sendIdleIfFocused: true); resetAllTelegramP0State()
            connSeq += 1; sseGen += 1; cancelAllMessageRetries(); cancelAllPersistTasks(); resetInMemoryOutbox(); derivedCache.resetAll(); activeCacheScope = nil; hydratedMessageBots = []; syncedMessageBots = []; messageGapBots = []; messageEtags = [:]; bootstrapEtag = ""; projectsEtag = ""; stream.stop(); desktopStream.stopNow(); desktopStream.clearFallbackCache(); await Tunnel.stop(); baseURL = ""; authToken = ""; PushManager.shared.configureConnection(base: "", token: ""); bots = []; msgs = [:]; liveMessageIds = [:]; messageSyncSeq = [:]; loadingMessageBots = []; last = [:]; clearPendingStreamChunks(); clearAllBotLiveChannels(); clearAllTaskLiveChannels(includeEvents: false); expandedLiveTurnIds = []; expandedAgentReplyIds = []; expandedBubbleIds = []; taskUnsequencedToolTick = [:]; taskFetchedMaxSeq = [:]; cacheWindowProfiles = []; activeCacheProbes = []; contextStats = nil; projects = []; projectStatuses = [:]; projectsLoading = false; projectsSyncingIds = []; projectsSyncingAll = false; vaultStatus = nil; vaultItems = []; vaultLoading = false
            pendingPinnedSync = nil; pinnedSyncTask?.cancel(); pinnedSyncTask = nil; settings = nil; pinnedBotIds = []; serverInfo = nil; desktopClientSameHost = nil; unsupportedCaps = []; dismissedCompatProto = 0; connState = .idle; connError = ""
        }
    }
    func connectManagedEndpoint(url rawURL: String, token: String, isRemote: Bool) async {
        let connectStartedAt = CFAbsoluteTimeGetCurrent()
        let cleanURL = normalizeEndpointURL(rawURL); guard !cleanURL.isEmpty else { disconnectManagedEndpoint(); return }
        if managedMode && connState == .connected && cleanURL == baseURL && managedIsRemote == isRemote { if token != authToken { let seq = connSeq; authToken = token; if !ephemeralPrefs { PushManager.shared.configureConnection(base: cleanURL, token: token) }; startStream(cleanURL, token); Task { try? await self.refreshBots(); guard seq == self.connSeq else { return }; self.refreshSecondaryState(bots: self.bots, seq: seq) } }; return }
        connSeq += 1; let seq = connSeq; cancelAllMessageRetries(); stream.stop(); desktopStream.stopNow(); desktopStream.clearFallbackCache(); managedMode = true; managedIsRemote = isRemote; desktopClientSameHost = nil; online = false; usingStandby = false; isTailcat = false; isTailscale = false; connState = .connecting; connError = ""; baseURL = cleanURL; authToken = token
        do {
            let client = APIClient(base: cleanURL, token: token); let (data, boot, msgSnapshot) = try await fetchBootstrapOrBots(client: client, targetScope: activeCacheScope); guard seq == connSeq else { return }; serverInfo = data.server; unsupportedCaps = []; let list = data.bots ?? []; let nextScope: String? = ephemeralPrefs ? nil : resolveManagedCacheScope(serverInfo: data.server, baseURL: cleanURL, isRemote: isRemote); let prevScope = activeCacheScope; let sameScope = (nextScope != nil && nextScope == prevScope); let switchingScope = (prevScope != nil && prevScope != nextScope); let validIds = Set(list.map(\.id)); bots = list
            if switchingScope { pendingPinnedSync = nil; pinnedSyncTask?.cancel(); pinnedSyncTask = nil; pinnedBotIds = []; settings = nil } else if let s = settings { reconcilePinnedBotsFromSettings(s) }
            if !sameScope { cancelAllPersistTasks(); resetInMemoryOutbox(); derivedCache.resetAll(); msgs = [:]; liveMessageIds = [:]; messageSyncSeq = [:]; loadingMessageBots = []; last = [:]; hydratedMessageBots = []; messageGapBots = []; messageEtags = [:] } else { for key in Array(msgs.keys) where !validIds.contains(key) { msgs.removeValue(forKey: key) }; for key in Array(messageSyncSeq.keys) where !validIds.contains(key) { messageSyncSeq.removeValue(forKey: key) }; loadingMessageBots = loadingMessageBots.intersection(validIds); for key in Array(last.keys) where !validIds.contains(key) { last.removeValue(forKey: key) }; hydratedMessageBots = hydratedMessageBots.intersection(validIds); messageGapBots = messageGapBots.intersection(validIds); messageEtags = messageEtags.filter { validIds.contains($0.key) } }
            sseGen += 1; syncedMessageBots = []; activeCacheScope = nextScope
            if !sameScope { unread = [:] } else { unread = unread.filter { validIds.contains($0.key) }; for b in list { reconcileBotOutboxFromQueuedItems(botId: b.id, queuedItems: b.queuedItems) } }
            routines = [:]; pinnedArtifacts = [:]; tasks = [:]; wakeupsByTarget = [:]; taskUnsequencedToolTick = [:]; taskFetchedMaxSeq = [:]; clearPendingStreamChunks(); clearAllBotLiveChannels(); clearAllTaskLiveChannels(includeEvents: true); expandedLiveTurnIds = []; expandedAgentReplyIds = []; expandedBubbleIds = []; syncLiveTurns(from: list); for b in list { if let pw = b.pendingWakeups { wakeupsByTarget[wakeupKey(targetKind: "bot", targetId: b.id)] = pw } }; ripples = [:]; ripplePosts = [:]; rippleEventSeq = [:]; rippleFetchedMaxSeq = [:]; cacheWindowProfiles = []; activeCacheProbes = []; contextStats = nil; projects = []; projectStatuses = [:]; projectsLoading = false; projectsSyncingIds = []; projectsSyncingAll = false; vaultStatus = nil; vaultItems = []; vaultLoading = false; resetModelsCache()
            if !ephemeralPrefs, let nextScope, !nextScope.isEmpty { let env = ProcessInfo.processInfo.environment; if (env["PEBBLE_DATA_DIR"] ?? "").isEmpty && (env["BOT_HUB_DATA_DIR"] ?? "").isEmpty { UserDefaults.standard.set(nextScope, forKey: "pebble.mac.lastCacheScope") } }
            managedStatusText = ""; connState = .connected; connError = ""
            if let boot {
                stream.seedBootstrapCursor(base: cleanURL, eventCursor: boot.eventCursor, eventSeq: boot.eventSeq)
            }
            startStream(cleanURL, token)
            if let boot {
                let activeHandled = applyBootstrapSecondary(boot, bots: list, validIds: validIds, seq: seq, messageFetchSnapshot: msgSnapshot)
                if !activeHandled, let bid = activeChat, validIds.contains(bid) { scheduleMessageLoadWithRetry(bid, force: true) }
            } else {
                if let bid = activeChat, validIds.contains(bid) { scheduleMessageLoadWithRetry(bid, force: true) }
                refreshSecondaryState(bots: list, seq: seq, skipPreviewFor: activeChat, previewsIncluded: data.botPreviewsIncluded == true)
            }
            applyBotPreviews(from: list)
            ClientDiagnosticsLogger.shared.attach(hub: self); ClientDiagnosticsLogger.shared.log("info", category: "conn", "connected to managed endpoint", fields: ["remote": isRemote ? "true" : "false"]); let connectMs = max(0, Int((CFAbsoluteTimeGetCurrent() - connectStartedAt) * 1000)); ClientDiagnosticsLogger.shared.log(connectMs >= 1500 ? "warn" : "info", category: "perf", "hub_connect_perf (\(connectMs)ms)", fields: ["connectMs": "\(connectMs)", "transport": isRemote ? "managed_remote" : "managed_local", "remote": isRemote ? "true" : "false"]); ClientDiagnosticsLogger.shared.recordColdStartIfNeeded(stage: "managed_connected"); mergePendingRemoteUnread(validBotIds: validIds); syncAppBadge(); refreshPresence(force: true)
            if !ephemeralPrefs { PushManager.shared.activeChatBotId = { [weak self] in self?.activeChat }; PushManager.shared.configureConnection(base: cleanURL, token: token) }
            persistBotSnapshotImmediate()
            scheduleBackgroundChatCacheHydration(scope: nextScope, bots: list, seq: seq)
        } catch {
            guard seq == connSeq else { return }
            #if os(macOS)
            if !isRemote && !ephemeralPrefs,
               let hubErr = error as? HubError,
               hubErr.unauthorized {
                if !DesktopHostManager.shared.ready && DesktopHostManager.shared.isStarting {
                    _ = await DesktopHostManager.shared.waitUntilReady(maxWaitMs: 3000)
                }
                if DesktopHostManager.shared.ready {
                    await DesktopHostManager.shared.refreshStatus(forceTokenRefresh: true)
                    guard seq == connSeq else { return }
                    let snap = DesktopHostManager.shared.snapshot
                    let snapURL = normalizeEndpointURL(snap.activeUrl)
                    if !snapURL.isEmpty, snapURL == cleanURL, snap.activeToken != token {
                        await connectManagedEndpoint(url: snapURL, token: snap.activeToken, isRemote: false)
                        return
                    }
                }
            }
            #endif
            handleConnectError(error)
        }
    }
    func disconnectManagedEndpoint() {
        stopPresenceHeartbeat(sendIdleIfFocused: true); resetAllTelegramP0State()
        connSeq += 1; sseGen += 1; composerPredEpochs.removeAll(keepingCapacity: false); resetComposerPredictionTriggerState(); cancelAllMessageRetries(); cancelAllPersistTasks(); resetInMemoryOutbox(); derivedCache.resetAll(); activeCacheScope = nil; hydratedMessageBots = []; syncedMessageBots = []; messageGapBots = []; messageEtags = [:]; bootstrapEtag = ""; projectsEtag = ""; stream.stop(); desktopStream.stopNow(); desktopStream.clearFallbackCache(); online = false; managedIsRemote = false; baseURL = ""; authToken = ""; PushManager.shared.configureConnection(base: "", token: ""); LiveActivityManager.shared.endAll(); bots = []; msgs = [:]; liveMessageIds = [:]; messageSyncSeq = [:]; loadingMessageBots = []; last = [:]; unread = [:]; resetModelsCache(); routines = [:]; pinnedArtifacts = [:]; tasks = [:]; wakeupsByTarget = [:]; taskUnsequencedToolTick = [:]; taskFetchedMaxSeq = [:]; rippleFetchedMaxSeq = [:]; clearPendingStreamChunks(); clearAllBotLiveChannels(); clearAllTaskLiveChannels(includeEvents: true); expandedLiveTurnIds = []; expandedAgentReplyIds = []; expandedBubbleIds = []; ripples = [:]; ripplePosts = [:]; rippleEventSeq = [:]; takeovers = []; questions = []; secrets = []; approvals = []
        syncAppBadge(force: true); cacheWindowProfiles = []; activeCacheProbes = []; contextStats = nil; projects = []; projectStatuses = [:]; projectsLoading = false; projectsSyncingIds = []; projectsSyncingAll = false; vaultStatus = nil; vaultItems = []; vaultLoading = false; pendingPinnedSync = nil; pinnedSyncTask?.cancel(); pinnedSyncTask = nil; settings = nil; meshStatus = nil; clusterStatus = nil; serverInfo = nil; clusterActiveHostId = ""; desktopClientSameHost = nil; unsupportedCaps = []; dismissedCompatProto = 0; updateStatus = nil; updateChecking = false; localEmbedStatus = nil; managedStatusText = ""; connState = .idle; connError = ""
    }
    func reconnect(silent: Bool = false) async {
        if silent { beginSilentReconnectGate() }
        defer { if silent { endSilentReconnectGate() } }
        if managedMode {
            #if os(macOS)
            if !managedIsRemote && !ephemeralPrefs && DesktopHostManager.shared.ready {
                await DesktopHostManager.shared.refreshStatus(forceTokenRefresh: true)
                let snap = DesktopHostManager.shared.snapshot
                let snapURL = normalizeEndpointURL(snap.activeUrl)
                if !snapURL.isEmpty {
                    await connectManagedEndpoint(url: snapURL, token: snap.activeToken, isRemote: false)
                    return
                }
            }
            #endif
            if !baseURL.isEmpty {
                await connectManagedEndpoint(url: baseURL, token: authToken, isRemote: managedIsRemote)
            } else {
                connState = .connecting; connError = ""; await onManagedRetry?()
            }
            return
        }
        if let s = activeServer { await connectProfile(s, silent: silent) }
    }
}
