import XCTest
@testable import Pebble

@MainActor
final class PebbleEnergyBudgetTests: XCTestCase {
    // MARK: - L1: 4-tier EnergyTier resolution

    func testResolveTierFullWhenActivePluggedInNominal() {
        let inputs = EnergyBudgetInputs(
            appActive: true,
            windowVisible: true,
            desktopStageOccluded: false,
            accessibilityReduceMotion: false,
            isLowPowerModeEnabled: false,
            thermalState: .nominal,
            isOnBattery: false
        )
        let tier = PebbleEnergyBudget.resolveTier(for: inputs)
        XCTAssertEqual(tier, .full)
        XCTAssertEqual(tier.targetFPS, 12)
        XCTAssertTrue(tier.allowsPrimaryAnimation)
        XCTAssertFalse(tier.allowsSecondaryAnimation)
        XCTAssertEqual(tier.animationInterval ?? -1, 1.0 / 12.0, accuracy: 0.0001)
    }

    func testResolveTierBalancedOnBatteryOrFairThermal() {
        var battery = EnergyBudgetInputs.defaultActive
        battery.isOnBattery = true
        let batteryTier = PebbleEnergyBudget.resolveTier(for: battery)
        XCTAssertEqual(batteryTier, .balanced)
        XCTAssertEqual(batteryTier.targetFPS, 6)
        XCTAssertTrue(batteryTier.allowsPrimaryAnimation)
        XCTAssertEqual(batteryTier.animationInterval ?? -1, 1.0 / 6.0, accuracy: 0.0001)

        var fair = EnergyBudgetInputs.defaultActive
        fair.thermalState = .fair
        XCTAssertEqual(PebbleEnergyBudget.resolveTier(for: fair), .balanced)
    }

    func testResolveTierLowPowerOnLowPowerModeSeriousThermalOrReduceMotion() {
        var lpm = EnergyBudgetInputs.defaultActive
        lpm.isLowPowerModeEnabled = true
        XCTAssertEqual(PebbleEnergyBudget.resolveTier(for: lpm), .lowPower)
        XCTAssertEqual(PebbleEnergyBudget.resolveTier(for: lpm).targetFPS, 0)
        XCTAssertNil(PebbleEnergyBudget.resolveTier(for: lpm).animationInterval)

        var serious = EnergyBudgetInputs.defaultActive
        serious.thermalState = .serious
        XCTAssertEqual(PebbleEnergyBudget.resolveTier(for: serious), .lowPower)

        var critical = EnergyBudgetInputs.defaultActive
        critical.thermalState = .critical
        XCTAssertEqual(PebbleEnergyBudget.resolveTier(for: critical), .lowPower)

        var reduceMotion = EnergyBudgetInputs.defaultActive
        reduceMotion.accessibilityReduceMotion = true
        XCTAssertEqual(PebbleEnergyBudget.resolveTier(for: reduceMotion), .lowPower)
    }

    func testResolveTierSuspendedBeatsAllOtherSignals() {
        var inactive = EnergyBudgetInputs.defaultActive
        inactive.appActive = false
        XCTAssertEqual(PebbleEnergyBudget.resolveTier(for: inactive), .suspended)

        var hidden = EnergyBudgetInputs.defaultActive
        hidden.windowVisible = false
        hidden.isLowPowerModeEnabled = true
        XCTAssertEqual(PebbleEnergyBudget.resolveTier(for: hidden), .suspended)

        var occluded = EnergyBudgetInputs.defaultActive
        occluded.desktopStageOccluded = true
        XCTAssertEqual(PebbleEnergyBudget.resolveTier(for: occluded), .suspended)
    }

    // MARK: - L1: SharedAnimationClock fan-in & lifecycle

    func testSharedAnimationClockSingleTimerForManySubscribers() {
        let budget = PebbleEnergyBudget(inputs: .defaultActive, observeSystem: false)
        let clock = budget.clock
        XCTAssertFalse(clock.isRunning)
        XCTAssertEqual(clock.activeSubscriberCount, 0)
        XCTAssertEqual(clock.startedTimerCount, 0)

        let tokens = (0..<12).map { _ in clock.subscribe() }
        XCTAssertEqual(clock.activeSubscriberCount, 12)
        XCTAssertTrue(clock.isRunning)
        XCTAssertEqual(clock.startedTimerCount, 1, "Multiple BotAvatar subscribers must share exactly one timer")
        XCTAssertEqual(clock.activeInterval ?? -1, 1.0 / 12.0, accuracy: 0.0001)

        // Switching to balanced reconfigures interval to 6fps.
        budget.update(isOnBattery: true)
        XCTAssertEqual(budget.tier, .balanced)
        XCTAssertTrue(clock.isRunning)
        XCTAssertEqual(clock.activeInterval ?? -1, 1.0 / 6.0, accuracy: 0.0001)

        // Switching to lowPower stops clock completely even with 12 subscribers.
        budget.update(isLowPowerModeEnabled: true)
        XCTAssertEqual(budget.tier, .lowPower)
        XCTAssertFalse(clock.isRunning)
        XCTAssertNil(clock.activeInterval)
        let ticksBefore = clock.tickCount
        clock.advanceForTesting(by: 1.0)
        XCTAssertEqual(clock.tickCount, ticksBefore)

        // Resuming back to full restarts single timer.
        budget.update(isLowPowerModeEnabled: false, isOnBattery: false)
        XCTAssertEqual(budget.tier, .full)
        XCTAssertTrue(clock.isRunning)
        clock.advanceForTesting()
        XCTAssertEqual(clock.tickCount, ticksBefore + 1)

        // Unsubscribing all stops timer immediately.
        for token in tokens.dropLast() {
            clock.unsubscribe(token)
            XCTAssertTrue(clock.isRunning)
        }
        clock.unsubscribe(tokens.last!)
        XCTAssertEqual(clock.activeSubscriberCount, 0)
        XCTAssertFalse(clock.isRunning)
        XCTAssertNil(clock.activeInterval)
    }

