import Foundation

struct VoicePolishModelConfig: Codable, Equatable {
    var provider: String?
    var harness: String?
    var model: String?
    var baseUrl: String?
    var hasApiKey: Bool?
    var apiKeySynced: Bool? = nil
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

struct VoiceASRConfig: Codable, Equatable {
    var baseUrl: String?
    var model: String?
    var hasApiKey: Bool?
    var apiKeySynced: Bool? = nil
    var apiKeyEnvRef: String?
    var configured: Bool?
    var effectiveLabel: String?
}

struct VoiceASRTestResp: Codable, Equatable {
    var ok: Bool
    var endpoint: String?
    var model: String?
    var latencyMs: Int?
    var error: String?
}

struct VoiceTranscribeResult: Codable, Equatable {
    var text: String
    var model: String?
    var language: String?
    var durationMs: Int?
}
