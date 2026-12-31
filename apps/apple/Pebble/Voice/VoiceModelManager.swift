import Foundation
import Observation

enum VoiceModelInstallState: Equatable, Sendable {
    case notInstalled
    case downloading(progress: Double)
    case installed(localURL: URL)
    case failed(message: String)

    var isInstalled: Bool {
        if case .installed = self { return true }
        return false
    }

    var isDownloading: Bool {
        if case .downloading = self { return true }
        return false
    }
}

enum VoiceModelError: LocalizedError, Sendable {
    case unknownModel(String)
    case unsupportedHardware
    case insufficientDisk(requiredGB: Int)
    case downloadFailed(String)
    case cancelled
    case modelNotInstalled(String)

    var errorDescription: String? {
        switch self {
        case .unknownModel(let id):
            return "Unknown voice model: \(id)"
        case .unsupportedHardware:
            return "This device does not meet the OS or hardware requirements for this model."
        case .insufficientDisk(let gb):
            return "Need at least \(gb) GB free storage to download and compile this model."
        case .downloadFailed(let msg):
            return msg
        case .cancelled:
            return "Download cancelled."
        case .modelNotInstalled(let id):
            return "Voice model not installed: \(id)"
        }
    }
}

@MainActor
@Observable
final class VoiceModelManager {
    static let shared = VoiceModelManager()

    private(set) var states: [String: VoiceModelInstallState] = [:]
    @ObservationIgnored private var downloadTasks: [String: Task<Void, Never>] = [:]
    private let fileManager: FileManager
    private let session: URLSession
    private let customSettings: VoiceSettings?
    let modelsRootURL: URL

    init(
        fileManager: FileManager = .default,
        session: URLSession = .shared,
        modelsRootURL: URL? = nil,
        settings: VoiceSettings? = nil
    ) {
        self.fileManager = fileManager
        self.session = session
        self.customSettings = settings
        if let modelsRootURL {
            self.modelsRootURL = modelsRootURL
        } else {
            let appSupport = fileManager.urls(for: .applicationSupportDirectory, in: .userDomainMask).first
                ?? fileManager.temporaryDirectory
            self.modelsRootURL = appSupport
                .appendingPathComponent("Pebble", isDirectory: true)
                .appendingPathComponent("VoiceModels", isDirectory: true)
        }
        refreshInstalledStates()
    }

    func modelDirectory(for modelId: String) -> URL {
        modelsRootURL.appendingPathComponent(modelId, isDirectory: true)
    }

    func installedURL(for modelId: String) -> URL? {
        if case .installed(let url) = states[modelId] {
            return url
        }
        let dir = modelDirectory(for: modelId)
        let marker = dir.appendingPathComponent(".installed")
        if fileManager.fileExists(atPath: marker.path) {
            return dir
        }
        return nil
    }

    func state(for modelId: String) -> VoiceModelInstallState {
        states[modelId] ?? .notInstalled
    }

    func refreshInstalledStates() {
        for spec in VoiceModelCatalog.all {
            if downloadTasks[spec.id] != nil { continue }
            let dir = modelDirectory(for: spec.id)
            let marker = dir.appendingPathComponent(".installed")
            if fileManager.fileExists(atPath: marker.path) {
                states[spec.id] = .installed(localURL: dir)
            } else {
                states[spec.id] = .notInstalled
            }
        }
    }

