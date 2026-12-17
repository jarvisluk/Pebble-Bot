import Foundation
import Observation
import SwiftUI
import WebKit
#if os(macOS) // nativecheck:allow
import AppKit
#else
import UIKit
#endif

enum TerminalCopyOutcome: Equatable {
    case copiedSelection
    case copiedVisible
    case nothingToCopy
}

enum TerminalPasteOutcome: Equatable {
    case pasted
    case emptyClipboard
}

struct TerminalOutputBatcher: Sendable {
    let intervalSec: TimeInterval
    let maxChunks: Int
    let maxChars: Int
    private(set) var pending: [String] = []
    private(set) var pendingChars: Int = 0
    private(set) var lastFlushAt: TimeInterval = -1000

    init(intervalSec: TimeInterval = 0.008, maxChunks: Int = 64, maxChars: Int = 65_536) {
        self.intervalSec = intervalSec
        self.maxChunks = max(1, maxChunks)
        self.maxChars = max(1, maxChars)
    }

    var isEmpty: Bool { pending.isEmpty }

    mutating func reset() {
        pending.removeAll(keepingCapacity: true)
        pendingChars = 0
        lastFlushAt = -1000
    }

    mutating func enqueue(_ b64: String, now: TimeInterval) -> [String]? {
        guard !b64.isEmpty else { return nil }
        if pending.isEmpty && (now - lastFlushAt >= intervalSec) {
            lastFlushAt = now
            return [b64]
        }
        pending.append(b64)
        pendingChars += b64.utf8.count
        if pending.count >= maxChunks || pendingChars >= maxChars {
            return flush(now: now)
        }
        return nil
    }

    mutating func flush(now: TimeInterval) -> [String]? {
        guard !pending.isEmpty else { return nil }
        let out = pending
        pending.removeAll(keepingCapacity: true)
        pendingChars = 0
        lastFlushAt = now
        return out
    }

    func nextFlushDelay(now: TimeInterval) -> TimeInterval {
        max(0.001, intervalSec - (now - lastFlushAt))
    }

    static func sanitizeBase64(_ b64: String) -> String {
        b64.utf8.contains(0x27) ? b64.replacingOccurrences(of: "'", with: "") : b64
    }

    static func buildWriteJS(chunks: [String]) -> String? {
        guard !chunks.isEmpty else { return nil }
        if chunks.count == 1 {
            let escaped = sanitizeBase64(chunks[0])
            return "window.__pebbleTerm && window.__pebbleTerm.writeBase64('\(escaped)');"
        }
        var script = "if(window.__pebbleTerm){var t=window.__pebbleTerm;"
        var estimatedBytes = script.utf8.count + 4
        for c in chunks { estimatedBytes += c.utf8.count + 18 }
        script.reserveCapacity(estimatedBytes)
        for c in chunks {
            script.append("t.writeBase64('")
            script.append(sanitizeBase64(c))
            script.append("');")
        }
        script.append("}")
        return script
    }
}

@MainActor @Observable
final class TerminalSurfaceController: NSObject, WKScriptMessageHandler {
    var connected = false
    var exitCode: Int? = nil
    var hasSelection = false
    @ObservationIgnored var onCopyFeedback: ((TerminalCopyOutcome) -> Void)?
    @ObservationIgnored var onPasteFeedback: ((TerminalPasteOutcome) -> Void)?
    @ObservationIgnored private weak var webView: PebbleTerminalWebView?
    @ObservationIgnored private var wsTask: URLSessionWebSocketTask?
    @ObservationIgnored private var wsDelegate: HubWebSocketTaskDelegate?
    @ObservationIgnored private var receiveLoop: Task<Void, Never>?
    @ObservationIgnored private var isWebReady = false
    @ObservationIgnored private var desiredActive = true
    @ObservationIgnored private var pendingChunks: [String] = []
    @ObservationIgnored private var outputBatcher = TerminalOutputBatcher()
    @ObservationIgnored private var outputFlushTask: Task<Void, Never>?
    @ObservationIgnored private var lastCols = 80
    @ObservationIgnored private var lastRows = 24
    @ObservationIgnored private var generation = 0
    @ObservationIgnored private var activeRequest: URLRequest?

