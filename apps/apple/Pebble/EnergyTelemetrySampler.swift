import Darwin
import Foundation

struct RawEnergyRusage: Equatable, Sendable {
    var userTimeNs: UInt64
    var systemTimeNs: UInt64
    var pkgIdleWakeups: UInt64
    var interruptWakeups: UInt64

    var totalCpuTimeNs: UInt64 { userTimeNs &+ systemTimeNs }
}

struct ClientEnergyWindowSnapshot: Codable, Equatable, Sendable {
    static let eventKind = "client_energy_window"

    var kind: String = ClientEnergyWindowSnapshot.eventKind
    var windowDurationSec: Double
    var cpuPercent: Double
    var userTimeSec: Double
    var systemTimeSec: Double
    var idleWakeupsPerSec: Double
    var interruptWakeupsPerSec: Double
    var activeAnimationSubscribers: Int
    var clockTicks: UInt64
    var energyTier: String
    var timestampMs: Int64

    func toDiagFields() -> [String: String] {
        [
            "kind": kind,
            "windowDurationSec": String(format: "%.3f", windowDurationSec),
            "cpuPercent": String(format: "%.2f", cpuPercent),
            "userTimeSec": String(format: "%.4f", userTimeSec),
            "systemTimeSec": String(format: "%.4f", systemTimeSec),
            "idleWakeupsPerSec": String(format: "%.2f", idleWakeupsPerSec),
            "interruptWakeupsPerSec": String(format: "%.2f", interruptWakeupsPerSec),
            "activeAnimationSubscribers": "\(activeAnimationSubscribers)",
            "clockTicks": "\(clockTicks)",
            "energyTier": energyTier,
            "timestampMs": "\(timestampMs)"
        ]
    }
}

@MainActor
final class EnergyTelemetrySampler {
    static let shared = EnergyTelemetrySampler()

    private let budget: PebbleEnergyBudget
    private let rusageProvider: () -> RawEnergyRusage?
    private let nowProvider: () -> TimeInterval

    private var lastRusage: RawEnergyRusage? = nil
    private var lastTimestamp: TimeInterval? = nil
    private var lastTickCount: UInt64 = 0

    init(
        budget: PebbleEnergyBudget? = nil,
        rusageProvider: (() -> RawEnergyRusage?)? = nil,
        nowProvider: (() -> TimeInterval)? = nil
    ) {
        self.budget = budget ?? .shared
        self.rusageProvider = rusageProvider ?? { Self.readCurrentProcessRusage() }
        self.nowProvider = nowProvider ?? { Date().timeIntervalSince1970 }
    }

    func captureBaseline() {
        lastRusage = rusageProvider()
        lastTimestamp = nowProvider()
        lastTickCount = budget.clock.tickCount
    }

    func sampleWindow(
        activeSubscribers: Int? = nil,
        tier: EnergyTier? = nil,
        clockTicks: UInt64? = nil
    ) -> ClientEnergyWindowSnapshot? {
        guard let currentRusage = rusageProvider() else { return nil }
        let now = nowProvider()
        let currentTicks = clockTicks ?? budget.clock.tickCount

        guard let prevRusage = lastRusage, let prevTs = lastTimestamp else {
            lastRusage = currentRusage
            lastTimestamp = now
            lastTickCount = currentTicks
            return nil
        }

        let duration = max(0.001, now - prevTs)
        let dUserNs = currentRusage.userTimeNs >= prevRusage.userTimeNs
            ? currentRusage.userTimeNs - prevRusage.userTimeNs : 0
        let dSysNs = currentRusage.systemTimeNs >= prevRusage.systemTimeNs
            ? currentRusage.systemTimeNs - prevRusage.systemTimeNs : 0
        let dIdleWakeups = currentRusage.pkgIdleWakeups >= prevRusage.pkgIdleWakeups
            ? currentRusage.pkgIdleWakeups - prevRusage.pkgIdleWakeups : 0
        let dIntWakeups = currentRusage.interruptWakeups >= prevRusage.interruptWakeups
            ? currentRusage.interruptWakeups - prevRusage.interruptWakeups : 0
        let dTicks = currentTicks >= lastTickCount ? currentTicks - lastTickCount : 0

        let userSec = Double(dUserNs) / 1_000_000_000.0
        let sysSec = Double(dSysNs) / 1_000_000_000.0
        let cpuPct = ((userSec + sysSec) / duration) * 100.0

        lastRusage = currentRusage
        lastTimestamp = now
        lastTickCount = currentTicks

        SyncPerfSignposts.event(SyncPerfSignposts.energyWindowSample)

        return ClientEnergyWindowSnapshot(
            windowDurationSec: duration,
            cpuPercent: cpuPct,
            userTimeSec: userSec,
            systemTimeSec: sysSec,
            idleWakeupsPerSec: Double(dIdleWakeups) / duration,
            interruptWakeupsPerSec: Double(dIntWakeups) / duration,
            activeAnimationSubscribers: activeSubscribers ?? budget.clock.activeSubscriberCount,
            clockTicks: dTicks,
            energyTier: (tier ?? budget.tier).description,
            timestampMs: Int64((now * 1000.0).rounded())
        )
    }

    nonisolated static func readCurrentProcessRusage() -> RawEnergyRusage? {
        #if os(macOS)
        var info = rusage_info_v4()
        let result = withUnsafeMutablePointer(to: &info) { ptr -> Int32 in
            ptr.withMemoryRebound(to: rusage_info_t?.self, capacity: 1) { rusagePtr in
                proc_pid_rusage(getpid(), RUSAGE_INFO_V4, rusagePtr)
            }
        }
        guard result == 0 else { return nil }

        var timebase = mach_timebase_info_data_t()
        mach_timebase_info(&timebase)
        let numer = UInt64(max(1, timebase.numer))
        let denom = UInt64(max(1, timebase.denom))

        let userNs = info.ri_user_time &* numer / denom
        let sysNs = info.ri_system_time &* numer / denom
        return RawEnergyRusage(
            userTimeNs: userNs,
            systemTimeNs: sysNs,
            pkgIdleWakeups: info.ri_pkg_idle_wkups,
            interruptWakeups: info.ri_interrupt_wkups
        )
        #else
        var usage = rusage()
        guard getrusage(RUSAGE_SELF, &usage) == 0 else { return nil }
        let userNs = UInt64(max(0, usage.ru_utime.tv_sec)) &* 1_000_000_000
            &+ UInt64(max(0, Int(usage.ru_utime.tv_usec))) &* 1_000
        let sysNs = UInt64(max(0, usage.ru_stime.tv_sec)) &* 1_000_000_000
            &+ UInt64(max(0, Int(usage.ru_stime.tv_usec))) &* 1_000
        return RawEnergyRusage(
            userTimeNs: userNs,
            systemTimeNs: sysNs,
            pkgIdleWakeups: 0,
            interruptWakeups: 0
        )
        #endif
    }
}
