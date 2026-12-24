import Foundation

// Compile & run standalone from worktree root:
//   swiftc -parse-as-library \
//     apps/apple/Tests/VoiceModelManagerTests.swift \
//     apps/apple/Pebble/Voice/VoiceSettings.swift \
//     apps/apple/Pebble/Voice/VoiceModelCatalog.swift \
//     apps/apple/Pebble/Voice/VoiceModelManager.swift \
//     -o /tmp/voice_model_manager_tests && /tmp/voice_model_manager_tests

// Standalone test stubs matching helpers in Platform.swift
var platformIsMacOS: Bool {
    #if os(macOS)
    return true
    #else
    return false
    #endif
}
func platformIsModernAppleChip(physicalMemoryGB: Double) -> Bool {
    #if os(macOS) && arch(arm64)
    return true
    #else
    return physicalMemoryGB >= 7.2
    #endif
}

private final class MockURLProtocol: URLProtocol, @unchecked Sendable {
    nonisolated(unsafe) static var handler: ((URLRequest) throws -> (HTTPURLResponse, Data))?
    nonisolated(unsafe) static var requestedURLs: [URL] = []
    private static let lock = NSLock()

    static func reset(handler: @escaping (URLRequest) throws -> (HTTPURLResponse, Data)) {
        lock.withLock {
            self.handler = handler
            self.requestedURLs = []
        }
    }

    static func recordedURLs() -> [URL] {
        lock.withLock { requestedURLs }
    }

    override class func canInit(with request: URLRequest) -> Bool { true }
    override class func canonicalRequest(for request: URLRequest) -> URLRequest { request }

    override func startLoading() {
        guard let url = request.url else {
            client?.urlProtocol(self, didFailWithError: URLError(.badURL))
            return
        }
        let handler: ((URLRequest) throws -> (HTTPURLResponse, Data))? = Self.lock.withLock {
            Self.requestedURLs.append(url)
            return Self.handler
        }
        guard let handler else {
            client?.urlProtocol(self, didFailWithError: URLError(.badServerResponse))
            return
        }
        do {
            let (response, data) = try handler(request)
            client?.urlProtocol(self, didReceive: response, cacheStoragePolicy: .notAllowed)
            client?.urlProtocol(self, didLoad: data)
            client?.urlProtocolDidFinishLoading(self)
        } catch {
            client?.urlProtocol(self, didFailWithError: error)
        }
    }

    override func stopLoading() {}
}

private func makeMockSession() -> URLSession {
    let config = URLSessionConfiguration.ephemeral
    config.protocolClasses = [MockURLProtocol.self]
    return URLSession(configuration: config)
}

private func httpResponse(url: URL, status: Int) -> HTTPURLResponse {
    HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/1.1", headerFields: nil)!
}

@MainActor
private func waitForCondition(
    timeoutSeconds: TimeInterval = 5.0,
    condition: () -> Bool
) async -> Bool {
    let deadline = Date().addingTimeInterval(timeoutSeconds)
    while Date() < deadline {
        if condition() { return true }
        try? await Task.sleep(for: .milliseconds(15))
    }
    return condition()
}

private var passed = 0
private var failed = 0

private func check(_ condition: Bool, _ label: String, file: String = #file, line: Int = #line) {
    if condition {
        passed += 1
        print("  [PASS] \(label)")
    } else {
        failed += 1
        print("  [FAIL] \(label) (\(file):\(line))")
    }
}

