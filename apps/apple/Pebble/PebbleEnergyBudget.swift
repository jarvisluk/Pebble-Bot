import Foundation
import Observation
import SwiftUI
#if os(macOS)
import IOKit.ps
#endif

enum EnergyTier: Int, Comparable, Sendable, CustomStringConvertible {
    case full = 0
    case balanced = 1
    case lowPower = 2
    case suspended = 3

    static func < (lhs: EnergyTier, rhs: EnergyTier) -> Bool {
        lhs.rawValue < rhs.rawValue
    }

    var description: String {
        switch self {
        case .full: return "full"
        case .balanced: return "balanced"
        case .lowPower: return "lowPower"
        case .suspended: return "suspended"
        }
    }

    var targetFPS: Int {
        switch self {
        case .full: return 12
        case .balanced: return 6
        case .lowPower: return 0
        case .suspended: return 0
        }
    }

    var animationInterval: TimeInterval? {
        let fps = targetFPS
        guard fps > 0 else { return nil }
        return 1.0 / Double(fps)
    }

    var allowsPrimaryAnimation: Bool {
        self == .full || self == .balanced
    }

    var allowsSecondaryAnimation: Bool {
        false
    }
}

struct EnergyBudgetInputs: Equatable, Sendable {
    var appActive: Bool
    var windowVisible: Bool
    var desktopStageOccluded: Bool
    var accessibilityReduceMotion: Bool
    var isLowPowerModeEnabled: Bool
    var thermalState: ProcessInfo.ThermalState
    var isOnBattery: Bool

    static let defaultActive = EnergyBudgetInputs(
        appActive: true,
        windowVisible: true,
        desktopStageOccluded: false,
        accessibilityReduceMotion: false,
        isLowPowerModeEnabled: false,
        thermalState: .nominal,
        isOnBattery: false
    )
}

@MainActor
@Observable
final class PebbleEnergyBudget {
    static let shared = PebbleEnergyBudget(inputs: .defaultActive, observeSystem: false)

    private(set) var inputs: EnergyBudgetInputs
    private(set) var tier: EnergyTier
    let clock: SharedAnimationClock

    @ObservationIgnored private var notificationTokens: [NSObjectProtocol] = []
    @ObservationIgnored private var observingSystem = false
    #if os(macOS)
    @ObservationIgnored private var powerSourceRunLoopSource: CFRunLoopSource? = nil
    #endif

    var targetFPS: Int { tier.targetFPS }
    var animationInterval: TimeInterval? { tier.animationInterval }
    var allowsPrimaryAnimation: Bool { tier.allowsPrimaryAnimation }
    var allowsSecondaryAnimation: Bool { tier.allowsSecondaryAnimation }

    nonisolated static func resolveTier(for inputs: EnergyBudgetInputs) -> EnergyTier {
        if !inputs.appActive || !inputs.windowVisible || inputs.desktopStageOccluded {
            return .suspended
        }
        if inputs.isLowPowerModeEnabled
            || inputs.thermalState == .serious
            || inputs.thermalState == .critical
            || inputs.accessibilityReduceMotion
        {
            return .lowPower
        }
        if inputs.isOnBattery || inputs.thermalState == .fair {
            return .balanced
        }
        return .full
    }

    init(inputs: EnergyBudgetInputs = .defaultActive, observeSystem: Bool = false) {
        self.inputs = inputs
        let initialTier = Self.resolveTier(for: inputs)
        self.tier = initialTier
        self.clock = SharedAnimationClock(initialTier: initialTier)
        if observeSystem {
            startSystemObservers()
        }
    }

    func update(
        appActive: Bool? = nil,
        windowVisible: Bool? = nil,
        desktopStageOccluded: Bool? = nil,
        accessibilityReduceMotion: Bool? = nil,
        isLowPowerModeEnabled: Bool? = nil,
        thermalState: ProcessInfo.ThermalState? = nil,
        isOnBattery: Bool? = nil
    ) {
        var next = inputs
        if let appActive { next.appActive = appActive }
        if let windowVisible { next.windowVisible = windowVisible }
        if let desktopStageOccluded { next.desktopStageOccluded = desktopStageOccluded }
        if let accessibilityReduceMotion { next.accessibilityReduceMotion = accessibilityReduceMotion }
        if let isLowPowerModeEnabled { next.isLowPowerModeEnabled = isLowPowerModeEnabled }
        if let thermalState { next.thermalState = thermalState }
        if let isOnBattery { next.isOnBattery = isOnBattery }
        applyInputs(next)
    }