    func startDownload(
        modelId: String,
        capabilities: VoiceDeviceCapabilities? = nil,
        isMacOS: Bool = VoiceModelCatalog.currentIsMacOS
    ) {
        guard let spec = VoiceModelCatalog.spec(for: modelId) else {
            states[modelId] = .failed(message: VoiceModelError.unknownModel(modelId).localizedDescription)
            return
        }
        guard downloadTasks[modelId] == nil else { return }

        let caps = capabilities ?? VoiceDeviceCapabilities.current(fileManager: fileManager)
        switch VoiceModelCatalog.eligibility(for: spec, capabilities: caps, isMacOS: isMacOS) {
        case .unsupportedOSOrHardware:
            states[modelId] = .failed(message: VoiceModelError.unsupportedHardware.localizedDescription)
            return
        case .lowDisk(let gb):
            states[modelId] = .failed(message: VoiceModelError.insufficientDisk(requiredGB: gb).localizedDescription)
            return
        case .supported:
            break
        }

        states[modelId] = .downloading(progress: 0.0)
        let targetDir = modelDirectory(for: modelId)
        let tempDir = modelsRootURL.appendingPathComponent("\(modelId).tmp", isDirectory: true)
        let fm = self.fileManager
        let urlSession = self.session

        let task = Task { [weak self] in
            guard let self else { return }
            do {
                try? fm.removeItem(at: tempDir)
                try fm.createDirectory(at: tempDir, withIntermediateDirectories: true)

                let filesToDownload = try await Self.resolveRepoFiles(
                    repoId: spec.repoId,
                    fallbackFiles: spec.downloadFiles,
                    session: urlSession
                )
                guard !filesToDownload.isEmpty else {
                    throw VoiceModelError.downloadFailed("No downloadable files found in \(spec.repoId).")
                }

                let totalCount = Double(filesToDownload.count)
                for (index, relativePath) in filesToDownload.enumerated() {
                    try Task.checkCancellation()
                    let encodedPath = relativePath
                        .split(separator: "/")
                        .map { $0.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? String($0) }
                        .joined(separator: "/")
                    guard let fileURL = URL(string: "https://huggingface.co/\(spec.repoId)/resolve/main/\(encodedPath)") else {
                        continue
                    }
                    let (downloadedURL, response) = try await urlSession.download(from: fileURL)
                    guard let http = response as? HTTPURLResponse, (200...299).contains(http.statusCode) else {
                        let code = (response as? HTTPURLResponse)?.statusCode ?? -1
                        throw VoiceModelError.downloadFailed("HTTP \(code) downloading \(relativePath)")
                    }
                    let destination = tempDir.appendingPathComponent(relativePath)
                    try fm.createDirectory(at: destination.deletingLastPathComponent(), withIntermediateDirectories: true)
                    if fm.fileExists(atPath: destination.path) {
                        try fm.removeItem(at: destination)
                    }
                    try fm.moveItem(at: downloadedURL, to: destination)

                    let pct = min(0.99, Double(index + 1) / totalCount)
                    await MainActor.run {
                        self.states[modelId] = .downloading(progress: pct)
                    }
                }

                try Task.checkCancellation()
                let marker = tempDir.appendingPathComponent(".installed")
                try Data(spec.repoId.utf8).write(to: marker, options: .atomic)

                if fm.fileExists(atPath: targetDir.path) {
                    try fm.removeItem(at: targetDir)
                }
                try fm.moveItem(at: tempDir, to: targetDir)

                await MainActor.run {
                    self.downloadTasks.removeValue(forKey: modelId)
                    self.states[modelId] = .installed(localURL: targetDir)
                    let targetSettings = self.customSettings ?? VoiceSettings.shared
                    if targetSettings.selectedLocalModelId == nil {
                        targetSettings.selectedLocalModelId = modelId
                    }
                }
            } catch is CancellationError {
                try? fm.removeItem(at: tempDir)
                await MainActor.run {
                    self.downloadTasks.removeValue(forKey: modelId)
                    self.states[modelId] = .notInstalled
                }
            } catch {
                try? fm.removeItem(at: tempDir)
                await MainActor.run {
                    self.downloadTasks.removeValue(forKey: modelId)
                    self.states[modelId] = .failed(message: error.localizedDescription)
                }
            }
        }
        downloadTasks[modelId] = task
    }

    func cancelDownload(modelId: String) {
        downloadTasks[modelId]?.cancel()
        downloadTasks.removeValue(forKey: modelId)
        let tempDir = modelsRootURL.appendingPathComponent("\(modelId).tmp", isDirectory: true)
        try? fileManager.removeItem(at: tempDir)
        states[modelId] = .notInstalled
    }

    func deleteModel(modelId: String) {
        cancelDownload(modelId: modelId)
        let dir = modelDirectory(for: modelId)
        try? fileManager.removeItem(at: dir)
        states[modelId] = .notInstalled
        let targetSettings = self.customSettings ?? VoiceSettings.shared
        if targetSettings.selectedLocalModelId == modelId {
            targetSettings.selectedLocalModelId = nil
        }
    }

    private static func resolveRepoFiles(
        repoId: String,
        fallbackFiles: [String],
        session: URLSession
    ) async throws -> [String] {
        guard let apiURL = URL(string: "https://huggingface.co/api/models/\(repoId)/tree/main") else {
            return fallbackFiles
        }
        do {
            let (data, response) = try await session.data(from: apiURL)
            guard let http = response as? HTTPURLResponse, (200...299).contains(http.statusCode),
                  let items = try JSONSerialization.jsonObject(with: data) as? [[String: Any]] else {
                return fallbackFiles
            }
            let files = items.compactMap { item -> String? in
                guard (item["type"] as? String) == "file",
                      let path = item["path"] as? String,
                      !path.isEmpty else { return nil }
                let lower = path.lowercased()
                if lower.hasSuffix(".md") || lower.hasPrefix(".git") { return nil }
                return path
            }
            return files.isEmpty ? fallbackFiles : files
        } catch {
            return fallbackFiles
        }
    }
}
