import Foundation

struct QuotaAlertAliasTarget: Identifiable, Equatable, Hashable {
    let key: String
    let label: String
    var id: String { key }
}

struct QuotaMachineTarget: Identifiable, Equatable, Hashable {
    let peerId: String
    let name: String
    let offline: Bool
    var id: String { peerId }

    init(peerId: String, name: String, offline: Bool = false) {
        self.peerId = peerId
        self.name = name
        self.offline = offline
    }
}

enum QuotaAccountIdentityKind: Equatable, Hashable {
    case email
    case team
    case account
    case alias
    case hostFallback
}

struct QuotaAccountIdentity: Equatable, Hashable {
    let dedupKey: String
    let kind: QuotaAccountIdentityKind
    let displayAccount: String?
    let unaliasedHostName: String?
}

struct QuotaAccountSourceHost: Identifiable, Equatable, Hashable {
    let peerId: String
    let peerName: String
    let offline: Bool
    let fetchedAt: String?
    var id: String { peerId }

    init(peerId: String, peerName: String, offline: Bool = false, fetchedAt: String? = nil) {
        self.peerId = peerId
        self.peerName = peerName
        self.offline = offline
        self.fetchedAt = fetchedAt
    }
}

struct QuotaAccountPartialIssue: Identifiable, Equatable, Hashable {
    let peerId: String
    let peerName: String
    let status: String
    let error: String?
    var id: String { "\(peerId):\(status)" }
}

struct QuotaAccountCard: Identifiable, Equatable {
    let id: String
    let harnessId: String
    let label: String
    let identityKind: QuotaAccountIdentityKind
    let displayAccount: String?
    let unaliasedHostName: String?
    let sourceHosts: [QuotaAccountSourceHost]
    let allOffline: Bool
    let offlineHostNames: [String]
    let primaryPeerId: String
    let primaryPeerName: String
    let plan: String?
    let groups: [QuotaGroup]
    let credits: QuotaCreditBalance?
    let fetchedAt: String?
    let isSyntheticReset: Bool
    let partialIssues: [QuotaAccountPartialIssue]
}

enum QuotaCollapsedIssueKind: Equatable, Hashable {
    case nodeError
    case needsLogin
    case engineError

    var sortRank: Int {
        switch self {
        case .nodeError: return 0
        case .needsLogin: return 1
        case .engineError: return 2
        }
    }
}

struct QuotaCollapsedIssue: Identifiable, Equatable, Hashable {
    let id: String
    let peerId: String
    let peerName: String
    let harnessId: String?
    let harnessLabel: String?
    let account: String?
    let kind: QuotaCollapsedIssueKind
    let error: String?
}

struct QuotaAccountAggregation: Equatable {
    let cards: [QuotaAccountCard]
    let collapsedIssues: [QuotaCollapsedIssue]
    let aliasTargets: [QuotaAlertAliasTarget]
    let latestFetchedAt: Date?
    let hasAnyResponse: Bool
    let allLoadedEmpty: Bool
}

func looksLikeQuotaEmail(_ raw: String) -> Bool {
    let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !s.isEmpty else { return false }
    if s.rangeOfCharacter(from: .whitespacesAndNewlines) != nil { return false }
    let parts = s.split(separator: "@", omittingEmptySubsequences: false)
    guard parts.count == 2 else { return false }
    let local = parts[0]
    let domain = parts[1]
    guard !local.isEmpty, !domain.isEmpty else { return false }
    guard let dotIdx = domain.firstIndex(of: ".") else { return false }
    return dotIdx > domain.startIndex && domain.index(after: dotIdx) < domain.endIndex
}

func parseGrokTeamID(_ raw: String) -> String? {
    let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    guard s.count > 5 else { return nil }
    let prefix = s.prefix(5).lowercased()
    guard prefix == "team:" else { return nil }
    let teamId = String(s.dropFirst(5)).trimmingCharacters(in: .whitespacesAndNewlines)
    guard !teamId.isEmpty, teamId.rangeOfCharacter(from: .whitespacesAndNewlines) == nil else { return nil }
    return teamId
}

func looksLikeQuotaSecretToken(_ raw: String) -> Bool {
    let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    let low = s.lowercased()
    if low.hasPrefix("sk-") || low.hasPrefix("xai-") || low.hasPrefix("pk-") || low.hasPrefix("rk-") || low.hasPrefix("ghp_") || low.hasPrefix("gho_") || low.hasPrefix("gsk_") || low.hasPrefix("aiza") || low.hasPrefix("bearer ") {
        return true
    }
    return false
}