    func applyInputs(_ next: EnergyBudgetInputs) {
        guard next != inputs else { return }
        inputs = next
        let resolved = Self.resolveTier(for: next)
        if resolved != tier {
            tier = resolved
            clock.updateTier(resolved)
        }
    }

    func refreshSystemSignals() {
        let info = ProcessInfo.processInfo
        update(
            isLowPowerModeEnabled: info.isLowPowerModeEnabled,
            thermalState: info.thermalState,
            isOnBattery: Self.detectIsOnBattery()
        )
    }

    func startSystemObservers() {
        guard !observingSystem else { return }
        observingSystem = true
        refreshSystemSignals()
        let center = NotificationCenter.default
        let thermalToken = center.addObserver(
            forName: ProcessInfo.thermalStateDidChangeNotification,
            object: nil,
            queue: .main
        ) { [weak self] _ in
            MainActor.assumeIsolated {
                self?.refreshSystemSignals()
            }
        }
        let powerToken = center.addObserver(
            forName: .NSProcessInfoPowerStateDidChange,
            object: nil,
            queue: .main
        ) { [weak self] _ in
            MainActor.assumeIsolated {
                self?.refreshSystemSignals()
            }
        }
        notificationTokens.append(contentsOf: [thermalToken, powerToken])

        #if os(macOS)
        let context = Unmanaged.passUnretained(self).toOpaque()
        if let source = IOPSNotificationCreateRunLoopSource({ ctx in
            guard let ctx else { return }
            let budget = Unmanaged<PebbleEnergyBudget>.fromOpaque(ctx).takeUnretainedValue()
            Task { @MainActor in
                budget.refreshSystemSignals()
            }
        }, context)?.takeRetainedValue() {
            CFRunLoopAddSource(CFRunLoopGetMain(), source, .commonModes)
            powerSourceRunLoopSource = source
        }
        #endif
    }

    func stopSystemObservers() {
        guard observingSystem else { return }
        observingSystem = false
        for token in notificationTokens {
            NotificationCenter.default.removeObserver(token)
        }
        notificationTokens.removeAll()
        #if os(macOS)
        if let source = powerSourceRunLoopSource {
            CFRunLoopRemoveSource(CFRunLoopGetMain(), source, .commonModes)
            powerSourceRunLoopSource = nil
        }
        #endif
    }

    nonisolated static func detectIsOnBattery() -> Bool {
        #if os(macOS)
        guard let blob = IOPSCopyPowerSourcesInfo()?.takeRetainedValue(),
              let type = IOPSGetProvidingPowerSourceType(blob)?.takeRetainedValue() as String?
        else {
            return false
        }
        return type == kIOPSBatteryPowerValue
        #else
        return false
        #endif
    }

    deinit {
        for token in notificationTokens {
            NotificationCenter.default.removeObserver(token)
        }
        #if os(macOS)
        if let source = powerSourceRunLoopSource {
            CFRunLoopRemoveSource(CFRunLoopGetMain(), source, .commonModes)
        }
        #endif
    }
}

private struct PebbleEnergyBudgetKey: EnvironmentKey {
    nonisolated(unsafe) static let defaultValue: PebbleEnergyBudget = MainActor.assumeIsolated {
        PebbleEnergyBudget.shared
    }
}

private struct PebbleEnergyTierKey: EnvironmentKey {
    static let defaultValue: EnergyTier = .full
}

extension EnvironmentValues {
    var pebbleEnergyBudget: PebbleEnergyBudget {
        get { self[PebbleEnergyBudgetKey.self] }
        set { self[PebbleEnergyBudgetKey.self] = newValue }
    }

    var pebbleEnergyTier: EnergyTier {
        get { self[PebbleEnergyTierKey.self] }
        set { self[PebbleEnergyTierKey.self] = newValue }
    }
}