    func attach(webView: PebbleTerminalWebView) {
        self.webView = webView
        webView.terminalController = self
        webView.isTerminalActive = desiredActive
    }

    func connect(request: URLRequest) {
        disconnect()
        activeRequest = request
        generation += 1
        let gen = generation
        let ws = hubWebSocketSession.webSocketTask(with: request)
        let del = HubWebSocketTaskDelegate(
            onOpen: { [weak self] in
                Task { @MainActor [weak self] in
                    guard let self, self.generation == gen, self.wsTask === ws else { return }
                    self.connected = true
                    self.sendJSON(["type": "resize", "cols": self.lastCols, "rows": self.lastRows])
                }
            },
            onClose: { [weak self] _, _ in
                Task { @MainActor [weak self] in
                    guard let self, self.generation == gen, self.wsTask === ws else { return }
                    self.connected = false
                }
            }
        )
        ws.delegate = del
        wsTask = ws
        wsDelegate = del
        ws.resume()
        receiveLoop = Task { [weak self] in await self?.runReceive(ws: ws, gen: gen) }
    }

    func reconnect() {
        guard let req = activeRequest else { return }
        exitCode = nil
        connect(request: req)
    }

    func disconnect() {
        generation += 1
        receiveLoop?.cancel()
        receiveLoop = nil
        outputFlushTask?.cancel()
        outputFlushTask = nil
        outputBatcher.reset()
        wsTask?.cancel(with: .goingAway, reason: nil)
        wsTask = nil
        wsDelegate = nil
        connected = false
    }

    func sendInput(_ text: String) {
        guard !text.isEmpty else { return }
        sendJSON(["type": "input", "data": text])
        focus()
    }

    func pasteText(_ text: String) {
        guard !text.isEmpty else { return }
        if let webView, isWebReady {
            webView.callAsyncJavaScript(
                "if (window.__pebbleTerm) { window.__pebbleTerm.paste(text); }",
                arguments: ["text": text],
                in: nil,
                in: .page,
                completionHandler: nil
            )
            focus()
        } else {
            let normalized = text
                .replacingOccurrences(of: "\r\n", with: "\r")
                .replacingOccurrences(of: "\n", with: "\r")
            sendInput(normalized)
        }
    }

    func pasteFromClipboard() {
        let text = readClipboardString()
        guard !text.isEmpty else {
            onPasteFeedback?(.emptyClipboard)
            return
        }
        pasteText(text)
        onPasteFeedback?(.pasted)
    }

    func copySelectionToClipboard(fallbackToVisible: Bool = false) {
        Task { @MainActor [weak self] in
            guard let self else { return }
            let sel = await self.getSelection()
            if !sel.isEmpty {
                copyToClipboard(sel)
                self.onCopyFeedback?(.copiedSelection)
                return
            }
            if fallbackToVisible {
                let visible = await self.getVisibleText()
                if !visible.isEmpty {
                    copyToClipboard(visible)
                    self.onCopyFeedback?(.copiedVisible)
                    return
                }
            }
            self.onCopyFeedback?(.nothingToCopy)
        }
    }

    func selectAll() {
        evalJS("window.__pebbleTerm && window.__pebbleTerm.selectAll();")
    }

    func scrollToBottom() {
        evalJS("window.__pebbleTerm && window.__pebbleTerm.scrollToBottom();")
    }

    func clear() {
        sendJSON(["type": "clear"])
        evalJS("window.__pebbleTerm && window.__pebbleTerm.clear();")
        focus()
    }

    func focus() {
        guard desiredActive else { return }
        #if os(macOS) // nativecheck:allow
        if let webView, let win = webView.window, !webView.isFirstResponderOrAncestor {
            win.makeFirstResponder(webView)
        }
        #endif
        evalJS("window.__pebbleTerm && window.__pebbleTerm.focus();")
    }

    func blur() {
        evalJS("window.__pebbleTerm && window.__pebbleTerm.blur();")
        #if os(iOS) // nativecheck:allow
        webView?.endEditing(true)
        webView?.window?.endEditing(true)
        webView?.resignFirstResponder()
        #elseif os(macOS) // nativecheck:allow
        if let webView, let win = webView.window, webView.isFirstResponderOrAncestor {
            win.makeFirstResponder(nil)
        }
        #endif
    }