private func stripQuotaHostPrefix(_ raw: String) -> String {
    let s = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    if s.lowercased().hasPrefix("host:") {
        return String(s.dropFirst(5)).trimmingCharacters(in: .whitespacesAndNewlines)
    }
    return s
}

func lookupQuotaAccountAlias(peerId: String, harnessId: String, aliases: [String: String]) -> String {
    guard !aliases.isEmpty else { return "" }
    let pID = peerId.trimmingCharacters(in: .whitespacesAndNewlines)
    let barePeer = stripQuotaHostPrefix(pID)
    let rawHID = harnessId.trimmingCharacters(in: .whitespacesAndNewlines)
    let hID = rawHID.lowercased()
    guard !barePeer.isEmpty, !hID.isEmpty else { return "" }

    if let v = aliases["\(pID):\(hID)"]?.trimmingCharacters(in: .whitespacesAndNewlines), !v.isEmpty {
        return v
    }
    if let v = aliases["\(pID):\(rawHID)"]?.trimmingCharacters(in: .whitespacesAndNewlines), !v.isEmpty {
        return v
    }
    if barePeer != pID, let v = aliases["\(barePeer):\(hID)"]?.trimmingCharacters(in: .whitespacesAndNewlines), !v.isEmpty {
        return v
    }
    let targetLower = "\(barePeer.lowercased()):\(hID)"
    for (k, v) in aliases {
        let ck = stripQuotaHostPrefix(k).lowercased()
        if ck == targetLower {
            let trimmed = v.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty {
                return trimmed
            }
        }
    }
    return ""
}

