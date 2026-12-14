import Darwin
import Foundation

/// Lightweight in-process `127.0.0.1:0` loopback TCP listener for iOS, iPadOS, and remote macOS clients.
/// Bridges accepted `WKWebView` TCP connections over authenticated binary WebSocket streams
/// (`WS /api/intranet/connect?target=<target>&port=<port>`) so web services (including Vite/Next.js HMR WebSockets,
/// ES modules, and relative assets) load reliably over LAN, Tailcat, Tailscale, and Mesh QUIC tunnels.
final class IntranetLoopbackProxy: @unchecked Sendable {
    static let shared = IntranetLoopbackProxy()

    struct EndpointHandle: Equatable, Sendable {
        let key: String
        let localPort: Int

        func urlString(path: String) -> String {
            let clean = path.trimmingCharacters(in: .whitespacesAndNewlines)
            let normPath = clean.isEmpty ? "/" : (clean.hasPrefix("/") ? clean : "/\(clean)")
            let scheme = "http" + "://"
            return "\(scheme)127.0.0.1:\(localPort)\(normPath)"
        }
    }

    private final class ListenerEntry: @unchecked Sendable {
        let key: String
        let listenFD: Int32
        let localPort: Int
        let remotePort: Int
        var wsRequestBuilder: @Sendable () throws -> URLRequest
        private let lock = NSLock()
        private var closed = false
        private var activeFDs: Set<Int32> = []

        init(
            key: String,
            listenFD: Int32,
            localPort: Int,
            remotePort: Int,
            wsRequestBuilder: @escaping @Sendable () throws -> URLRequest
        ) {
            self.key = key
            self.listenFD = listenFD
            self.localPort = localPort
            self.remotePort = remotePort
            self.wsRequestBuilder = wsRequestBuilder
        }

        func updateBuilder(_ builder: @escaping @Sendable () throws -> URLRequest) {
            lock.lock()
            wsRequestBuilder = builder
            lock.unlock()
        }

        func currentBuilder() -> (@Sendable () throws -> URLRequest) {
            lock.lock()
            defer { lock.unlock() }
            return wsRequestBuilder
        }

        func trackClient(_ fd: Int32) -> Bool {
            lock.lock()
            defer { lock.unlock() }
            if closed { return false }
            activeFDs.insert(fd)
            return true
        }

        func untrackClient(_ fd: Int32) {
            lock.lock()
            activeFDs.remove(fd)
            lock.unlock()
        }

        func stop() {
            lock.lock()
            if closed {
                lock.unlock()
                return
            }
            closed = true
            let clients = Array(activeFDs)
            activeFDs.removeAll()
            lock.unlock()

            _ = Darwin.shutdown(listenFD, SHUT_RDWR)
            _ = Darwin.close(listenFD)
            for cfd in clients {
                _ = Darwin.shutdown(cfd, SHUT_RDWR)
                _ = Darwin.close(cfd)
            }
        }
    }

    private let lock = NSLock()
    private var entries: [String: ListenerEntry] = [:]

    private init() {}

    func acquireEndpoint(
        scope: String,
        target: String,
        remotePort: Int,
        wsRequestBuilder: @escaping @Sendable () throws -> URLRequest
    ) throws -> EndpointHandle {
        let key = "\(scope)|\(target)|\(remotePort)"
        lock.lock()
        if let existing = entries[key] {
            existing.updateBuilder(wsRequestBuilder)
            let port = existing.localPort
            lock.unlock()
            return EndpointHandle(key: key, localPort: port)
        }
        lock.unlock()

        let (fd, localPort) = try Self.bindLoopbackSocket()
        let entry = ListenerEntry(
            key: key,
            listenFD: fd,
            localPort: localPort,
            remotePort: remotePort,
            wsRequestBuilder: wsRequestBuilder
        )

        lock.lock()
        if let raced = entries[key] {
            raced.updateBuilder(wsRequestBuilder)
            let port = raced.localPort
            lock.unlock()
            entry.stop()
            return EndpointHandle(key: key, localPort: port)
        }
        entries[key] = entry
        lock.unlock()

        Self.startAcceptLoop(entry: entry)
        return EndpointHandle(key: key, localPort: localPort)
    }

    func stopAll() {
        lock.lock()
        let all = Array(entries.values)
        entries.removeAll()
        lock.unlock()
        for entry in all {
            entry.stop()
        }
    }

