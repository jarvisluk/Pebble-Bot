import Foundation

struct DesktopRemoteFileItem: Identifiable, Equatable, Decodable, Sendable {
    var name: String
    var size: Int64?
    var modTime: String?
    var isDir: Bool?
    var id: String { name }
}

enum DesktopFileTransferClient {
    private struct FileListEnvelope: Decodable {
        var files: [DesktopRemoteFileItem]?
        var items: [DesktopRemoteFileItem]?
    }

    private static func makeURL(baseURL: String, path: String, queryItems: [URLQueryItem]) throws -> URL {
        guard !baseURL.isEmpty, var comps = URLComponents(string: baseURL) else {
            throw URLError(.badURL)
        }
        comps.path = path
        comps.queryItems = queryItems
        guard let url = comps.url else { throw URLError(.badURL) }
        return url
    }

    static func listFiles(baseURL: String, authToken: String, target: String) async throws -> [DesktopRemoteFileItem] {
        let url = try makeURL(baseURL: baseURL, path: "/api/desktop/v2/files/list", queryItems: [URLQueryItem(name: "target", value: target)])
        var req = URLRequest(url: url)
        req.httpMethod = "GET"
        req.timeoutInterval = 20
        APIClient.attachClientHeaders(&req)
        if !authToken.isEmpty { req.setValue("Bearer \(authToken)", forHTTPHeaderField: "Authorization") }
        let (data, resp) = try await URLSession.shared.data(for: req)
        if let http = resp as? HTTPURLResponse, !(200...299).contains(http.statusCode) {
            throw HubError(message: HTTPURLResponse.localizedString(forStatusCode: http.statusCode))
        }
        if let env = try? SharedJSONCodec.decode(FileListEnvelope.self, from: data) {
            return env.files ?? env.items ?? []
        }
        if let direct = try? SharedJSONCodec.decode([DesktopRemoteFileItem].self, from: data) {
            return direct
        }
        return []
    }

    static func uploadFile(baseURL: String, authToken: String, target: String, fileURL: URL) async throws {
        let scoped = fileURL.startAccessingSecurityScopedResource()
        defer { if scoped { fileURL.stopAccessingSecurityScopedResource() } }
        let fileData = try Data(contentsOf: fileURL)
        let filename = fileURL.lastPathComponent.isEmpty ? "upload.bin" : fileURL.lastPathComponent
        let url = try makeURL(baseURL: baseURL, path: "/api/desktop/v2/files/upload", queryItems: [URLQueryItem(name: "target", value: target)])
        let boundary = "Boundary-\(UUID().uuidString)"
        var req = URLRequest(url: url)
        req.httpMethod = "POST"
        req.timeoutInterval = 120
        APIClient.attachClientHeaders(&req)
        if !authToken.isEmpty { req.setValue("Bearer \(authToken)", forHTTPHeaderField: "Authorization") }
        req.setValue("multipart/form-data; boundary=\(boundary)", forHTTPHeaderField: "Content-Type")
        let safeName = filename.replacingOccurrences(of: "\"", with: "_")
        let header = "--\(boundary)\r\nContent-Disposition: form-data; name=\"file\"; filename=\"\(safeName)\"\r\nContent-Type: application/octet-stream\r\n\r\n"
        let trailer = "\r\n--\(boundary)--\r\n"
        var body = Data()
        body.reserveCapacity(header.utf8.count + fileData.count + trailer.utf8.count)
        body.append(contentsOf: header.utf8)
        body.append(fileData)
        body.append(contentsOf: trailer.utf8)
        let (_, resp) = try await URLSession.shared.upload(for: req, from: body)
        if let http = resp as? HTTPURLResponse, !(200...299).contains(http.statusCode) {
            throw HubError(message: HTTPURLResponse.localizedString(forStatusCode: http.statusCode))
        }
    }

    static func downloadFileData(baseURL: String, authToken: String, target: String, name: String) async throws -> Data {
        let url = try makeURL(baseURL: baseURL, path: "/api/desktop/v2/files/download", queryItems: [
            URLQueryItem(name: "target", value: target),
            URLQueryItem(name: "name", value: name)
        ])
        var req = URLRequest(url: url)
        req.httpMethod = "GET"
        req.timeoutInterval = 120
        APIClient.attachClientHeaders(&req)
        if !authToken.isEmpty { req.setValue("Bearer \(authToken)", forHTTPHeaderField: "Authorization") }
        let (data, resp) = try await URLSession.shared.data(for: req)
        if let http = resp as? HTTPURLResponse, !(200...299).contains(http.statusCode) {
            throw HubError(message: HTTPURLResponse.localizedString(forStatusCode: http.statusCode))
        }
        return data
    }
}

extension HubStore {
    func makeDesktopV2AudioWSRequest(target: String) -> URLRequest? {
        guard !baseURL.isEmpty, var comps = URLComponents(string: baseURL) else { return nil }
        comps.scheme = (comps.scheme?.lowercased() == "https") ? "wss" : "ws"
        comps.path = "/api/desktop/v2/audio/ws"
        comps.queryItems = [URLQueryItem(name: "target", value: target)]
        guard let url = comps.url else { return nil }
        var req = URLRequest(url: url)
        APIClient.attachClientHeaders(&req)
        if !authToken.isEmpty { req.setValue("Bearer \(authToken)", forHTTPHeaderField: "Authorization") }
        return req
    }
}