    func testSharedAnimationClockDoesNotStartWhenSuspended() {
        var inputs = EnergyBudgetInputs.defaultActive
        inputs.windowVisible = false
        let budget = PebbleEnergyBudget(inputs: inputs, observeSystem: false)
        let token = budget.clock.subscribe()
        XCTAssertEqual(budget.tier, .suspended)
        XCTAssertFalse(budget.clock.isRunning)
        XCTAssertEqual(budget.clock.startedTimerCount, 0)
        budget.clock.unsubscribe(token)
    }

    // MARK: - L1: EnergyTelemetrySampler snapshot calculation

    func testEnergyTelemetrySamplerComputesWindowSnapshot() {
        let budget = PebbleEnergyBudget(inputs: .defaultActive, observeSystem: false)
        var currentRusage = RawEnergyRusage(
            userTimeNs: 1_000_000_000,
            systemTimeNs: 500_000_000,
            pkgIdleWakeups: 100,
            interruptWakeups: 50
        )
        var currentTime: TimeInterval = 100.0
        let sampler = EnergyTelemetrySampler(
            budget: budget,
            rusageProvider: { currentRusage },
            nowProvider: { currentTime }
        )

        sampler.captureBaseline()
        currentRusage = RawEnergyRusage(
            userTimeNs: 1_200_000_000,
            systemTimeNs: 550_000_000,
            pkgIdleWakeups: 140,
            interruptWakeups: 70
        )
        currentTime = 110.0

        let snap = sampler.sampleWindow(activeSubscribers: 1, tier: .full, clockTicks: 120)
        XCTAssertNotNil(snap)
        guard let snap else { return }
        XCTAssertEqual(snap.kind, ClientEnergyWindowSnapshot.eventKind)
        XCTAssertEqual(snap.windowDurationSec, 10.0, accuracy: 0.001)
        XCTAssertEqual(snap.userTimeSec, 0.2, accuracy: 0.001)
        XCTAssertEqual(snap.systemTimeSec, 0.05, accuracy: 0.001)
        XCTAssertEqual(snap.cpuPercent, 2.5, accuracy: 0.01)
        XCTAssertEqual(snap.idleWakeupsPerSec, 4.0, accuracy: 0.01)
        XCTAssertEqual(snap.interruptWakeupsPerSec, 2.0, accuracy: 0.01)
        XCTAssertEqual(snap.activeAnimationSubscribers, 1)
        XCTAssertEqual(snap.clockTicks, 120)
        XCTAssertEqual(snap.energyTier, "full")
        XCTAssertEqual(snap.toDiagFields()["kind"], "client_energy_window")
    }

    // MARK: - L2: Live rusage & idle clock budget benchmark

    func testEnergyTelemetryReadsCurrentProcessRusageAndSuspendedBudget() {
        let baseline = EnergyTelemetrySampler.readCurrentProcessRusage()
        XCTAssertNotNil(baseline, "proc_pid_rusage must succeed on macOS")

        let budget = PebbleEnergyBudget(inputs: .defaultActive, observeSystem: false)
        let sampler = EnergyTelemetrySampler(budget: budget)
        sampler.captureBaseline()

        // Measure CPU metric for a suspended clock with 50 subscribed avatars: zero timer starts.
        budget.update(windowVisible: false)
        let tokens = (0..<50).map { _ in budget.clock.subscribe() }
        XCTAssertEqual(budget.clock.startedTimerCount, 0)
        XCTAssertFalse(budget.clock.isRunning)

        measure(metrics: [XCTCPUMetric()]) {
            for _ in 0..<100 {
                budget.clock.advanceForTesting()
            }
        }

        let snap = sampler.sampleWindow()
        XCTAssertNotNil(snap)
        XCTAssertEqual(snap?.clockTicks, 0)
        XCTAssertEqual(snap?.energyTier, "suspended")
        for token in tokens {
            budget.clock.unsubscribe(token)
        }
    }
}
