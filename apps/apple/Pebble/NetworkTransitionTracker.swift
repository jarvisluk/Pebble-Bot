import Foundation
#if canImport(Network)
import Network
#endif

/// Comparable snapshot of the active system network path used to detect genuine roaming transitions.
struct NetworkPathSignature: Equatable, Sendable {
    let isSatisfied: Bool
    let interface: String
    let isExpensive: Bool
    let isConstrained: Bool

    #if canImport(Network)
    static func from(path: NWPath) -> NetworkPathSignature {
        let iface: String
        if path.status != .satisfied {
            iface = "none"
        } else if path.usesInterfaceType(.wiredEthernet) {
            iface = "ethernet"
        } else if path.usesInterfaceType(.wifi) {
            iface = "wifi"
        } else if path.usesInterfaceType(.cellular) {
            iface = "cellular"
        } else {
            iface = "other"
        }
        return NetworkPathSignature(
            isSatisfied: path.status == .satisfied,
            interface: iface,
            isExpensive: path.isExpensive,
            isConstrained: path.isConstrained
        )
    }
    #endif
}

/// Thread-safe state machine that suppresses the initial `NWPathMonitor` snapshot,
/// duplicate snapshots, and offline transitions, firing only on genuine satisfied path changes.
final class NetworkTransitionTracker: @unchecked Sendable {
    private let lock = NSLock()
    private var lastSignature: NetworkPathSignature?

    @discardableResult
    func observe(_ next: NetworkPathSignature) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        guard let prev = lastSignature else {
            lastSignature = next
            return false
        }
        if next == prev {
            return false
        }
        lastSignature = next
        return next.isSatisfied
    }
}

/// Coalesces rapid network-path bursts into a single delayed callback.
final class NetworkRoamDebouncer: @unchecked Sendable {
    private let queue: DispatchQueue
    private let debounceInterval: TimeInterval
    private let onTrigger: @Sendable () -> Void
    private let lock = NSLock()
    private var pendingItem: DispatchWorkItem?

    init(
        debounceInterval: TimeInterval = 0.25,
        queue: DispatchQueue = DispatchQueue(label: "ai.pebble.networkroam.debounce", qos: .utility),
        onTrigger: @escaping @Sendable () -> Void
    ) {
        self.debounceInterval = max(0, debounceInterval)
        self.queue = queue
        self.onTrigger = onTrigger
    }

    func schedule() {
        let work = DispatchWorkItem { [weak self] in
            guard let self else { return }
            self.lock.lock()
            self.pendingItem = nil
            self.lock.unlock()
            self.onTrigger()
        }
        lock.lock()
        pendingItem?.cancel()
        pendingItem = work
        lock.unlock()
        queue.asyncAfter(deadline: .now() + debounceInterval, execute: work)
    }

    func cancel() {
        lock.lock()
        let item = pendingItem
        pendingItem = nil
        lock.unlock()
        item?.cancel()
    }
}