    func setActive(_ active: Bool) {
        desiredActive = active
        webView?.isTerminalActive = active
        evalJS("window.__pebbleTerm && window.__pebbleTerm.setActive(\(active ? "true" : "false"));")
        #if os(iOS) // nativecheck:allow
        webView?.isUserInteractionEnabled = active
        if !active {
            webView?.endEditing(true)
            webView?.window?.endEditing(true)
            webView?.resignFirstResponder()
        }
        #elseif os(macOS) // nativecheck:allow
        if !active, let webView, let win = webView.window, webView.isFirstResponderOrAncestor {
            win.makeFirstResponder(nil)
        }
        #endif
    }

    func fit() {
        evalJS("window.__pebbleTerm && window.__pebbleTerm.fit();")
    }

    func getSelection() async -> String {
        guard let webView, isWebReady else { return "" }
        let val = try? await webView.evaluateJavaScript("window.__pebbleTerm ? window.__pebbleTerm.getSelection() : ''")
        return (val as? String) ?? ""
    }

    func getVisibleText() async -> String {
        guard let webView, isWebReady else { return "" }
        let val = try? await webView.evaluateJavaScript("window.__pebbleTerm ? window.__pebbleTerm.getVisibleText() : ''")
        return (val as? String) ?? ""
    }

