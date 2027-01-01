// GENERATED FROM pebble-kit/sdk/apple/PebbleDesktopKit/Sources/PebbleDesktopKit/PebbleEndpointRacer.swift
// DO NOT EDIT DIRECTLY — run pebble-kit/scripts/sync-apple-mesh.sh to update.

import Foundation

/// Priority tier for Happy Eyeballs multi-endpoint connection racing.
public enum PebbleEndpointRacePriority: Int, Sendable, Comparable {
    /// Tier 0 (0ms): Last-known-good cached reachable route for this profile/host.
    case cachedWinner = 0
    /// Tier 1 (0ms if Tier 0 is empty, else brief head-start): Direct LAN HTTP / Bonjour / LAN QUIC.
    case lanDirect = 1
    /// Tier 2 (staggered behind LAN, or immediate early-advance on LAN failure): WAN / Relay / Tailcat / Tailscale.
    case remoteFallback = 2

    public static func < (lhs: PebbleEndpointRacePriority, rhs: PebbleEndpointRacePriority) -> Bool {
        lhs.rawValue < rhs.rawValue
    }
}

/// A single dial/connect candidate participating in `PebbleEndpointRacer.race`.
public struct PebbleEndpointRaceCandidate<Value: Sendable>: Sendable {
    public let id: String
    public let priority: PebbleEndpointRacePriority
    public let action: @Sendable () async throws -> Value

    public init(
        id: String,
        priority: PebbleEndpointRacePriority,
        action: @escaping @Sendable () async throws -> Value
    ) {
        self.id = id
        self.priority = priority
        self.action = action
    }
}

public enum PebbleEndpointRaceError: Error, Sendable {
    case noCandidates
}

private enum RaceEvent<Value: Sendable>: Sendable {
    case success(id: String, value: Value)
    case failure(id: String, error: Error, abortImmediately: Bool)
}

/// Thread-safe one-shot signal used for early-advance between staggered race tiers.
private final class RaceTierGate: @unchecked Sendable {
    private let lock = NSLock()
    private var remaining: Int
    private var opened = false
    private var waiters: [CheckedContinuation<Void, Never>] = []

    init(count: Int) {
        self.remaining = count
        self.opened = count <= 0
    }

    func markDone() {
        let toResume: [CheckedContinuation<Void, Never>]
        lock.lock()
        if remaining > 0 {
            remaining -= 1
        }
        if remaining <= 0 && !opened {
            opened = true
            toResume = waiters
            waiters.removeAll(keepingCapacity: false)
        } else {
            toResume = []
        }
        lock.unlock()
        for cont in toResume {
            cont.resume()
        }
    }

    func openNow() {
        let toResume: [CheckedContinuation<Void, Never>]
        lock.lock()
        if !opened {
            opened = true
            toResume = waiters
            waiters.removeAll(keepingCapacity: false)
        } else {
            toResume = []
        }
        lock.unlock()
        for cont in toResume {
            cont.resume()
        }
    }

    private func isOpened() -> Bool {
        lock.withLock { opened }
    }

    private func registerWaiter(_ cont: CheckedContinuation<Void, Never>) {
        let shouldResumeImmediately: Bool = lock.withLock {
            if opened {
                return true
            }
            waiters.append(cont)
            return false
        }
        if shouldResumeImmediately {
            cont.resume()
        }
    }

    func wait(timeoutMs: UInt64) async {
        if timeoutMs == 0 || isOpened() { return }

        await withTaskGroup(of: Void.self) { group in
            group.addTask {
                await withCheckedContinuation { (cont: CheckedContinuation<Void, Never>) in
                    self.registerWaiter(cont)
                }
            }
            group.addTask {
                try? await Task.sleep(nanoseconds: timeoutMs * 1_000_000)
            }
            _ = await group.next()
            group.cancelAll()
            self.openNow()
        }
    }
}

/// Happy Eyeballs multi-tier endpoint racer with:
/// - Tier 0 instant cached-winner head-start (`25ms`)
/// - Tier 1 parallel LAN direct / Bonjour / LAN QUIC race (`180ms` head-start over remote)
/// - Tier 2 remote / relay / tailcat / tailscale fallback
/// - Zero-wait early-advance whenever all candidates in an earlier tier fail
/// - First-winner-wins cancellation of all losing tasks
/// - Fatal error (e.g. HTTP 401 unauthorized) fail-fast abort
public enum PebbleEndpointRacer {
    public static let defaultCachedHeadStartMs: UInt64 = 25
    public static let defaultLanStaggerMs: UInt64 = 180
    public static let defaultDirectTimeoutMs: Int = 1500
    public static let defaultLanProbeTimeoutSec: TimeInterval = 1.2

