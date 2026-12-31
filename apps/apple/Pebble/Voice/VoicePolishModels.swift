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

struct VoicePrefsConfig: Codable, Equatable, Hashable {
    var language: String?
    var polishEnabled: Bool?
    var customVocabulary: [String]?
    var updatedAt: String?
}

struct MeshASRPeerInfo: Codable, Equatable, Hashable, Identifiable {
    var peerId: String
    var name: String
    var isLocal: Bool?
    var warm: Bool?
    var models: [String]?
    var onBattery: Bool?
    var hasDiscreteGpu: Bool?
    var gpuName: String?
    var computeScore: Int?
    var id: String { peerId }
}

struct LocalASRModelInfo: Codable, Identifiable, Equatable, Hashable {
    var id: String
    var name: String?
    var filename: String?
    var sizeBytes: Int64?
    var recommended: Bool?
    var installed: Bool?
    var active: Bool?
    var displayName: String {
        let n = (name ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return n.isEmpty ? id : n
    }
}

struct LocalASRInstallState: Codable, Equatable, Hashable {
    var active: Bool?
    var modelId: String?
    var stage: String?
    var bytesDone: Int64?
    var bytesTotal: Int64?
    var error: String?
}

struct LocalASRStatus: Codable, Equatable, Hashable {
    var supported: Bool?
    var platform: String?
    var runtimeTag: String?
    var runtimeInstalled: Bool?
    var runtimeBytes: Int64?
    var running: Bool?
    var runningModel: String?
    var idleTimeoutSec: Int?
    var install: LocalASRInstallState?
    var models: [LocalASRModelInfo]?
}

struct LocalASRActionResp: Codable {
    var ok: Bool?
    var cancelled: Bool?
    var stopped: Bool?
    var status: LocalASRStatus?
    var error: String?
}

struct VoiceASRConfig: Codable, Equatable {
    var provider: String?
    var localModel: String?
    var preferredHost: String?
    var ownerHostId: String?
    var ownerHostName: String?
    var baseUrl: String?
    var model: String?
    var hasApiKey: Bool?
    var apiKeySynced: Bool? = nil
    var apiKeyEnvRef: String?
    var idleTimeoutSec: Int?
    var mirrorUrl: String?
    var configured: Bool?
    var available: Bool?
    var hostOffline: Bool?
    var effectiveLabel: String?
    var routePeerId: String?
    var routePeerName: String?
    var routeIsLocal: Bool?
    var recommendedHostId: String?
    var meshPeers: [MeshASRPeerInfo]?
    var local: LocalASRStatus?
}

struct VoiceASRTestResp: Codable, Equatable {
    var ok: Bool
    var endpoint: String?
    var model: String?
    var latencyMs: Int?
    var routePeerId: String?
    var routePeerName: String?
    var error: String?
}

struct VoiceTranscribeResult: Codable, Equatable {
    var text: String
    var model: String?
    var language: String?
    var durationMs: Int?
    var provider: String?
    var routePeerId: String?
    var routePeerName: String?
    var routeIsLocal: Bool?
    var fallbackUsed: Bool?
}
