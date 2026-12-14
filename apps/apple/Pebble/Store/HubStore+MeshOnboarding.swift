import Foundation
import CryptoKit
#if os(iOS)
import UIKit
#endif

struct MeshInviteRecord: Identifiable, Codable, Equatable {
    var id: String
    var uri: String
    var meshLink: String? = nil
    var tailcatLink: String? = nil
    var channels: [String]? = nil
    var qrUrl: String
    var createdAt: String? = nil
    var expiresAt: String? = nil
    var maxUses: Int? = nil
    var usedCount: Int? = nil

    var effectiveChannels: [String] {
        if let channels, !channels.isEmpty { return channels }
        var out: [String] = []
        if uri.contains("a=") { out.append("lan") }
        if uri.contains("tc=") { out.append("tailcat") }
        if uri.contains("r=") { out.append("relay") }
        return out
    }

    var remainingUses: Int {
        max(0, (maxUses ?? 1) - (usedCount ?? 0))
    }

    var expiresAtDate: Date? {
        guard let raw = expiresAt, !raw.isEmpty else { return nil }
        let f1 = ISO8601DateFormatter()
        f1.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        if let d = f1.date(from: raw) { return d }
        let f2 = ISO8601DateFormatter()
        f2.formatOptions = [.withInternetDateTime]
        return f2.date(from: raw)
    }
}

struct MeshInviteUsedEvent: Codable, Equatable, Sendable {
    var inviteId: String
    var deviceName: String
    var os: String? = nil
    var role: String? = nil
    var usedCount: Int
    var maxUses: Int
    var remainingUses: Int
    var exhausted: Bool
    var joinedAt: String? = nil
}

struct LANJoinRequestView: Identifiable, Codable, Equatable {
    var id: String
    var peerId: String
    var name: String
    var os: String? = nil
    var arch: String? = nil
    var role: String
    var priorityTier: String? = nil
    var sasCode: String
    var status: String
    var createdAt: String? = nil
    var expiresAt: String? = nil
}

struct LANJoinPending: Codable, Equatable {
    var id: String
    var status: String
    var sasCode: String
    var expiresAt: String? = nil
    var inviterPeerId: String? = nil
    var inviterName: String? = nil
    var meshId: String? = nil
    var targetLink: String? = nil
}

struct MeshBootstrapPeer: Codable, Equatable {
    var hostId: String? = nil
    var peerId: String? = nil
    var name: String
    var priorityTier: String? = nil
    var link: String? = nil
    var online: Bool? = nil
}

struct MeshJoinBootstrap: Codable, Equatable {
    var meshId: String? = nil
    var remoteHostId: String? = nil
    var inviterPeerId: String? = nil
    var inviterName: String? = nil
    var meshLink: String
    var fallbackLinks: [String]? = nil
    var token: String? = nil
    var role: String? = nil
    var peers: [MeshBootstrapPeer]? = nil
}

struct MeshInviteParsed {
    var peerId: String
    var enrollToken: String
    var addrs: [String]
    var relay: String
    var tailcat: String
    var name: String
    var meshId: String

    var candidateMeshLinks: [String] {
        var out: [String] = []
        let queryParts: [String] = [
            relay.isEmpty ? nil : "relay=\(relay.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? relay)",
            tailcat.isEmpty ? nil : "tailcat=\(tailcat.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? tailcat)",
        ].compactMap { $0 }
        let suffix = queryParts.isEmpty ? "" : "?\(queryParts.joined(separator: "&"))"
        for a in addrs where !a.isEmpty {
            let link = "mesh://\(peerId)@\(a)\(suffix)"
            if !out.contains(link) { out.append(link) }
        }
        if !relay.isEmpty || !tailcat.isEmpty {
            let link = "mesh://\(peerId)\(suffix)"
            if !out.contains(link) { out.append(link) }
        }
        if !tailcat.isEmpty {
            let lowerTC = tailcat.lowercased()
            let tcLink: String
            if lowerTC.hasPrefix("tailcat://") {
                tcLink = tailcat
            } else {
                tcLink = "tailcat://connect/\(tailcat)?port=3789"
            }
            if !out.contains(tcLink) { out.append(tcLink) }
        }
        return out
    }
}