    private static func bindLoopbackSocket() throws -> (Int32, Int) {
        let fd = Darwin.socket(AF_INET, SOCK_STREAM, 0)
        guard fd >= 0 else {
            throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO)
        }
        var yes: Int32 = 1
        _ = Darwin.setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &yes, socklen_t(MemoryLayout<Int32>.size))
        _ = Darwin.setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &yes, socklen_t(MemoryLayout<Int32>.size))

        var addr = sockaddr_in()
        addr.sin_len = UInt8(MemoryLayout<sockaddr_in>.size)
        addr.sin_family = sa_family_t(AF_INET)
        addr.sin_port = 0
        addr.sin_addr = in_addr(s_addr: CFSwapInt32HostToBig(0x7F000001))

        let bindRes = withUnsafePointer(to: &addr) { ptr -> Int32 in
            ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) { saPtr in
                Darwin.bind(fd, saPtr, socklen_t(MemoryLayout<sockaddr_in>.size))
            }
        }
        guard bindRes == 0 else {
            let code = errno
            _ = Darwin.close(fd)
            throw POSIXError(POSIXErrorCode(rawValue: code) ?? .EIO)
        }
        guard Darwin.listen(fd, 64) == 0 else {
            let code = errno
            _ = Darwin.close(fd)
            throw POSIXError(POSIXErrorCode(rawValue: code) ?? .EIO)
        }

        var bound = sockaddr_in()
        var len = socklen_t(MemoryLayout<sockaddr_in>.size)
        let nameRes = withUnsafeMutablePointer(to: &bound) { ptr -> Int32 in
            ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) { saPtr in
                Darwin.getsockname(fd, saPtr, &len)
            }
        }
        guard nameRes == 0 else {
            let code = errno
            _ = Darwin.close(fd)
            throw POSIXError(POSIXErrorCode(rawValue: code) ?? .EIO)
        }
        let port = Int(CFSwapInt16BigToHost(bound.sin_port))
        return (fd, port)
    }

    private static func startAcceptLoop(entry: ListenerEntry) {
        DispatchQueue.global(qos: .userInitiated).async {
            while true {
                var clientAddr = sockaddr_in()
                var addrLen = socklen_t(MemoryLayout<sockaddr_in>.size)
                let clientFD = withUnsafeMutablePointer(to: &clientAddr) { ptr -> Int32 in
                    ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) { saPtr in
                        Darwin.accept(entry.listenFD, saPtr, &addrLen)
                    }
                }
                if clientFD < 0 {
                    if errno == EINTR { continue }
                    break
                }
                var yes: Int32 = 1
                _ = Darwin.setsockopt(clientFD, SOL_SOCKET, SO_NOSIGPIPE, &yes, socklen_t(MemoryLayout<Int32>.size))
                if !entry.trackClient(clientFD) {
                    _ = Darwin.close(clientFD)
                    break
                }
                bridgeClient(clientFD: clientFD, entry: entry)
            }
        }
    }

    private static func bridgeClient(clientFD: Int32, entry: ListenerEntry) {
        let req: URLRequest
        do {
            req = try entry.currentBuilder()()
        } catch {
            entry.untrackClient(clientFD)
            _ = Darwin.close(clientFD)
            return
        }

        final class BridgeBox: @unchecked Sendable {
            private let lock = NSLock()
            private var tornDown = false
            let clientFD: Int32
            let entry: ListenerEntry
            let ws: URLSessionWebSocketTask

            init(clientFD: Int32, entry: ListenerEntry, ws: URLSessionWebSocketTask) {
                self.clientFD = clientFD
                self.entry = entry
                self.ws = ws
            }

            func teardown() {
                lock.lock()
                if tornDown {
                    lock.unlock()
                    return
                }
                tornDown = true
                lock.unlock()

                entry.untrackClient(clientFD)
                _ = Darwin.shutdown(clientFD, SHUT_RDWR)
                _ = Darwin.close(clientFD)
                ws.cancel(with: .normalClosure, reason: nil)
            }
        }

        let ws = hubWebSocketSession.webSocketTask(with: req)
        let box = BridgeBox(clientFD: clientFD, entry: entry, ws: ws)
        let del = HubWebSocketTaskDelegate(
            onOpen: {},
            onClose: { _, _ in
                box.teardown()
            }
        )
        ws.delegate = del
        ws.resume()

        // WebSocket -> local WKWebView socket
        Task.detached(priority: .userInitiated) {
            _ = del // retain delegate while stream lives
            defer { box.teardown() }
            while !Task.isCancelled {
                do {
                    let msg = try await ws.receive()
                    let payload: Data
                    switch msg {
                    case .data(let d):
                        payload = d
                    case .string(let s):
                        payload = Data(s.utf8)
                    @unknown default:
                        continue
                    }
                    if !payload.isEmpty, !writeAll(fd: clientFD, data: payload) {
                        return
                    }
                } catch {
                    return
                }
            }
        }

        // Local WKWebView socket -> WebSocket (rewriting initial Host/Origin/Referer header block)
        DispatchQueue.global(qos: .userInitiated).async {
            var headerBuf = Data()
            var headerRewritten = false
            let maxHeaderScan = 32 * 1024
            var rawBuf = [UInt8](repeating: 0, count: 32 * 1024)
            let marker = Data([13, 10, 13, 10]) // \r\n\r\n

            while true {
                let n = Darwin.read(clientFD, &rawBuf, rawBuf.count)
                if n < 0 {
                    if errno == EINTR { continue }
                    box.teardown()
                    return
                }
                if n == 0 {
                    if !headerRewritten && !headerBuf.isEmpty {
                        let out = rewriteHTTPRequestHeaders(
                            headerBuf,
                            localPort: entry.localPort,
                            remotePort: entry.remotePort
                        )
                        let sem = DispatchSemaphore(value: 0)
                        ws.send(.data(out)) { _ in sem.signal() }
                        _ = sem.wait(timeout: .now() + 5)
                    }
                    box.teardown()
                    return
                }

                let chunk = Data(rawBuf[0..<n])
                let toSend: Data
                if !headerRewritten {
                    headerBuf.append(chunk)
                    if let range = headerBuf.range(of: marker) {
                        headerRewritten = true
                        let headPart = headerBuf.subdata(in: 0..<range.upperBound)
                        let bodyRest = headerBuf.subdata(in: range.upperBound..<headerBuf.count)
                        headerBuf.removeAll(keepingCapacity: false)
                        var rewritten = rewriteHTTPRequestHeaders(
                            headPart,
                            localPort: entry.localPort,
                            remotePort: entry.remotePort
                        )
                        if !bodyRest.isEmpty {
                            rewritten.append(bodyRest)
                        }
                        toSend = rewritten
                    } else if headerBuf.count >= maxHeaderScan {
                        headerRewritten = true
                        toSend = headerBuf
                        headerBuf.removeAll(keepingCapacity: false)
                    } else {
                        continue
                    }
                } else {
                    toSend = chunk
                }

                let sem = DispatchSemaphore(value: 0)
                var sendErr: Error?
                ws.send(.data(toSend)) { err in
                    sendErr = err
                    sem.signal()
                }
                _ = sem.wait(timeout: .now() + 30)
                if sendErr != nil {
                    box.teardown()
                    return
                }
            }
        }
    }

    private static func rewriteHTTPRequestHeaders(_ headerData: Data, localPort: Int, remotePort: Int) -> Data {
        guard let raw = String(data: headerData, encoding: .isoLatin1) else {
            return headerData
        }
        let lines = raw.components(separatedBy: "\r\n")
        guard lines.count >= 2 else { return headerData }
        let localA = "127.0.0.1:\(localPort)"
        let localB = "localhost:\(localPort)"
        let remoteHost = "localhost:\(remotePort)"

        var outLines: [String] = []
        outLines.reserveCapacity(lines.count)
        for (idx, line) in lines.enumerated() {
            if idx == 0 {
                outLines.append(line)
                continue
            }
            let lower = line.lowercased()
            if lower.hasPrefix("host:") || lower.hasPrefix("origin:") || lower.hasPrefix("referer:") {
                let replaced = line
                    .replacingOccurrences(of: localA, with: remoteHost)
                    .replacingOccurrences(of: localB, with: remoteHost)
                outLines.append(replaced)
            } else {
                outLines.append(line)
            }
        }
        let joined = outLines.joined(separator: "\r\n")
        return joined.data(using: .isoLatin1) ?? headerData
    }

    private static func writeAll(fd: Int32, data: Data) -> Bool {
        data.withUnsafeBytes { rawBuf in
            guard let base = rawBuf.baseAddress else { return true }
            var offset = 0
            var remaining = rawBuf.count
            while remaining > 0 {
                let w = Darwin.write(fd, base.advanced(by: offset), remaining)
                if w < 0 {
                    if errno == EINTR { continue }
                    return false
                }
                if w == 0 { return false }
                offset += w
                remaining -= w
            }
            return true
        }
    }
}
