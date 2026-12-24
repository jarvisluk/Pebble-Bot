import Foundation

struct VoicePolishModelConfig: Codable, Equatable {
    var provider: String?
    var harness: String?
    var model: String?
    var baseUrl: String?
    var hasApiKey: Bool?
    var apiKeyEnvRef: String?
    var configured: Bool?
    var inheritsBackground: Bool?
    var effectiveLabel: String?
}

struct VoicePolishResult: Codable, Equatable {
    var text: String
    var rawText: String?
    var changed: Bool?
    var provider: String?
    var harness: String?
    var model: String?
    var durationMs: Int?
}