    nonisolated func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
        guard let body = message.body as? [String: Any], let type = body["type"] as? String else { return }
        let data = body["data"] as? String
        let cols = (body["cols"] as? NSNumber)?.intValue ?? 0
        let rows = (body["rows"] as? NSNumber)?.intValue ?? 0
        let selectionFlag = (body["hasSelection"] as? Bool) ?? false
        Task { @MainActor [weak self] in
            guard let self else { return }
            switch type {
            case "ready":
                self.isWebReady = true
                self.setActive(self.desiredActive)
                if cols > 0 && rows > 0 {
                    self.lastCols = cols
                    self.lastRows = rows
                }
                if !self.pendingChunks.isEmpty {
                    let queued = self.pendingChunks
                    self.pendingChunks.removeAll()
                    self.writeBase64Batch(queued)
                }
                if self.connected {
                    self.sendJSON(["type": "resize", "cols": self.lastCols, "rows": self.lastRows])
                }
                if self.desiredActive && !platformIsTouch {
                    self.focus()
                }
            case "input":
                if let data, !data.isEmpty {
                    self.sendJSON(["type": "input", "data": data])
                }
            case "resize":
                if cols > 0 && rows > 0 {
                    self.lastCols = cols
                    self.lastRows = rows
                    self.sendJSON(["type": "resize", "cols": cols, "rows": rows])
                }
            case "copy":
                if let data, !data.isEmpty {
                    copyToClipboard(data)
                    self.onCopyFeedback?(.copiedSelection)
                }
            case "pasteRequest":
                self.pasteFromClipboard()
            case "clearRequest":
                self.clear()
            case "selection":
                self.hasSelection = selectionFlag
            default:
                break
            }
        }
    }

    static func encodeTerminalJSON(_ obj: [String: Any]) -> String? {
        if let type = obj["type"] as? String {
            if type == "resize", obj.count == 3, let cols = obj["cols"] as? Int, let rows = obj["rows"] as? Int {
                return "{\"type\":\"resize\",\"cols\":\(cols),\"rows\":\(rows)}"
            }
            if type == "input", obj.count == 2, let data = obj["data"] as? String {
                var out = "{\"type\":\"input\",\"data\":\""
                out.reserveCapacity(out.utf8.count + data.utf8.count + 8)
                var needsEscape = false
                for b in data.utf8 {
                    if b == 0x22 || b == 0x5C || b < 0x20 { needsEscape = true; break }
                }
                if !needsEscape {
                    out.append(data)
                } else {
                    for sc in data.unicodeScalars {
                        switch sc.value {
                        case 0x22: out.append("\\\"")
                        case 0x5C: out.append("\\\\")
                        case 0x08: out.append("\\b")
                        case 0x0C: out.append("\\f")
                        case 0x0A: out.append("\\n")
                        case 0x0D: out.append("\\r")
                        case 0x09: out.append("\\t")
                        case 0x00..<0x20:
                            let hex = String(sc.value, radix: 16, uppercase: false)
                            out.append("\\u")
                            if hex.count < 4 { out.append(String(repeating: "0", count: 4 - hex.count)) }
                            out.append(hex)
                        default:
                            out.unicodeScalars.append(sc)
                        }
                    }
                }
                out.append("\"}")
                return out
            }
        }
        guard let data = try? JSONSerialization.data(withJSONObject: obj),
              let text = String(data: data, encoding: .utf8) else { return nil }
        return text
    }

    nonisolated static func parseServerFrame(_ text: String) -> (type: String, data: String?, exitCode: Int?)? {
        let prefix = "{\"type\":\"output\",\"data\":\""
        if text.hasPrefix(prefix), text.hasSuffix("\"}") {
            let start = text.index(text.startIndex, offsetBy: prefix.count)
            let end = text.index(text.endIndex, offsetBy: -2)
            if start <= end {
                let slice = text[start..<end]
                var clean = true
                for b in slice.utf8 {
                    if b == 0x22 || b == 0x5C { clean = false; break }
                }
                if clean {
                    return ("output", String(slice), nil)
                }
            }
        }
        return parseServerFrameData(Data(text.utf8))
    }

    nonisolated static func parseServerFrameData(_ jsonData: Data) -> (type: String, data: String?, exitCode: Int?)? {
        guard let obj = try? JSONSerialization.jsonObject(with: jsonData) as? [String: Any],
              let type = obj["type"] as? String else { return nil }
        let b64 = obj["data"] as? String
        let ec = (obj["exitCode"] as? NSNumber)?.intValue
        return (type, b64, ec)
    }

    private func sendJSON(_ obj: [String: Any]) {
        guard let ws = wsTask,
              let text = Self.encodeTerminalJSON(obj) else { return }
        ws.send(.string(text)) { _ in }
    }

    private nonisolated func runReceive(ws: URLSessionWebSocketTask, gen: Int) async {
        while !Task.isCancelled {
            do {
                let message = try await ws.receive()
                let parsed: (type: String, data: String?, exitCode: Int?)?
                switch message {
                case .string(let s): parsed = Self.parseServerFrame(s)
                case .data(let d): parsed = Self.parseServerFrameData(d)
                @unknown default: continue
                }
                guard let parsed else { continue }
                let type = parsed.type
                let b64 = parsed.data
                let ec = parsed.exitCode
                await MainActor.run { [weak self] in
                    guard let self, self.generation == gen else { return }
                    if type == "output", let b64, !b64.isEmpty {
                        if self.isWebReady { self.enqueueBase64Output(b64, gen: gen) } else { self.pendingChunks.append(b64) }
                    } else if type == "exit" {
                        self.flushPendingOutput()
                        self.exitCode = ec ?? 0
                    }
                }
            } catch {
                await MainActor.run { [weak self] in
                    guard let self, self.generation == gen else { return }
                    self.flushPendingOutput()
                    self.connected = false
                }
                return
            }
        }
    }

    private func enqueueBase64Output(_ b64: String, gen: Int) {
        let now = CFAbsoluteTimeGetCurrent()
        if let immediate = outputBatcher.enqueue(b64, now: now) {
            outputFlushTask?.cancel()
            outputFlushTask = nil
            writeBase64Batch(immediate)
            return
        }
        guard outputFlushTask == nil else { return }
        let delayNs = UInt64(outputBatcher.nextFlushDelay(now: now) * 1_000_000_000)
        outputFlushTask = Task { @MainActor [weak self] in
            try? await Task.sleep(nanoseconds: delayNs)
            guard let self, !Task.isCancelled, self.generation == gen else { return }
            self.outputFlushTask = nil
            self.flushPendingOutput()
        }
    }

    private func flushPendingOutput() {
        outputFlushTask?.cancel()
        outputFlushTask = nil
        if let batch = outputBatcher.flush(now: CFAbsoluteTimeGetCurrent()) {
            writeBase64Batch(batch)
        }
    }

    private func writeBase64Batch(_ chunks: [String]) {
        if let script = TerminalOutputBatcher.buildWriteJS(chunks: chunks) {
            evalJS(script)
        }
    }

    private func evalJS(_ script: String) {
        webView?.evaluateJavaScript(script, completionHandler: nil)
    }
}