    public static func race<Value: Sendable>(
        candidates: [PebbleEndpointRaceCandidate<Value>],
        cachedHeadStartMs: UInt64 = defaultCachedHeadStartMs,
        lanStaggerMs: UInt64 = defaultLanStaggerMs,
        shouldAbortImmediately: @escaping @Sendable (Error) -> Bool = { _ in false }
    ) async throws -> Value {
        guard !candidates.isEmpty else {
            throw PebbleEndpointRaceError.noCandidates
        }
        if candidates.count == 1 {
            return try await candidates[0].action()
        }

        let tier0 = candidates.filter { $0.priority == .cachedWinner }
        let tier1 = candidates.filter { $0.priority == .lanDirect }
        let tier2 = candidates.filter { $0.priority == .remoteFallback }

        let tier0Gate = RaceTierGate(count: tier0.count)
        let tier1Gate = RaceTierGate(count: tier0.count + tier1.count)

        let (stream, continuation) = AsyncStream<RaceEvent<Value>>.makeStream(bufferingPolicy: .unbounded)

        let launcherTask = Task {
            await withTaskGroup(of: Void.self) { group in
                func launch(_ cand: PebbleEndpointRaceCandidate<Value>) {
                    group.addTask {
                        if Task.isCancelled {
                            if cand.priority == .cachedWinner { tier0Gate.markDone() }
                            if cand.priority != .remoteFallback { tier1Gate.markDone() }
                            continuation.yield(.failure(id: cand.id, error: CancellationError(), abortImmediately: false))
                            return
                        }
                        do {
                            let val = try await cand.action()
                            continuation.yield(.success(id: cand.id, value: val))
                        } catch {
                            if cand.priority == .cachedWinner { tier0Gate.markDone() }
                            if cand.priority != .remoteFallback { tier1Gate.markDone() }
                            let abort = !(error is CancellationError) && shouldAbortImmediately(error)
                            continuation.yield(.failure(id: cand.id, error: error, abortImmediately: abort))
                        }
                    }
                }

                // Tier 0: immediate 0ms launch.
                for cand in tier0 {
                    launch(cand)
                }

                // Tier 1: immediate if Tier 0 is empty, else brief head-start with early-advance.
                if !tier1.isEmpty {
                    group.addTask {
                        if !tier0.isEmpty && cachedHeadStartMs > 0 {
                            await tier0Gate.wait(timeoutMs: cachedHeadStartMs)
                        }
                        if Task.isCancelled {
                            for cand in tier1 {
                                tier1Gate.markDone()
                                continuation.yield(.failure(id: cand.id, error: CancellationError(), abortImmediately: false))
                            }
                            return
                        }
                        await withTaskGroup(of: Void.self) { t1Group in
                            for cand in tier1 {
                                t1Group.addTask {
                                    do {
                                        let val = try await cand.action()
                                        continuation.yield(.success(id: cand.id, value: val))
                                    } catch {
                                        tier1Gate.markDone()
                                        let abort = !(error is CancellationError) && shouldAbortImmediately(error)
                                        continuation.yield(.failure(id: cand.id, error: error, abortImmediately: abort))
                                    }
                                }
                            }
                        }
                    }
                }

                // Tier 2: staggered behind LAN direct, with immediate early-advance if Tier 0+1 all fail.
                if !tier2.isEmpty {
                    group.addTask {
                        if (!tier0.isEmpty || !tier1.isEmpty) && lanStaggerMs > 0 {
                            let totalDelay = (!tier0.isEmpty && !tier1.isEmpty)
                                ? (cachedHeadStartMs + lanStaggerMs)
                                : lanStaggerMs
                            await tier1Gate.wait(timeoutMs: totalDelay)
                        }
                        if Task.isCancelled {
                            for cand in tier2 {
                                continuation.yield(.failure(id: cand.id, error: CancellationError(), abortImmediately: false))
                            }
                            return
                        }
                        await withTaskGroup(of: Void.self) { t2Group in
                            for cand in tier2 {
                                t2Group.addTask {
                                    do {
                                        let val = try await cand.action()
                                        continuation.yield(.success(id: cand.id, value: val))
                                    } catch {
                                        let abort = !(error is CancellationError) && shouldAbortImmediately(error)
                                        continuation.yield(.failure(id: cand.id, error: error, abortImmediately: abort))
                                    }
                                }
                            }
                        }
                    }
                }
            }
            continuation.finish()
        }

        defer {
            launcherTask.cancel()
            tier0Gate.openNow()
            tier1Gate.openNow()
            continuation.finish()
        }

        var remaining = candidates.count
        var lastError: Error?

        for await event in stream {
            switch event {
            case .success(_, let value):
                launcherTask.cancel()
                tier0Gate.openNow()
                tier1Gate.openNow()
                return value
            case .failure(_, let error, let abortImmediately):
                if abortImmediately {
                    launcherTask.cancel()
                    tier0Gate.openNow()
                    tier1Gate.openNow()
                    throw error
                }
                if !(error is CancellationError) {
                    lastError = error
                }
                remaining -= 1
                if remaining <= 0 {
                    break
                }
            }
        }

        throw lastError ?? PebbleEndpointRaceError.noCandidates
    }
}