func resolveQuotaAccountIdentity(
    harnessId: String,
    peerId: String,
    peerName: String,
    rawAccount: String?,
    aliases: [String: String]
) -> QuotaAccountIdentity {
    let hID = harnessId.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let pID = peerId.trimmingCharacters(in: .whitespacesAndNewlines)
    let hostLabel = peerName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? pID : peerName.trimmingCharacters(in: .whitespacesAndNewlines)
    let acct = (rawAccount ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    let alias = lookupQuotaAccountAlias(peerId: pID, harnessId: harnessId, aliases: aliases)

    if looksLikeQuotaEmail(acct) {
        let norm = acct.lowercased()
        return QuotaAccountIdentity(
            dedupKey: "\(hID)|email:\(norm)",
            kind: .email,
            displayAccount: alias.isEmpty ? norm : alias,
            unaliasedHostName: nil
        )
    }

    if hID == "grok", let teamId = parseGrokTeamID(acct) {
        let normTeam = teamId.lowercased()
        return QuotaAccountIdentity(
            dedupKey: "\(hID)|team:\(normTeam)",
            kind: .team,
            displayAccount: alias.isEmpty ? "team:\(teamId)" : alias,
            unaliasedHostName: nil
        )
    }

    if (hID == "agy" || hID == "codex") && !acct.isEmpty && !looksLikeQuotaSecretToken(acct) {
        let norm = acct.lowercased()
        return QuotaAccountIdentity(
            dedupKey: "\(hID)|acct:\(norm)",
            kind: .account,
            displayAccount: alias.isEmpty ? norm : alias,
            unaliasedHostName: nil
        )
    }

    if !alias.isEmpty {
        return QuotaAccountIdentity(
            dedupKey: "\(hID)|alias:\(alias.lowercased())",
            kind: .alias,
            displayAccount: alias,
            unaliasedHostName: nil
        )
    }

    return QuotaAccountIdentity(
        dedupKey: "\(hID)|host:\(pID.lowercased())",
        kind: .hostFallback,
        displayAccount: nil,
        unaliasedHostName: hostLabel
    )
}

func mergeQuotaHistoryPoints(_ seriesList: [[QuotaHistoryPoint]]) -> [QuotaHistoryPoint] {
    struct TimedPoint {
        let date: Date
        let ts: String
        let pct: Double
    }
    var all: [TimedPoint] = []
    for series in seriesList {
        for pt in series {
            guard let dt = parseISO(pt.ts), !pt.remainingPercent.isNaN else { continue }
            let clamped = max(0.0, min(100.0, pt.remainingPercent))
            all.append(TimedPoint(date: dt, ts: pt.ts, pct: clamped))
        }
    }
    guard !all.isEmpty else { return [] }
    all.sort { a, b in
        if a.date != b.date { return a.date < b.date }
        return a.pct < b.pct
    }
    var merged: [TimedPoint] = []
    merged.reserveCapacity(all.count)
    for pt in all {
        if let last = merged.last, abs(pt.date.timeIntervalSince(last.date)) < 1.0 {
            if pt.pct < last.pct {
                merged[merged.count - 1] = pt
            }
        } else {
            merged.append(pt)
        }
    }
    return merged.map { QuotaHistoryPoint(ts: $0.ts, remainingPercent: $0.pct) }
}

private struct QuotaHostObservation {
    let machine: QuotaMachineTarget
    let quota: HarnessQuota
    let identity: QuotaAccountIdentity
    let effectiveFetchedAt: String?
    let effectiveFetchedDate: Date
    let syntheticBucketCount: Int
    let totalBucketCount: Int

    var isAllSynthetic: Bool {
        totalBucketCount > 0 && syntheticBucketCount == totalBucketCount
    }

    var hasAnySynthetic: Bool {
        syntheticBucketCount > 0
    }
}

private func isHigherPriorityObservation(_ lhs: QuotaHostObservation, _ rhs: QuotaHostObservation) -> Bool {
    if lhs.machine.offline != rhs.machine.offline {
        return !lhs.machine.offline
    }
    if lhs.isAllSynthetic != rhs.isAllSynthetic {
        return !lhs.isAllSynthetic
    }
    if lhs.hasAnySynthetic != rhs.hasAnySynthetic {
        return !lhs.hasAnySynthetic
    }
    if lhs.effectiveFetchedDate != rhs.effectiveFetchedDate {
        return lhs.effectiveFetchedDate > rhs.effectiveFetchedDate
    }
    let nameCmp = lhs.machine.name.localizedCaseInsensitiveCompare(rhs.machine.name)
    if nameCmp != .orderedSame {
        return nameCmp == .orderedAscending
    }
    return lhs.machine.peerId.lowercased() < rhs.machine.peerId.lowercased()
}

private func normalizedGroupKey(_ group: QuotaGroup) -> String {
    let rawId = (group.id ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    if !rawId.isEmpty { return rawId.lowercased() }
    return group.name.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
}

private func normalizedBucketKey(_ bucket: QuotaBucket) -> String {
    let rawId = bucket.id.trimmingCharacters(in: .whitespacesAndNewlines)
    if !rawId.isEmpty { return rawId.lowercased() }
    return bucket.label.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
}

private func mergeQuotaGroups(from rankedObservations: [QuotaHostObservation]) -> [QuotaGroup] {
    struct BucketCandidate {
        let bucket: QuotaBucket
        let obs: QuotaHostObservation
    }
    struct GroupAccumulator {
        var template: QuotaGroup
        var bucketOrder: [String] = []
        var bucketsByKey: [String: [BucketCandidate]] = [:]
    }

    var groupOrder: [String] = []
    var groupsByKey: [String: GroupAccumulator] = [:]

    for obs in rankedObservations {
        for group in obs.quota.groups ?? [] {
            let gKey = normalizedGroupKey(group)
            if groupsByKey[gKey] == nil {
                groupOrder.append(gKey)
                groupsByKey[gKey] = GroupAccumulator(template: group)
            }
            for bucket in group.buckets {
                let bKey = normalizedBucketKey(bucket)
                if groupsByKey[gKey]?.bucketsByKey[bKey] == nil {
                    groupsByKey[gKey]?.bucketOrder.append(bKey)
                    groupsByKey[gKey]?.bucketsByKey[bKey] = []
                }
                groupsByKey[gKey]?.bucketsByKey[bKey]?.append(BucketCandidate(bucket: bucket, obs: obs))
            }
        }
    }

    func isBetterBucketCandidate(_ lhs: BucketCandidate, _ rhs: BucketCandidate) -> Bool {
        let lSynth = lhs.bucket.syntheticReset == true
        let rSynth = rhs.bucket.syntheticReset == true
        if lSynth != rSynth { return !lSynth }

        let lHasData = lhs.bucket.remainingPercent != nil
        let rHasData = rhs.bucket.remainingPercent != nil
        if lHasData != rHasData { return lHasData }

        if lhs.obs.effectiveFetchedDate != rhs.obs.effectiveFetchedDate {
            return lhs.obs.effectiveFetchedDate > rhs.obs.effectiveFetchedDate
        }
        return lhs.obs.machine.peerId.lowercased() < rhs.obs.machine.peerId.lowercased()
    }

    var result: [QuotaGroup] = []
    result.reserveCapacity(groupOrder.count)

    for gKey in groupOrder {
        guard let acc = groupsByKey[gKey] else { continue }
        var mergedBuckets: [QuotaBucket] = []
        mergedBuckets.reserveCapacity(acc.bucketOrder.count)

        for bKey in acc.bucketOrder {
            guard let candidates = acc.bucketsByKey[bKey], !candidates.isEmpty else { continue }
            let sortedCandidates = candidates.sorted(by: isBetterBucketCandidate)
            var winning = sortedCandidates[0].bucket

            let winningResetDate = winning.resetAt.flatMap(parseISO)
            var historySeries: [[QuotaHistoryPoint]] = []
            for cand in sortedCandidates {
                if cand.bucket.syntheticReset == true { continue }
                if let winReset = winningResetDate,
                   let candReset = cand.bucket.resetAt.flatMap(parseISO),
                   candReset.timeIntervalSince(winReset) < -300.0 {
                    continue
                }
                if let hist = cand.bucket.history, !hist.isEmpty {
                    historySeries.append(hist)
                } else if cand.bucket.disabled != true,
                          let rem = cand.bucket.remainingPercent,
                          let ts = cand.obs.effectiveFetchedAt,
                          parseISO(ts) != nil {
                    historySeries.append([QuotaHistoryPoint(ts: ts, remainingPercent: rem)])
                }
            }
            let mergedHistory = mergeQuotaHistoryPoints(historySeries)
            winning.history = mergedHistory.isEmpty ? winning.history : mergedHistory
            mergedBuckets.append(winning)
        }

        var mergedGroup = acc.template
        mergedGroup.buckets = mergedBuckets
        result.append(mergedGroup)
    }

    return result
}

func aggregateQuotaAccounts(
    machines: [QuotaMachineTarget],
    byNode: [String: HarnessQuotasResp],
    nodeErrors: [String: String],
    accountAliases: [String: String]? = nil
) -> QuotaAccountAggregation {
    var effectiveAliases: [String: String] = [:]
    if let explicitAliases = accountAliases {
        for (k, v) in explicitAliases {
            let trimmed = v.trimmingCharacters(in: .whitespacesAndNewlines)
            if !trimmed.isEmpty {
                effectiveAliases[k] = trimmed
            }
        }
    } else {
        for m in machines {
            if let respAliases = byNode[m.peerId]?.accountAliases {
                for (k, v) in respAliases {
                    let trimmed = v.trimmingCharacters(in: .whitespacesAndNewlines)
                    if !trimmed.isEmpty {
                        effectiveAliases[k] = trimmed
                    }
                }
            }
        }
    }

    var liveByKey: [String: [QuotaHostObservation]] = [:]
    var issuesByKey: [String: [QuotaHostObservation]] = [:]
    var collapsedIssues: [QuotaCollapsedIssue] = []
    var aliasTargetsByKey: [String: QuotaAlertAliasTarget] = [:]
    var latestFetchedAt: Date?
    var hasAnyResponse = false

    for m in machines {
        if !m.offline, let rawErr = nodeErrors[m.peerId]?.trimmingCharacters(in: .whitespacesAndNewlines), !rawErr.isEmpty {
            collapsedIssues.append(
                QuotaCollapsedIssue(
                    id: "node:\(m.peerId.lowercased())",
                    peerId: m.peerId,
                    peerName: m.name,
                    harnessId: nil,
                    harnessLabel: nil,
                    account: nil,
                    kind: .nodeError,
                    error: rawErr
                )
            )
        }

        guard let resp = byNode[m.peerId] else { continue }
        hasAnyResponse = true
        let respDate = parseISO(resp.fetchedAt)
        if let respDate, latestFetchedAt == nil || respDate > latestFetchedAt! {
            latestFetchedAt = respDate
        }

        for q in resp.quotas where q.installed {
            let effISO: String? = {
                let qISO = (q.fetchedAt ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
                if !qISO.isEmpty, parseISO(qISO) != nil { return qISO }
                let rISO = resp.fetchedAt.trimmingCharacters(in: .whitespacesAndNewlines)
                return rISO.isEmpty ? nil : rISO
            }()
            let effDate = effISO.flatMap(parseISO) ?? respDate ?? .distantPast
            if effDate != .distantPast, latestFetchedAt == nil || effDate > latestFetchedAt! {
                latestFetchedAt = effDate
            }

            let allBuckets = (q.groups ?? []).flatMap(\.buckets)
            let synthCount = allBuckets.filter { $0.syntheticReset == true }.count
            let identity = resolveQuotaAccountIdentity(
                harnessId: q.harnessId,
                peerId: m.peerId,
                peerName: m.name,
                rawAccount: q.account,
                aliases: effectiveAliases
            )
            let obs = QuotaHostObservation(
                machine: m,
                quota: q,
                identity: identity,
                effectiveFetchedAt: effISO,
                effectiveFetchedDate: effDate,
                syntheticBucketCount: synthCount,
                totalBucketCount: allBuckets.count
            )

            if q.status == "ok" {
                liveByKey[identity.dedupKey, default: []].append(obs)
                if identity.kind == .alias || identity.kind == .hostFallback {
                    let key = "\(m.peerId):\(q.harnessId)"
                    let hLabel = q.label.isEmpty ? q.harnessId : q.label
                    aliasTargetsByKey[key] = QuotaAlertAliasTarget(
                        key: key,
                        label: "\(m.name) · \(hLabel)"
                    )
                }
            } else if !m.offline && (q.status == "needs_login" || q.status == "error") {
                issuesByKey[identity.dedupKey, default: []].append(obs)
            }
        }
    }

    var cards: [QuotaAccountCard] = []
    cards.reserveCapacity(liveByKey.count)

    for (dedupKey, rawObsList) in liveByKey {
        let ranked = rawObsList.sorted(by: isHigherPriorityObservation)
        guard let primary = ranked.first else { continue }

        let mergedGroups = mergeQuotaGroups(from: ranked)
        let mergedCredits = ranked.first(where: { $0.quota.credits != nil })?.quota.credits
        let resolvedPlan = ranked.first(where: { !($0.quota.plan ?? "").trimmingCharacters(in: .whitespacesAndNewlines).isEmpty })?.quota.plan
        let resolvedLabel = ranked.first(where: { !$0.quota.label.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty })?.quota.label ?? primary.quota.harnessId

        var hostsByPeer: [String: QuotaAccountSourceHost] = [:]
        for obs in ranked {
            let pKey = obs.machine.peerId.lowercased()
            if hostsByPeer[pKey] == nil {
                hostsByPeer[pKey] = QuotaAccountSourceHost(
                    peerId: obs.machine.peerId,
                    peerName: obs.machine.name,
                    offline: obs.machine.offline,
                    fetchedAt: obs.effectiveFetchedAt
                )
            }
        }
        let sortedHosts = hostsByPeer.values.sorted { a, b in
            let cmp = a.peerName.localizedCaseInsensitiveCompare(b.peerName)
            if cmp != .orderedSame { return cmp == .orderedAscending }
            return a.peerId.lowercased() < b.peerId.lowercased()
        }
        let offlineHostNames = sortedHosts.filter(\.offline).map(\.peerName)
        let allOffline = !sortedHosts.isEmpty && sortedHosts.allSatisfy(\.offline)

        var partialIssues: [QuotaAccountPartialIssue] = []
        if let matchedIssues = issuesByKey[dedupKey] {
            var seenIssuePeers: Set<String> = []
            for issueObs in matchedIssues {
                let pKey = issueObs.machine.peerId.lowercased()
                guard seenIssuePeers.insert(pKey).inserted else { continue }
                let errMsg = issueObs.quota.error?.trimmingCharacters(in: .whitespacesAndNewlines)
                partialIssues.append(
                    QuotaAccountPartialIssue(
                        peerId: issueObs.machine.peerId,
                        peerName: issueObs.machine.name,
                        status: issueObs.quota.status,
                        error: (errMsg?.isEmpty == false) ? errMsg : nil
                    )
                )
            }
            partialIssues.sort { a, b in
                let cmp = a.peerName.localizedCaseInsensitiveCompare(b.peerName)
                if cmp != .orderedSame { return cmp == .orderedAscending }
                return a.peerId.lowercased() < b.peerId.lowercased()
            }
        }

        let displayAccount: String? = primary.identity.displayAccount
        let unaliasedHost: String? = primary.identity.kind == .hostFallback ? primary.identity.unaliasedHostName : nil

        cards.append(
            QuotaAccountCard(
                id: dedupKey,
                harnessId: primary.quota.harnessId,
                label: resolvedLabel,
                identityKind: primary.identity.kind,
                displayAccount: displayAccount,
                unaliasedHostName: unaliasedHost,
                sourceHosts: sortedHosts,
                allOffline: allOffline,
                offlineHostNames: offlineHostNames,
                primaryPeerId: primary.machine.peerId,
                primaryPeerName: primary.machine.name,
                plan: resolvedPlan,
                groups: mergedGroups,
                credits: mergedCredits,
                fetchedAt: primary.effectiveFetchedAt,
                isSyntheticReset: primary.isAllSynthetic,
                partialIssues: partialIssues
            )
        )
    }

    for (dedupKey, issueObsList) in issuesByKey where liveByKey[dedupKey] == nil {
        for obs in issueObsList {
            let kind: QuotaCollapsedIssueKind = obs.quota.status == "needs_login" ? .needsLogin : .engineError
            let hLabel = obs.quota.label.isEmpty ? obs.quota.harnessId : obs.quota.label
            let acct = obs.quota.account?.trimmingCharacters(in: .whitespacesAndNewlines)
            let safeAcct: String? = (acct != nil && !acct!.isEmpty && !looksLikeQuotaSecretToken(acct!)) ? acct : nil
            let errMsg = obs.quota.error?.trimmingCharacters(in: .whitespacesAndNewlines)
            collapsedIssues.append(
                QuotaCollapsedIssue(
                    id: "engine:\(obs.machine.peerId.lowercased()):\(obs.quota.harnessId.lowercased()):\(obs.quota.status)",
                    peerId: obs.machine.peerId,
                    peerName: obs.machine.name,
                    harnessId: obs.quota.harnessId,
                    harnessLabel: hLabel,
                    account: safeAcct,
                    kind: kind,
                    error: (errMsg?.isEmpty == false) ? errMsg : nil
                )
            )
        }
    }

    cards.sort { a, b in
        let lCmp = a.label.localizedCaseInsensitiveCompare(b.label)
        if lCmp != .orderedSame { return lCmp == .orderedAscending }
        let aSub = a.displayAccount ?? a.unaliasedHostName ?? ""
        let bSub = b.displayAccount ?? b.unaliasedHostName ?? ""
        let sCmp = aSub.localizedCaseInsensitiveCompare(bSub)
        if sCmp != .orderedSame { return sCmp == .orderedAscending }
        return a.id < b.id
    }

    collapsedIssues.sort { a, b in
        let pCmp = a.peerName.localizedCaseInsensitiveCompare(b.peerName)
        if pCmp != .orderedSame { return pCmp == .orderedAscending }
        if a.kind.sortRank != b.kind.sortRank { return a.kind.sortRank < b.kind.sortRank }
        let hCmp = (a.harnessLabel ?? "").localizedCaseInsensitiveCompare(b.harnessLabel ?? "")
        if hCmp != .orderedSame { return hCmp == .orderedAscending }
        return a.id < b.id
    }

    let sortedAliasTargets = aliasTargetsByKey.values.sorted { a, b in
        let cmp = a.label.localizedCaseInsensitiveCompare(b.label)
        if cmp != .orderedSame { return cmp == .orderedAscending }
        return a.key < b.key
    }

    let onlineMachines = machines.filter { !$0.offline }
    let allLoadedEmpty = !machines.isEmpty
        && onlineMachines.allSatisfy { byNode[$0.peerId] != nil }
        && cards.isEmpty
        && collapsedIssues.isEmpty

    return QuotaAccountAggregation(
        cards: cards,
        collapsedIssues: collapsedIssues,
        aliasTargets: sortedAliasTargets,
        latestFetchedAt: latestFetchedAt,
        hasAnyResponse: hasAnyResponse,
        allLoadedEmpty: allLoadedEmpty
    )
}
