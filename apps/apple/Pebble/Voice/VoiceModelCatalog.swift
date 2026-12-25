import Foundation

struct VoiceModelSpec: Identifiable, Equatable, Sendable {
    let id: String
    let titleKey: String
    let descriptionKey: String
    let repoId: String
    let approximateSizeBytes: Int64
    let minDiskGB: Double
    let minMacOSMajor: Int
    let minIOSMajor: Int
    let requiresAppleSiliconOrModernChip: Bool
    let isCoreAI: Bool
    let downloadFiles: [String]
}

enum VoiceModelEligibility: Equatable, Sendable {
    case supported(recommended: Bool)
    case unsupportedOSOrHardware
    case lowDisk(requiredGB: Int)

    var isUsable: Bool {
        if case .supported = self { return true }
        return false
    }

    var isRecommended: Bool {
        if case .supported(let rec) = self { return rec }
        return false
    }
}

enum VoiceModelCatalog {
    static let qwen17bANEId = "qwen3-asr-1.7b-coreai-ane"
    static let qwen06bCoreMLId = "qwen3-asr-0.6b-coreml"

    static let all: [VoiceModelSpec] = [
        VoiceModelSpec(
            id: qwen17bANEId,
            titleKey: "voiceModelQwen17bAne",
            descriptionKey: "voiceModelQwen17bAneDesc",
            repoId: "luokelabs/Qwen3-ASR-1.7B-CoreAI-ANE",
            approximateSizeBytes: 1_900_000_000,
            minDiskGB: 15.0,
            minMacOSMajor: 27,
            minIOSMajor: 27,
            requiresAppleSiliconOrModernChip: true,
            isCoreAI: true,
            downloadFiles: [
                "config.json",
                "tokenizer.json",
                "tokenizer_config.json",
                "vocab.json",
            ]
        ),
        VoiceModelSpec(
            id: qwen06bCoreMLId,
            titleKey: "voiceModelQwen06bCoreml",
            descriptionKey: "voiceModelQwen06bCoremlDesc",
            repoId: "aufklarer/Qwen3-ASR-CoreML",
            approximateSizeBytes: 600_000_000,
            minDiskGB: 3.0,
            minMacOSMajor: 15,
            minIOSMajor: 18,
            requiresAppleSiliconOrModernChip: false,
            isCoreAI: false,
            downloadFiles: [
                "config.json",
                "tokenizer.json",
                "tokenizer_config.json",
                "vocab.json",
            ]
        ),
    ]

    static func spec(for id: String?) -> VoiceModelSpec? {
        guard let id, !id.isEmpty else { return nil }
        return all.first { $0.id == id }
    }

    static func eligibility(
        for spec: VoiceModelSpec,
        capabilities: VoiceDeviceCapabilities,
        isMacOS: Bool = currentIsMacOS
    ) -> VoiceModelEligibility {
        let minOS = isMacOS ? spec.minMacOSMajor : spec.minIOSMajor
        if capabilities.osMajorVersion < minOS {
            return .unsupportedOSOrHardware
        }
        if spec.requiresAppleSiliconOrModernChip && !capabilities.isAppleSiliconOrModernChip {
            return .unsupportedOSOrHardware
        }
        if capabilities.freeDiskGB < spec.minDiskGB {
            return .lowDisk(requiredGB: Int(ceil(spec.minDiskGB)))
        }
        let recId = recommendedModelId(for: capabilities, isMacOS: isMacOS)
        return .supported(recommended: spec.id == recId)
    }

    static func recommendedModelId(
        for capabilities: VoiceDeviceCapabilities,
        isMacOS: Bool = currentIsMacOS
    ) -> String? {
        let aneSpec = all[0]
        let aneMinOS = isMacOS ? aneSpec.minMacOSMajor : aneSpec.minIOSMajor
        if capabilities.osMajorVersion >= aneMinOS,
           capabilities.isAppleSiliconOrModernChip,
           capabilities.freeDiskGB >= aneSpec.minDiskGB {
            return aneSpec.id
        }
        let coreMLSpec = all[1]
        let coreMLMinOS = isMacOS ? coreMLSpec.minMacOSMajor : coreMLSpec.minIOSMajor
        if capabilities.osMajorVersion >= coreMLMinOS,
           capabilities.freeDiskGB >= coreMLSpec.minDiskGB {
            return coreMLSpec.id
        }
        return nil
    }

    static var currentIsMacOS: Bool {
        platformIsMacOS
    }
}