@main
struct VoiceModelManagerTestsRunner {
    @MainActor
    static func main() async {
        print("Running VoiceModelManagerTests...")

        let fm = FileManager.default
        let tempRoot = fm.temporaryDirectory
            .appendingPathComponent("pebble-voice-model-tests-\(UUID().uuidString)", isDirectory: true)
        try? fm.createDirectory(at: tempRoot, withIntermediateDirectories: true)
        defer { try? fm.removeItem(at: tempRoot) }

        let suiteName = "pebble.voice.model.tests.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suiteName)!
        defer { defaults.removePersistentDomain(forName: suiteName) }
        let settings = VoiceSettings(defaults: defaults)

        let session = makeMockSession()
        let manager = VoiceModelManager(
            fileManager: fm,
            session: session,
            modelsRootURL: tempRoot,
            settings: settings
        )

        let supportedCaps = VoiceDeviceCapabilities(
            osMajorVersion: 27,
            osMinorVersion: 0,
            isAppleSiliconOrModernChip: true,
            physicalMemoryGB: 32,
            freeDiskGB: 50
        )
        let modelId = VoiceModelCatalog.qwen06bCoreMLId
        let spec = VoiceModelCatalog.spec(for: modelId)!

        // 1. Unknown modelId error
        manager.startDownload(modelId: "does-not-exist", capabilities: supportedCaps, isMacOS: true)
        if case .failed(let msg) = manager.state(for: "does-not-exist") {
            check(msg.contains("Unknown voice model"), "unknown modelId enters .failed with descriptive message")
        } else {
            check(false, "unknown modelId enters .failed with descriptive message")
        }

        // 2. Unsupported OS/hardware gate
        let oldOSCaps = VoiceDeviceCapabilities(
            osMajorVersion: 14,
            osMinorVersion: 0,
            isAppleSiliconOrModernChip: true,
            physicalMemoryGB: 16,
            freeDiskGB: 50
        )
        manager.startDownload(modelId: modelId, capabilities: oldOSCaps, isMacOS: true)
        if case .failed(let msg) = manager.state(for: modelId) {
            check(msg.contains("OS or hardware"), "unsupported OS enters .failed")
        } else {
            check(false, "unsupported OS enters .failed")
        }

        // 3. Low disk gate
        let lowDiskCaps = VoiceDeviceCapabilities(
            osMajorVersion: 27,
            osMinorVersion: 0,
            isAppleSiliconOrModernChip: true,
            physicalMemoryGB: 16,
            freeDiskGB: 1.0
        )
        manager.startDownload(modelId: modelId, capabilities: lowDiskCaps, isMacOS: true)
        if case .failed(let msg) = manager.state(for: modelId) {
            check(msg.contains("3 GB"), "low disk gate enters .failed mentioning required GB")
        } else {
            check(false, "low disk gate enters .failed mentioning required GB")
        }

        // 4. HF tree API 500 fallback to spec.downloadFiles + monotonic progress
        MockURLProtocol.reset { req in
            let url = req.url!
            if url.path.contains("/api/models/") {
                return (httpResponse(url: url, status: 500), Data("server error".utf8))
            }
            return (httpResponse(url: url, status: 200), Data("{\"ok\":true}".utf8))
        }

        var observedProgress: [Double] = []
        manager.startDownload(modelId: modelId, capabilities: supportedCaps, isMacOS: true)
        let deadline = Date().addingTimeInterval(5.0)
        while Date() < deadline {
            switch manager.state(for: modelId) {
            case .downloading(let p):
                if observedProgress.last != p {
                    observedProgress.append(p)
                }
            case .installed:
                break
            default:
                break
            }
            if manager.state(for: modelId).isInstalled { break }
            try? await Task.sleep(for: .milliseconds(5))
        }
        check(manager.state(for: modelId).isInstalled, "HF tree 500 falls back to spec.downloadFiles and installs")
        let downloadedNames = MockURLProtocol.recordedURLs()
            .filter { $0.path.contains("/resolve/main/") }
            .map { $0.lastPathComponent }
        check(downloadedNames == spec.downloadFiles, "fallback downloaded exact spec.downloadFiles list")
        let isMonotonic = zip(observedProgress, observedProgress.dropFirst()).allSatisfy { $0 <= $1 }
        check(isMonotonic, "download progress increases monotonically (\(observedProgress))")
        check(settings.selectedLocalModelId == modelId, "successful install sets selectedLocalModelId when unset")

        // 5. deleteModel() clears selectedLocalModelId when deleting active model
        manager.deleteModel(modelId: modelId)
        check(manager.state(for: modelId) == .notInstalled, "deleteModel resets state to .notInstalled")
        check(settings.selectedLocalModelId == nil, "deleteModel clears selectedLocalModelId when deleting active model")
        check(!fm.fileExists(atPath: manager.modelDirectory(for: modelId).path), "deleteModel removes model directory")

        // 6. HTTP 404 cleans up .tmp and transitions to .failed
        MockURLProtocol.reset { req in
            let url = req.url!
            if url.path.contains("/api/models/") {
                let json = "[{\"type\":\"file\",\"path\":\"missing.bin\"}]"
                return (httpResponse(url: url, status: 200), Data(json.utf8))
            }
            return (httpResponse(url: url, status: 404), Data("not found".utf8))
        }
        manager.startDownload(modelId: modelId, capabilities: supportedCaps, isMacOS: true)
        let failedDone = await waitForCondition {
            if case .failed = manager.state(for: modelId) { return true }
            return false
        }
        check(failedDone, "HTTP 404 transitions state to .failed")
        let tempDir = tempRoot.appendingPathComponent("\(modelId).tmp", isDirectory: true)
        check(!fm.fileExists(atPath: tempDir.path), "HTTP 404 cleans up .tmp directory")

        // 7. cancelDownload() cleans up .tmp and transitions to .notInstalled
        MockURLProtocol.reset { req in
            Thread.sleep(forTimeInterval: 0.25)
            let url = req.url!
            if url.path.contains("/api/models/") {
                let json = "[{\"type\":\"file\",\"path\":\"big.bin\"}]"
                return (httpResponse(url: url, status: 200), Data(json.utf8))
            }
            return (httpResponse(url: url, status: 200), Data("payload".utf8))
        }
        manager.startDownload(modelId: modelId, capabilities: supportedCaps, isMacOS: true)
        check(manager.state(for: modelId).isDownloading, "download enters .downloading before cancel")
        manager.cancelDownload(modelId: modelId)
        check(manager.state(for: modelId) == .notInstalled, "cancelDownload transitions state to .notInstalled")
        check(!fm.fileExists(atPath: tempDir.path), "cancelDownload cleans up .tmp directory")

        // 8. .installed marker recovery on refreshInstalledStates()
        let recoveryDir = manager.modelDirectory(for: modelId)
        try? fm.createDirectory(at: recoveryDir, withIntermediateDirectories: true)
        let markerURL = recoveryDir.appendingPathComponent(".installed")
        try? Data(spec.repoId.utf8).write(to: markerURL, options: .atomic)
        manager.refreshInstalledStates()
        check(manager.state(for: modelId) == .installed(localURL: recoveryDir), "refreshInstalledStates recovers .installed marker")

        print("Results: \(passed) passed, \(failed) failed")
        if failed > 0 { exit(1) }
    }
}