final class PebbleTerminalWebView: WKWebView {
    weak var terminalController: TerminalSurfaceController?
    var isTerminalActive = true

    #if os(macOS) // nativecheck:allow
    var isFirstResponderOrAncestor: Bool {
        guard let fr = window?.firstResponder else { return false }
        if fr === self { return true }
        if let view = fr as? NSView { return view.isDescendant(of: self) }
        return false
    }

    @objc func paste(_ sender: Any?) {
        guard isTerminalActive else { return }
        terminalController?.pasteFromClipboard()
    }

    @objc func copy(_ sender: Any?) {
        guard isTerminalActive else { return }
        terminalController?.copySelectionToClipboard(fallbackToVisible: false)
    }

    override func selectAll(_ sender: Any?) {
        guard isTerminalActive else { return }
        terminalController?.selectAll()
    }

    @objc func pebbleClearTerminal(_ sender: Any?) {
        guard isTerminalActive else { return }
        terminalController?.clear()
    }

    override func validateUserInterfaceItem(_ item: any NSValidatedUserInterfaceItem) -> Bool {
        switch item.action {
        case #selector(paste(_:)):
            return isTerminalActive && !readClipboardString().isEmpty
        case #selector(copy(_:)):
            return isTerminalActive && (terminalController?.hasSelection == true)
        case #selector(selectAll(_:)), #selector(pebbleClearTerminal(_:)):
            return isTerminalActive
        default:
            return super.validateUserInterfaceItem(item)
        }
    }

    override func performKeyEquivalent(with event: NSEvent) -> Bool {
        guard isTerminalActive, !isHiddenOrHasHiddenAncestor, event.type == .keyDown, isFirstResponderOrAncestor else {
            return super.performKeyEquivalent(with: event)
        }
        let flags = event.modifierFlags.intersection([.command, .control, .option, .shift])
        let chars = event.charactersIgnoringModifiers?.lowercased() ?? ""
        if (flags == .command || flags == [.control, .shift]) && chars == "v" {
            terminalController?.pasteFromClipboard()
            return true
        }
        if (flags == .command || flags == [.control, .shift]) && chars == "c" {
            terminalController?.copySelectionToClipboard(fallbackToVisible: false)
            return true
        }
        if flags == .command && chars == "a" {
            terminalController?.selectAll()
            return true
        }
        if flags == .command && chars == "k" {
            terminalController?.clear()
            return true
        }
        return super.performKeyEquivalent(with: event)
    }