func parseMeshInviteURI(_ raw: String) -> MeshInviteParsed? {
    let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    let lower = trimmed.lowercased()
    guard lower.hasPrefix("pebble://join") || lower.hasPrefix("bothub://join"),
          let comps = URLComponents(string: trimmed) else {
        return nil
    }
    let items = comps.queryItems ?? []
    func q(_ name: String) -> String {
        items.first(where: { $0.name == name })?.value?.trimmingCharacters(in: .whitespacesAndNewlines) ?? ""
    }
    let peerId = q("p")
    guard !peerId.isEmpty else { return nil }
    let addrs = q("a").split(separator: ",").map { String($0).trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
    return MeshInviteParsed(
        peerId: peerId,
        enrollToken: q("t"),
        addrs: addrs,
        relay: q("r"),
        tailcat: q("tc"),
        name: q("n"),
        meshId: q("m")
    )
}

func mobileClientPeerId() -> String {
    let key = "pebble.client.ed25519.pub"
    if let existing = UserDefaults.standard.string(forKey: key), existing.count == 64 {
        return existing
    }
    let priv = Curve25519.Signing.PrivateKey()
    let hex = priv.publicKey.rawRepresentation.map { String(format: "%02x", $0) }.joined()
    UserDefaults.standard.set(hex, forKey: key)
    return hex
}

func mobileClientDeviceName() -> String {
    #if os(iOS)
    return UIDevice.current.name
    #else
    return Host.current().localizedName ?? ProcessInfo.processInfo.hostName
    #endif
}

func randomHexNonce(_ byteCount: Int = 16) -> String {
    var bytes = [UInt8](repeating: 0, count: byteCount)
    _ = SecRandomCopyBytes(kSecRandomDefault, byteCount, &bytes)
    return bytes.map { String(format: "%02x", $0) }.joined()
}

extension HubStore {
    func listMeshInvites() async -> [MeshInviteRecord] {
        struct ListResp: Codable { var invites: [MeshInviteRecord]? }
        let resp: ListResp? = try? await api.call("/api/mesh/invites")
        return resp?.invites ?? []
    }

    func createMeshInvite(ttlSeconds: Int = 600, maxUses: Int = 3) async throws -> MeshInviteRecord {
        try await api.call(
            "/api/mesh/invites",
            method: "POST",
            body: ["ttlSeconds": ttlSeconds, "maxUses": maxUses]
        )
    }

    func ensureActiveMeshInvite(requireTailcat: Bool) async throws -> MeshInviteRecord {
        let now = Date()
        let existing = await listMeshInvites()
        if let reusable = existing.first(where: { inv in
            guard inv.remainingUses > 0 else { return false }
            if let exp = inv.expiresAtDate, exp.timeIntervalSince(now) < 45 { return false }
            if requireTailcat && !inv.effectiveChannels.contains("tailcat") { return false }
            return true
        }) {
            return reusable
        }
        return try await createMeshInvite()
    }

    func fetchMeshInviteQRData(_ invite: MeshInviteRecord) async -> Data? {
        try? await api.raw(invite.qrUrl)
    }

    func refreshLANJoinRequests() async {
        struct ListResp: Codable { var requests: [LANJoinRequestView]? }
        if let resp: ListResp = try? await api.call("/api/mesh/join-requests") {
            lanJoinRequests = resp.requests ?? []
        }
    }

    func approveLANJoinRequest(_ req: LANJoinRequestView) async {
        do {
            let _: OkResp = try await api.call("/api/mesh/join-requests/\(req.id)/approve", method: "POST", body: [:])
            lanJoinRequests.removeAll { $0.id == req.id }
            showToast(t("lanApproveDone", ["name": req.name]))
        } catch {
            showToast(errText(error, t("opFailed")))
        }
    }

    func rejectLANJoinRequest(_ req: LANJoinRequestView) async {
        do {
            let _: OkResp = try await api.call("/api/mesh/join-requests/\(req.id)/reject", method: "POST", body: [:])
            lanJoinRequests.removeAll { $0.id == req.id }
            showToast(t("lanRejectDone", ["name": req.name]))
        } catch {
            showToast(errText(error, t("opFailed")))
        }
    }

    func completeLocalOnboarding(
        deviceName: String,
        priorityTier: String,
        defaultHarness: String? = nil,
        defaultModel: String? = nil
    ) async throws {
        var body: [String: Any] = [
            "onboardingCompleted": true,
            "localSetupCompleted": true,
        ]
        var nodePatch: [String: Any] = [:]
        let cleanName = deviceName.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanName.isEmpty { nodePatch["name"] = cleanName }
        let cleanTier = priorityTier.trimmingCharacters(in: .whitespacesAndNewlines)
        if !cleanTier.isEmpty { nodePatch["priorityTier"] = cleanTier }
        if !nodePatch.isEmpty { body["node"] = nodePatch }
        if let dh = defaultHarness, !dh.isEmpty { body["defaultHarness"] = dh }
        if let dm = defaultModel { body["defaultModel"] = dm }
        let updated: SettingsData = try await api.call("/api/settings", method: "PUT", body: body)
        settings = updated
    }

    func joinMeshViaInvite(rawInvite: String, label: String = "") async throws {
        guard let parsed = parseMeshInviteURI(rawInvite) else {
            throw HubError(message: t("invalidQr"))
        }
        let candidates = parsed.candidateMeshLinks
        guard !candidates.isEmpty else {
            throw HubError(message: t("connFailed"))
        }
        let devName = mobileClientDeviceName()
        let bodyObj: [String: Any] = [
            "enrollToken": parsed.enrollToken,
            "name": devName,
            "os": "ios",
            "role": "client_only",
            "priorityTier": "client_only",
        ]

        var lastErr: Error = HubError(message: t("connFailed"))
        for (idx, cand) in candidates.enumerated() {
            let hasMore = idx + 1 < candidates.count
            let isDirectLAN = cand.lowercased().hasPrefix("mesh://") && cand.contains("@")
            let timeoutNs: UInt64? = hasMore ? (isDirectLAN ? 2_500_000_000 : 6_000_000_000) : nil
            do {
                let (resp, usedCand) = try await attemptJoinCandidate(
                    cand: cand,
                    bodyObj: bodyObj,
                    timeoutNs: timeoutNs
                )
                var bs = resp.bootstrap
                let usedTailcatFallback = usedCand.lowercased().hasPrefix("tailcat://")
                let primaryAddr: String
                if usedTailcatFallback {
                    primaryAddr = usedCand
                    if !bs.meshLink.isEmpty {
                        var fb = bs.fallbackLinks ?? []
                        if !fb.contains(bs.meshLink) { fb.insert(bs.meshLink, at: 0) }
                        bs.fallbackLinks = fb
                    }
                } else {
                    primaryAddr = bs.meshLink.isEmpty ? usedCand : bs.meshLink
                }
                let tok = bs.token ?? ""
                let hostLabel = label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    ? (bs.inviterName?.isEmpty == false ? bs.inviterName! : (parsed.name.isEmpty ? "Pebble" : parsed.name))
                    : label
                try await saveJoinedBootstrapServer(
                    label: hostLabel,
                    primaryAddress: primaryAddr,
                    token: tok,
                    bootstrap: bs
                )
                return
            } catch {
                if let hubErr = error as? HubError,
                   hubErr.code == "invalid_or_expired_invite" || hubErr.status == 401 || hubErr.unauthorized {
                    throw HubError(message: t("meshInviteInvalidOrExpired"))
                }
                lastErr = error
            }
        }
        throw lastErr
    }

    private struct MeshJoinRespEnvelope: Codable {
        var ok: Bool?
        var bootstrap: MeshJoinBootstrap
    }

    private func attemptJoinCandidate(
        cand: String,
        bodyObj: [String: Any],
        timeoutNs: UInt64?
    ) async throws -> (MeshJoinRespEnvelope, String) {
        let runAttempt: @Sendable () async throws -> (MeshJoinRespEnvelope, String) = {
            let tun = try await Tunnel.start(link: cand, token: "")
            let joinAPI = APIClient(base: tun.url, token: "")
            let resp: MeshJoinRespEnvelope = try await joinAPI.call("/api/mesh/join", method: "POST", body: bodyObj)
            return (resp, cand)
        }
        guard let timeoutNs else {
            return try await runAttempt()
        }
        return try await withThrowingTaskGroup(of: (MeshJoinRespEnvelope, String).self) { group in
            group.addTask { try await runAttempt() }
            group.addTask {
                try await Task.sleep(nanoseconds: timeoutNs)
                throw HubError(message: "join candidate timed out")
            }
            defer { group.cancelAll() }
            guard let first = try await group.next() else {
                throw HubError(message: "join candidate failed")
            }
            return first
        }
    }

    func requestMobileLANJoin(peer: LANDiscoveredPeer) async throws -> (pending: LANJoinPending, nonce: String, tunnelUrl: String) {
        let tun = try await Tunnel.start(link: peer.meshLink, token: "")
        let joinAPI = APIClient(base: tun.url, token: "")
        let nonce = randomHexNonce(16)
        let bodyObj: [String: Any] = [
            "name": mobileClientDeviceName(),
            "os": "ios",
            "role": "client_only",
            "priorityTier": "client_only",
            "nonce": nonce,
        ]
        var pending: LANJoinPending = try await joinAPI.call("/api/mesh/join-requests", method: "POST", body: bodyObj)
        pending.targetLink = peer.meshLink
        return (pending, nonce, tun.url)
    }

    func pollMobileLANJoin(pending: LANJoinPending, nonce: String, tunnelUrl: String, label: String = "") async throws -> String {
        let joinAPI = APIClient(base: tunnelUrl, token: "")
        struct PollResp: Codable {
            var id: String
            var status: String
            var sasCode: String?
            var bootstrap: MeshJoinBootstrap?
        }
        let encodedNonce = nonce.addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed) ?? nonce
        let resp: PollResp = try await joinAPI.call("/api/mesh/join-requests/\(pending.id)?nonce=\(encodedNonce)")
        if resp.status == "approved", let bs = resp.bootstrap {
            let primaryAddr = bs.meshLink.isEmpty ? (pending.targetLink ?? "") : bs.meshLink
            let hostLabel = label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                ? (bs.inviterName?.isEmpty == false ? bs.inviterName! : (pending.inviterName ?? "Pebble"))
                : label
            try await saveJoinedBootstrapServer(
                label: hostLabel,
                primaryAddress: primaryAddr,
                token: bs.token ?? "",
                bootstrap: bs
            )
        }
        return resp.status
    }

    private func saveJoinedBootstrapServer(
        label: String,
        primaryAddress: String,
        token: String,
        bootstrap: MeshJoinBootstrap
    ) async throws {
        var fallbacks: [FallbackHost] = []
        for fb in bootstrap.fallbackLinks ?? [] {
            let clean = fb.trimmingCharacters(in: .whitespacesAndNewlines)
            if !clean.isEmpty && clean != primaryAddress && !fallbacks.contains(where: { $0.address == clean }) {
                fallbacks.append(FallbackHost(address: clean, token: token.isEmpty ? nil : token))
            }
        }
        try await addAndConnectServer(
            label: label,
            address: primaryAddress,
            token: token,
            standbyAddress: "",
            standbyToken: ""
        )
        if !fallbacks.isEmpty, let activeId = activeServerId, let idx = servers.firstIndex(where: { $0.id == activeId }) {
            servers[idx].fallbackHosts = fallbacks
            persistServers()
        }
    }
}
