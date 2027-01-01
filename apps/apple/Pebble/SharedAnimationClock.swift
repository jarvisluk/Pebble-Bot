import Foundation
import Observation

@MainActor
@Observable
final class SharedAnimationClock {
    private(set) var activeSubscriberCount: Int = 0
    private(set) var tickCount: UInt64 = 0
    private(set) var currentTime: TimeInterval = Date().timeIntervalSinceReferenceDate
    private(set) var isRunning: Bool = false
    private(set) var activeInterval: TimeInterval? = nil

    @ObservationIgnored private var subscribers: Set<UUID> = []
    @ObservationIgnored private var currentTier: EnergyTier = .full
    @ObservationIgnored private var timerTask: Task<Void, Never>? = nil
    @ObservationIgnored private var timerStartCount: Int = 0

    var startedTimerCount: Int { timerStartCount }

    init(initialTier: EnergyTier = .full) {
        self.currentTier = initialTier
    }

    @discardableResult
    func subscribe() -> UUID {
        let id = UUID()
        subscribers.insert(id)
        activeSubscriberCount = subscribers.count
        reconcileTimer()
        return id
    }

    func unsubscribe(_ id: UUID) {
        guard subscribers.remove(id) != nil else { return }
        activeSubscriberCount = subscribers.count
        reconcileTimer()
    }

    func updateTier(_ tier: EnergyTier) {
        guard currentTier != tier else { return }
        currentTier = tier
        SyncPerfSignposts.event(SyncPerfSignposts.energyTierChange)
        reconcileTimer()
    }

    func advanceForTesting(by delta: TimeInterval = 0.0) {
        guard let interval = currentTier.animationInterval, activeSubscriberCount > 0 else { return }
        let step = delta > 0 ? delta : interval
        currentTime += step
        tickCount &+= 1
    }

    func stop() {
        timerTask?.cancel()
        timerTask = nil
        isRunning = false
        activeInterval = nil
    }

    private func reconcileTimer() {
        guard activeSubscriberCount > 0, let desiredInterval = currentTier.animationInterval else {
            stop()
            return
        }
        if isRunning, let activeInterval, abs(activeInterval - desiredInterval) < 0.001 {
            return
        }
        stop()
        activeInterval = desiredInterval
        isRunning = true
        timerStartCount += 1
        let sleepNs = UInt64(max(1, (desiredInterval * 1_000_000_000.0).rounded()))
        timerTask = Task { @MainActor [weak self] in
            while !Task.isCancelled {
                do {
                    try await Task.sleep(nanoseconds: sleepNs)
                } catch {
                    break
                }
                guard let self, !Task.isCancelled else { break }
                guard self.activeSubscriberCount > 0, self.currentTier.animationInterval != nil else {
                    self.stop()
                    break
                }
                self.currentTime = Date().timeIntervalSinceReferenceDate
                self.tickCount &+= 1
                SyncPerfSignposts.event(SyncPerfSignposts.energyClockTick)
            }
        }
    }

    deinit {
        timerTask?.cancel()
    }
}
