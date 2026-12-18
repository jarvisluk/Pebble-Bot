import Darwin; import Foundation
final class IntranetLoopbackProxy: @unchecked Sendable {
    static let shared = IntranetLoopbackProxy()
    struct EndpointHandle: Equatable, Sendable {
        let key: String; let localPort: Int
        func urlString(path: String) -> String {
            let clean = path.trimmingCharacters(in: .whitespacesAndNewlines); let normPath = clean.isEmpty ? "/" : (clean.hasPrefix("/") ? clean : "/\(clean)"); let scheme = "http" + "://"; return "\(scheme)127.0.0.1:\(localPort)\(normPath)"
        }
    }
    private final class ListenerEntry: @unchecked Sendable {
        let key: String; let listenFD: Int32; let localPort: Int; let remotePort: Int; var wsRequestBuilder: @Sendable () throws -> URLRequest; private let lock = NSLock(); private var closed = false; private var activeFDs: Set<Int32> = []; init(key: String, listenFD: Int32, localPort: Int, remotePort: Int, wsRequestBuilder: @escaping @Sendable () throws -> URLRequest) { self.key = key; self.listenFD = listenFD; self.localPort = localPort; self.remotePort = remotePort; self.wsRequestBuilder = wsRequestBuilder }; func updateBuilder(_ builder: @escaping @Sendable () throws -> URLRequest) { lock.lock(); wsRequestBuilder = builder; lock.unlock() }
        func currentBuilder() -> (@Sendable () throws -> URLRequest) {
            lock.lock(); defer { lock.unlock() }; return wsRequestBuilder
        }
        func trackClient(_ fd: Int32) -> Bool {
            lock.lock(); defer { lock.unlock() }; if closed { return false }; activeFDs.insert(fd); return true
        }
        func untrackClient(_ fd: Int32) { lock.lock(); activeFDs.remove(fd); lock.unlock() }
        func stop() {
            lock.lock(); if closed { lock.unlock(); return }; closed = true; let clients = Array(activeFDs); activeFDs.removeAll(); lock.unlock(); _ = Darwin.shutdown(listenFD, SHUT_RDWR); _ = Darwin.close(listenFD); for cfd in clients { _ = Darwin.shutdown(cfd, SHUT_RDWR); _ = Darwin.close(cfd) }
        }
    }
    private let lock = NSLock(); private var entries: [String: ListenerEntry] = [:]; private init() {}
    func acquireEndpoint(scope: String, target: String, remotePort: Int, wsRequestBuilder: @escaping @Sendable () throws -> URLRequest) throws -> EndpointHandle {
        let key = "\(scope)|\(target)|\(remotePort)"; lock.lock(); if let existing = entries[key] { existing.updateBuilder(wsRequestBuilder); let port = existing.localPort; lock.unlock(); return EndpointHandle(key: key, localPort: port) }; lock.unlock(); let (fd, localPort) = try Self.bindLoopbackSocket(); let entry = ListenerEntry(key: key, listenFD: fd, localPort: localPort, remotePort: remotePort, wsRequestBuilder: wsRequestBuilder); lock.lock(); if let raced = entries[key] { raced.updateBuilder(wsRequestBuilder); let port = raced.localPort; lock.unlock(); entry.stop(); return EndpointHandle(key: key, localPort: port) }; entries[key] = entry; lock.unlock(); Self.startAcceptLoop(entry: entry); return EndpointHandle(key: key, localPort: localPort)
    }
    func stopAll() {
        lock.lock(); let all = Array(entries.values); entries.removeAll(); lock.unlock(); for entry in all { entry.stop() }
    }
    private static func bindLoopbackSocket() throws -> (Int32, Int) {
        let fd = Darwin.socket(AF_INET, SOCK_STREAM, 0); guard fd >= 0 else { throw POSIXError(POSIXErrorCode(rawValue: errno) ?? .EIO) }; var yes: Int32 = 1; _ = Darwin.setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &yes, socklen_t(MemoryLayout<Int32>.size)); _ = Darwin.setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &yes, socklen_t(MemoryLayout<Int32>.size)); var addr = sockaddr_in(); addr.sin_len = UInt8(MemoryLayout<sockaddr_in>.size); addr.sin_family = sa_family_t(AF_INET); addr.sin_port = 0; addr.sin_addr = in_addr(s_addr: CFSwapInt32HostToBig(0x7F000001))
        let bindRes = withUnsafePointer(to: &addr) { ptr -> Int32 in
            ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) { saPtr in Darwin.bind(fd, saPtr, socklen_t(MemoryLayout<sockaddr_in>.size)) }
        }
        guard bindRes == 0 else { let code = errno; _ = Darwin.close(fd); throw POSIXError(POSIXErrorCode(rawValue: code) ?? .EIO) }; guard Darwin.listen(fd, 64) == 0 else { let code = errno; _ = Darwin.close(fd); throw POSIXError(POSIXErrorCode(rawValue: code) ?? .EIO) }; var bound = sockaddr_in(); var len = socklen_t(MemoryLayout<sockaddr_in>.size)
        let nameRes = withUnsafeMutablePointer(to: &bound) { ptr -> Int32 in
            ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) { saPtr in Darwin.getsockname(fd, saPtr, &len) }
        }
        guard nameRes == 0 else { let code = errno; _ = Darwin.close(fd); throw POSIXError(POSIXErrorCode(rawValue: code) ?? .EIO) }; let port = Int(CFSwapInt16BigToHost(bound.sin_port)); return (fd, port)
    }
    private static func startAcceptLoop(entry: ListenerEntry) {
        DispatchQueue.global(qos: .userInitiated).async {
            while true {
                var clientAddr = sockaddr_in(); var addrLen = socklen_t(MemoryLayout<sockaddr_in>.size)
                let clientFD = withUnsafeMutablePointer(to: &clientAddr) { ptr -> Int32 in
                    ptr.withMemoryRebound(to: sockaddr.self, capacity: 1) { saPtr in Darwin.accept(entry.listenFD, saPtr, &addrLen) }
                }
                if clientFD < 0 {
                    if errno == EINTR { continue }; break
                }
                var yes: Int32 = 1; _ = Darwin.setsockopt(clientFD, SOL_SOCKET, SO_NOSIGPIPE, &yes, socklen_t(MemoryLayout<Int32>.size)); if !entry.trackClient(clientFD) { _ = Darwin.close(clientFD); break }; bridgeClient(clientFD: clientFD, entry: entry)
            }
        }
    }
    private static func bridgeClient(clientFD: Int32, entry: ListenerEntry) {
        let req: URLRequest; do { req = try entry.currentBuilder()() } catch { entry.untrackClient(clientFD); _ = Darwin.close(clientFD); return }
        final class BridgeBox: @unchecked Sendable {
            private let lock = NSLock(); private var tornDown = false; let clientFD: Int32; let entry: ListenerEntry; let ws: URLSessionWebSocketTask; init(clientFD: Int32, entry: ListenerEntry, ws: URLSessionWebSocketTask) { self.clientFD = clientFD; self.entry = entry; self.ws = ws }
            func teardown() {
                lock.lock(); if tornDown { lock.unlock(); return }; tornDown = true; lock.unlock(); entry.untrackClient(clientFD); _ = Darwin.shutdown(clientFD, SHUT_RDWR); _ = Darwin.close(clientFD); ws.cancel(with: .normalClosure, reason: nil)
            }
        }
        let ws = hubWebSocketSession.webSocketTask(with: req); let box = BridgeBox(clientFD: clientFD, entry: entry, ws: ws); let del = HubWebSocketTaskDelegate(onOpen: {}, onClose: { _, _ in box.teardown() }); ws.delegate = del; ws.resume()
        Task.detached(priority: .userInitiated) {
            _ = del; defer { box.teardown() }
            while !Task.isCancelled {
                do {
                    let msg = try await ws.receive(); let payload: Data
                    switch msg {
                    case .data(let d): payload = d
                    case .string(let s):
                        payload = Data(s.utf8)
                    @unknown default:
                        continue
                    }
                    if !payload.isEmpty, !writeAll(fd: clientFD, data: payload) { return }
                } catch { return }
            }
        }
        DispatchQueue.global(qos: .userInitiated).async {
            var headerBuf = Data(); var headerRewritten = false; let maxHeaderScan = 32 * 1024; var rawBuf = [UInt8](repeating: 0, count: 32 * 1024); let marker = Data([13, 10, 13, 10])
            while true {
                let n = Darwin.read(clientFD, &rawBuf, rawBuf.count)
                if n < 0 {
                    if errno == EINTR { continue }; box.teardown(); return
                }
                if n == 0 {
                    if !headerRewritten && !headerBuf.isEmpty {
                        let out = rewriteHTTPRequestHeaders(headerBuf, localPort: entry.localPort, remotePort: entry.remotePort); let sem = DispatchSemaphore(value: 0); ws.send(.data(out)) { _ in sem.signal() }; _ = sem.wait(timeout: .now() + 5)
                    }
                    box.teardown(); return
                }
                let chunk = Data(rawBuf[0..<n]); let toSend: Data
                if !headerRewritten {
                    headerBuf.append(chunk)
                    if let range = headerBuf.range(of: marker) {
                        headerRewritten = true; let headPart = headerBuf.subdata(in: 0..<range.upperBound); let bodyRest = headerBuf.subdata(in: range.upperBound..<headerBuf.count); headerBuf.removeAll(keepingCapacity: false); var rewritten = rewriteHTTPRequestHeaders(headPart, localPort: entry.localPort, remotePort: entry.remotePort); if !bodyRest.isEmpty { rewritten.append(bodyRest) }; toSend = rewritten
                    } else if headerBuf.count >= maxHeaderScan { headerRewritten = true; toSend = headerBuf; headerBuf.removeAll(keepingCapacity: false) } else { continue }
                } else { toSend = chunk }
                let sem = DispatchSemaphore(value: 0)
                var sendErr: Error?
                ws.send(.data(toSend)) { err in sendErr = err; sem.signal() }; _ = sem.wait(timeout: .now() + 30); if sendErr != nil { box.teardown(); return }
            }
        }
    }
    private static let hostPrefixBytes: [UInt8] = [0x68, 0x6F, 0x73, 0x74, 0x3A] // "host:"
    private static let originPrefixBytes: [UInt8] = [0x6F, 0x72, 0x69, 0x67, 0x69, 0x6E, 0x3A] // "origin:"
    private static let refererPrefixBytes: [UInt8] = [0x72, 0x65, 0x66, 0x65, 0x72, 0x65, 0x72, 0x3A] // "referer:"
    @inline(__always)
    private static func hasASCIIPrefixCI(_ buf: UnsafeBufferPointer<UInt8>, at start: Int, end: Int, lower: [UInt8]) -> Bool {
        let len = lower.count
        guard end - start >= len else { return false }
        for k in 0..<len {
            var b = buf[start + k]
            if b >= 0x41 && b <= 0x5A { b &+= 32 }
            if b != lower[k] { return false }
        }
        return true
    }
    @inline(__always)
    private static func matchBytes(_ buf: UnsafeBufferPointer<UInt8>, at pos: Int, end: Int, needle: [UInt8]) -> Bool {
        let len = needle.count
        guard end - pos >= len else { return false }
        for k in 0..<len {
            if buf[pos + k] != needle[k] { return false }
        }
        return true
    }
    static func rewriteHTTPRequestHeaders(_ headerData: Data, localPort: Int, remotePort: Int) -> Data {
        let localABytes = Array("127.0.0.1:\(localPort)".utf8)
        let localBBytes = Array("localhost:\(localPort)".utf8)
        let remoteBytes = Array("localhost:\(remotePort)".utf8)
        return headerData.withUnsafeBytes { rawBuf -> Data in
            let buf = rawBuf.bindMemory(to: UInt8.self)
            let count = buf.count
            guard count >= 2 else { return headerData }
            // Locate first \r\n (request line boundary). If absent, fewer than 2 lines.
            var firstCRLF = -1
            var scan = 0
            while scan + 1 < count {
                if buf[scan] == 0x0D && buf[scan + 1] == 0x0A {
                    firstCRLF = scan
                    break
                }
                scan += 1
            }
            guard firstCRLF >= 0 else { return headerData }
            var out: [UInt8]? = nil
            var lineStart = firstCRLF + 2
            var i = lineStart
            func processLine(start: Int, end: Int, trailingCRLF: Bool) {
                let isTargetHeader =
                    hasASCIIPrefixCI(buf, at: start, end: end, lower: hostPrefixBytes) ||
                    hasASCIIPrefixCI(buf, at: start, end: end, lower: originPrefixBytes) ||
                    hasASCIIPrefixCI(buf, at: start, end: end, lower: refererPrefixBytes)
                if isTargetHeader {
                    var p = start
                    var lastCopy = start
                    let lenA = localABytes.count
                    let lenB = localBBytes.count
                    while p < end {
                        let b = buf[p]
                        if b == 0x31 /* '1' */ && matchBytes(buf, at: p, end: end, needle: localABytes) {
                            if out == nil {
                                var arr: [UInt8] = []
                                arr.reserveCapacity(count + 16)
                                arr.append(contentsOf: buf[0..<start])
                                out = arr
                            }
                            if p > lastCopy { out!.append(contentsOf: buf[lastCopy..<p]) }
                            out!.append(contentsOf: remoteBytes)
                            p += lenA
                            lastCopy = p
                            continue
                        } else if b == 0x6C /* 'l' */ && matchBytes(buf, at: p, end: end, needle: localBBytes) {
                            if localPort != remotePort {
                                if out == nil {
                                    var arr: [UInt8] = []
                                    arr.reserveCapacity(count + 16)
                                    arr.append(contentsOf: buf[0..<start])
                                    out = arr
                                }
                                if p > lastCopy { out!.append(contentsOf: buf[lastCopy..<p]) }
                                out!.append(contentsOf: remoteBytes)
                                p += lenB
                                lastCopy = p
                                continue
                            }
                        }
                        p += 1
                    }
                    if out != nil {
                        if lastCopy < end { out!.append(contentsOf: buf[lastCopy..<end]) }
                        if trailingCRLF { out!.append(0x0D); out!.append(0x0A) }
                    }
                } else if out != nil {
                    if start < end { out!.append(contentsOf: buf[start..<end]) }
                    if trailingCRLF { out!.append(0x0D); out!.append(0x0A) }
                }
            }
            while i < count {
                if i + 1 < count && buf[i] == 0x0D && buf[i + 1] == 0x0A {
                    processLine(start: lineStart, end: i, trailingCRLF: true)
                    i += 2
                    lineStart = i
                } else {
                    i += 1
                }
            }
            processLine(start: lineStart, end: count, trailingCRLF: false)
            if let out { return Data(out) }
            return headerData
        }
    }
    private static func writeAll(fd: Int32, data: Data) -> Bool {
        data.withUnsafeBytes { rawBuf in
            guard let base = rawBuf.baseAddress else { return true }; var offset = 0; var remaining = rawBuf.count
            while remaining > 0 {
                let w = Darwin.write(fd, base.advanced(by: offset), remaining)
                if w < 0 {
                    if errno == EINTR { continue }; return false
                }
                if w == 0 { return false }; offset += w; remaining -= w
            }
            return true
        }
    }
}