/// Persistent route cache entry recording the fastest reachable endpoint for a profile/host.
public struct PebbleCachedEndpointRoute: Codable, Equatable, Sendable {
    public let endpoint: String
    public let isStandby: Bool
    public let isTunnel: Bool
    public let savedAt: TimeInterval

    public init(endpoint: String, isStandby: Bool, isTunnel: Bool, savedAt: TimeInterval = Date().timeIntervalSince1970) {
        self.endpoint = endpoint
        self.isStandby = isStandby
        self.isTunnel = isTunnel
        self.savedAt = savedAt
    }
}

/// Thread-safe, `UserDefaults`-backed persistent route winner cache with an in-memory mirror
/// so cold-start and foreground-resume lookups complete in <1µs with zero JSON overhead.
public final class PebbleLANRouteCache: @unchecked Sendable {
    public static let shared = PebbleLANRouteCache()
    public static let defaultDefaultsKey = "pebble.lanRouteWinners.v1"

    private let lock = NSLock()
    private let defaultsKey: String
    private let userDefaults: UserDefaults
    private let ttl: TimeInterval
    private let maxEntries: Int
    private var loaded = false
    private var entries: [String: PebbleCachedEndpointRoute] = [:]

    public init(
        defaultsKey: String = PebbleLANRouteCache.defaultDefaultsKey,
        userDefaults: UserDefaults = .standard,
        ttl: TimeInterval = 24 * 3600,
        maxEntries: Int = 32
    ) {
        self.defaultsKey = defaultsKey
        self.userDefaults = userDefaults
        self.ttl = ttl
        self.maxEntries = max(1, maxEntries)
    }

    private static let codecLock = NSLock()
    private static let sharedDecoder = JSONDecoder()
    private static let sharedEncoder = JSONEncoder()

    private func ensureLoadedLocked() {
        guard !loaded else { return }
        loaded = true
        guard let data = userDefaults.data(forKey: defaultsKey) else {
            entries = [:]
            return
        }
        Self.codecLock.lock()
        let decoded = try? Self.sharedDecoder.decode([String: PebbleCachedEndpointRoute].self, from: data)
        Self.codecLock.unlock()
        entries = decoded ?? [:]
    }

    private func persistLocked() {
        if entries.isEmpty {
            userDefaults.removeObject(forKey: defaultsKey)
            return
        }
        Self.codecLock.lock()
        let data = try? Self.sharedEncoder.encode(entries)
        Self.codecLock.unlock()
        if let data {
            userDefaults.set(data, forKey: defaultsKey)
        }
    }

    public func load(forKey key: String, now: TimeInterval = Date().timeIntervalSince1970) -> PebbleCachedEndpointRoute? {
        let trimmed = key.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return nil }
        lock.lock()
        defer { lock.unlock() }
        ensureLoadedLocked()
        guard let entry = entries[trimmed] else { return nil }
        if ttl > 0, (now - entry.savedAt) > ttl {
            entries.removeValue(forKey: trimmed)
            persistLocked()
            return nil
        }
        return entry
    }

    public func record(
        endpoint: String,
        isStandby: Bool,
        isTunnel: Bool,
        forKey key: String,
        now: TimeInterval = Date().timeIntervalSince1970
    ) {
        let trimmedKey = key.trimmingCharacters(in: .whitespacesAndNewlines)
        let trimmedEndpoint = endpoint.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmedKey.isEmpty, !trimmedEndpoint.isEmpty else { return }
        lock.lock()
        defer { lock.unlock() }
        ensureLoadedLocked()
        if let existing = entries[trimmedKey],
           existing.endpoint == trimmedEndpoint,
           existing.isStandby == isStandby,
           existing.isTunnel == isTunnel,
           (now - existing.savedAt) < 30 {
            return
        }
        entries[trimmedKey] = PebbleCachedEndpointRoute(
            endpoint: trimmedEndpoint,
            isStandby: isStandby,
            isTunnel: isTunnel,
            savedAt: now
        )
        if entries.count > maxEntries {
            let sortedKeys = entries.sorted { $0.value.savedAt > $1.value.savedAt }.map(\.key)
            for staleKey in sortedKeys.dropFirst(maxEntries) {
                entries.removeValue(forKey: staleKey)
            }
        }
        persistLocked()
    }

    public func invalidate(forKey key: String) {
        let trimmed = key.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !trimmed.isEmpty else { return }
        lock.lock()
        defer { lock.unlock() }
        ensureLoadedLocked()
        guard entries.removeValue(forKey: trimmed) != nil else { return }
        persistLocked()
    }

    public func clearAll() {
        lock.lock()
        defer { lock.unlock() }
        loaded = true
        entries.removeAll(keepingCapacity: false)
        userDefaults.removeObject(forKey: defaultsKey)
    }
}
