import Foundation
import Observation

enum VoiceEngineMode: String, Codable, CaseIterable, Sendable {
    case system
    case local
}

enum VoiceLanguageOption: String, Codable, CaseIterable, Sendable {
    case auto
    case zh
    case en

    var localeIdentifier: String? {
        switch self {
        case .auto:
            return nil
        case .zh:
            return "zh-CN"
        case .en:
            return "en-US"
        }
    }

    var resolvedLocale: Locale {
        if let id = localeIdentifier {
            return Locale(identifier: id)
        }
        return Locale.autoupdatingCurrent
    }
}

struct VoiceDeviceCapabilities: Equatable, Sendable {
    let osMajorVersion: Int
    let osMinorVersion: Int
    let isAppleSiliconOrModernChip: Bool
    let physicalMemoryGB: Double
    let freeDiskGB: Double

    static func current(fileManager: FileManager = .default) -> VoiceDeviceCapabilities {
        let ver = ProcessInfo.processInfo.operatingSystemVersion
        let memGB = Double(ProcessInfo.processInfo.physicalMemory) / (1024.0 * 1024.0 * 1024.0)
        let freeGB = Self.detectFreeDiskGB(fileManager: fileManager)
        return VoiceDeviceCapabilities(
            osMajorVersion: ver.majorVersion,
            osMinorVersion: ver.minorVersion,
            isAppleSiliconOrModernChip: Self.detectModernAppleChip(memGB: memGB),
            physicalMemoryGB: memGB,
            freeDiskGB: freeGB
        )
    }

    private static func detectModernAppleChip(memGB: Double) -> Bool {
        platformIsModernAppleChip(physicalMemoryGB: memGB)
    }

    private static func detectFreeDiskGB(fileManager: FileManager) -> Double {
        let url = URL(fileURLWithPath: NSHomeDirectory(), isDirectory: true)
        if let values = try? url.resourceValues(forKeys: [.volumeAvailableCapacityForImportantUsageKey]),
           let bytes = values.volumeAvailableCapacityForImportantUsage,
           bytes > 0 {
            return Double(bytes) / (1024.0 * 1024.0 * 1024.0)
        }
        if let attrs = try? fileManager.attributesOfFileSystem(forPath: NSHomeDirectory()),
           let free = attrs[.systemFreeSize] as? NSNumber {
            return free.doubleValue / (1024.0 * 1024.0 * 1024.0)
        }
        return 0
    }
}

@MainActor
@Observable
final class VoiceSettings {
    static let shared = VoiceSettings()

    private static let keyEngineMode = "pebble.voice.engineMode"
    private static let keySelectedModelId = "pebble.voice.selectedLocalModelId"
    private static let keyLanguage = "pebble.voice.language"
    private static let keyAutoFallback = "pebble.voice.autoFallbackToSystem"
    private static let keyUnfocusedLongPress = "pebble.voice.unfocusedLongPressEnabled"
    private static let keyAutoSend = "pebble.voice.autoSendAfterDictate"
    private static let keyPolishEnabled = "pebble.voice.polishEnabled"

    private let defaults: UserDefaults

    var engineMode: VoiceEngineMode {
        didSet { defaults.set(engineMode.rawValue, forKey: Self.keyEngineMode) }
    }

    var selectedLocalModelId: String? {
        didSet {
            if let id = selectedLocalModelId, !id.isEmpty {
                defaults.set(id, forKey: Self.keySelectedModelId)
            } else {
                defaults.removeObject(forKey: Self.keySelectedModelId)
            }
        }
    }

    var language: VoiceLanguageOption {
        didSet { defaults.set(language.rawValue, forKey: Self.keyLanguage) }
    }

    var autoFallbackToSystem: Bool {
        didSet { defaults.set(autoFallbackToSystem, forKey: Self.keyAutoFallback) }
    }

    var unfocusedLongPressEnabled: Bool {
        didSet { defaults.set(unfocusedLongPressEnabled, forKey: Self.keyUnfocusedLongPress) }
    }

    var autoSendAfterDictate: Bool {
        didSet { defaults.set(autoSendAfterDictate, forKey: Self.keyAutoSend) }
    }

    var polishEnabled: Bool {
        didSet { defaults.set(polishEnabled, forKey: Self.keyPolishEnabled) }
    }

    init(defaults: UserDefaults = .standard) {
        self.defaults = defaults
        let rawEngine = defaults.string(forKey: Self.keyEngineMode) ?? VoiceEngineMode.system.rawValue
        self.engineMode = VoiceEngineMode(rawValue: rawEngine) ?? .system
        let rawModel = defaults.string(forKey: Self.keySelectedModelId)?.trimmingCharacters(in: .whitespacesAndNewlines)
        self.selectedLocalModelId = (rawModel?.isEmpty == false) ? rawModel : nil
        let rawLang = defaults.string(forKey: Self.keyLanguage) ?? VoiceLanguageOption.auto.rawValue
        self.language = VoiceLanguageOption(rawValue: rawLang) ?? .auto
        if defaults.object(forKey: Self.keyAutoFallback) == nil {
            self.autoFallbackToSystem = true
        } else {
            self.autoFallbackToSystem = defaults.bool(forKey: Self.keyAutoFallback)
        }
        if defaults.object(forKey: Self.keyUnfocusedLongPress) == nil {
            self.unfocusedLongPressEnabled = true
        } else {
            self.unfocusedLongPressEnabled = defaults.bool(forKey: Self.keyUnfocusedLongPress)
        }
        if defaults.object(forKey: Self.keyAutoSend) == nil {
            self.autoSendAfterDictate = false
        } else {
            self.autoSendAfterDictate = defaults.bool(forKey: Self.keyAutoSend)
        }
        if defaults.object(forKey: Self.keyPolishEnabled) == nil {
            self.polishEnabled = false
        } else {
            self.polishEnabled = defaults.bool(forKey: Self.keyPolishEnabled)
        }
    }
}