    override func willOpenMenu(_ menu: NSMenu, with event: NSEvent) {
        menu.removeAllItems()
        let copyItem = NSMenuItem(title: L.t("terminalCopy"), action: #selector(copy(_:)), keyEquivalent: "c")
        copyItem.target = self
        menu.addItem(copyItem)
        let pasteItem = NSMenuItem(title: L.t("terminalPaste"), action: #selector(paste(_:)), keyEquivalent: "v")
        pasteItem.target = self
        menu.addItem(pasteItem)
        menu.addItem(.separator())
        let selectAllItem = NSMenuItem(title: L.t("terminalSelectAll"), action: #selector(selectAll(_:)), keyEquivalent: "a")
        selectAllItem.target = self
        menu.addItem(selectAllItem)
        let clearItem = NSMenuItem(title: L.t("terminalClear"), action: #selector(pebbleClearTerminal(_:)), keyEquivalent: "k")
        clearItem.target = self
        menu.addItem(clearItem)
    }
    #else
    override func paste(_ sender: Any?) {
        guard isTerminalActive else { return }
        terminalController?.pasteFromClipboard()
    }

    override func copy(_ sender: Any?) {
        guard isTerminalActive else { return }
        terminalController?.copySelectionToClipboard(fallbackToVisible: false)
    }

    override func selectAll(_ sender: Any?) {
        guard isTerminalActive else { return }
        terminalController?.selectAll()
    }

    override func canPerformAction(_ action: Selector, withSender sender: Any?) -> Bool {
        if action == #selector(paste(_:)) {
            return isTerminalActive && UIPasteboard.general.hasStrings
        }
        if action == #selector(copy(_:)) {
            return isTerminalActive && (terminalController?.hasSelection == true)
        }
        if action == #selector(selectAll(_:)) {
            return isTerminalActive
        }
        return super.canPerformAction(action, withSender: sender)
    }

    override var keyCommands: [UIKeyCommand]? {
        guard isTerminalActive else { return super.keyCommands }
        var cmds = super.keyCommands ?? []
        let specs: [(String, UIKeyModifierFlags, Selector)] = [
            ("v", .command, #selector(pebbleKeyPaste)),
            ("c", .command, #selector(pebbleKeyCopy)),
            ("a", .command, #selector(pebbleKeySelectAll)),
            ("k", .command, #selector(pebbleKeyClear)),
            ("v", [.control, .shift], #selector(pebbleKeyPaste)),
            ("c", [.control, .shift], #selector(pebbleKeyCopy))
        ]
        for (input, mods, action) in specs {
            let cmd = UIKeyCommand(input: input, modifierFlags: mods, action: action)
            cmd.wantsPriorityOverSystemBehavior = true
            cmds.append(cmd)
        }
        return cmds
    }

    @objc private func pebbleKeyPaste() { terminalController?.pasteFromClipboard() }
    @objc private func pebbleKeyCopy() { terminalController?.copySelectionToClipboard(fallbackToVisible: false) }
    @objc private func pebbleKeySelectAll() { terminalController?.selectAll() }
    @objc private func pebbleKeyClear() { terminalController?.clear() }
    #endif
}

private final class TerminalScriptProxy: NSObject, WKScriptMessageHandler {
    weak var target: TerminalSurfaceController?
    init(target: TerminalSurfaceController) { self.target = target }
    func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
        target?.userContentController(userContentController, didReceive: message)
    }
}

@MainActor private func makeTerminalWebView(controller: TerminalSurfaceController) -> PebbleTerminalWebView {
    let config = WKWebViewConfiguration()
    let ucc = WKUserContentController()
    ucc.add(TerminalScriptProxy(target: controller), name: "pebbleTerm")
    config.userContentController = ucc
    let webView = PebbleTerminalWebView(frame: CGRect(x: 0, y: 0, width: 640, height: 420), configuration: config)
    controller.attach(webView: webView)
    if let url = Bundle.main.url(forResource: "terminal-embed", withExtension: "html"),
       let html = try? String(contentsOf: url, encoding: .utf8) {
        webView.loadHTMLString(html, baseURL: nil)
    }
    return webView
}

#if os(macOS) // nativecheck:allow
struct TerminalSurfaceView: NSViewRepresentable {
    var controller: TerminalSurfaceController
    var isActive: Bool = true
    func makeNSView(context: Context) -> PebbleTerminalWebView {
        let view = makeTerminalWebView(controller: controller)
        view.isTerminalActive = isActive
        return view
    }
    func updateNSView(_ nsView: PebbleTerminalWebView, context: Context) {
        nsView.isTerminalActive = isActive
    }
}
#else
struct TerminalSurfaceView: UIViewRepresentable {
    var controller: TerminalSurfaceController
    var isActive: Bool = true
    func makeUIView(context: Context) -> PebbleTerminalWebView {
        let view = makeTerminalWebView(controller: controller)
        view.isOpaque = false
        view.backgroundColor = .clear
        view.scrollView.isScrollEnabled = false
        view.scrollView.contentInsetAdjustmentBehavior = .never
        view.isTerminalActive = isActive
        view.isUserInteractionEnabled = isActive
        return view
    }
    func updateUIView(_ uiView: PebbleTerminalWebView, context: Context) {
        uiView.isTerminalActive = isActive
        if uiView.isUserInteractionEnabled != isActive { uiView.isUserInteractionEnabled = isActive }
        if !isActive { uiView.endEditing(true) }
    }
}
#endif
