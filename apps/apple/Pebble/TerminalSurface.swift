import Foundation
import Observation
import SwiftUI
import WebKit

@MainActor
@Observable
final class TerminalSurfaceController: NSObject, WKScriptMessageHandler {
    var connected = false
    var exitCode: Int? = nil

    @ObservationIgnored private weak var webView: WKWebView?
    @ObservationIgnored private var wsTask: URLSessionWebSocketTask?
    @ObservationIgnored private var wsDelegate: HubWebSocketTaskDelegate?
    @ObservationIgnored private var receiveLoop: Task<Void, Never>?
    @ObservationIgnored private var isWebReady = false
    @ObservationIgnored private var desiredActive = true
    @ObservationIgnored private var pendingChunks: [String] = []
    @ObservationIgnored private var lastCols = 80
    @ObservationIgnored private var lastRows = 24
    @ObservationIgnored private var generation = 0
    @ObservationIgnored private var activeRequest: URLRequest?

    func attach(webView: WKWebView) {
        self.webView = webView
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

        receiveLoop = Task { [weak self] in
            await self?.runReceive(ws: ws, gen: gen)
        }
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

    func clear() {
        sendJSON(["type": "clear"])
        evalJS("window.__pebbleTerm && window.__pebbleTerm.clear();")
        focus()
    }

    func focus() {
        evalJS("window.__pebbleTerm && window.__pebbleTerm.focus();")
    }

    func blur() {
        evalJS("window.__pebbleTerm && window.__pebbleTerm.blur();")
        #if os(iOS) // nativecheck:allow
        webView?.endEditing(true)
        webView?.window?.endEditing(true)
        webView?.resignFirstResponder()
        #endif
    }

    func setActive(_ active: Bool) {
        desiredActive = active
        evalJS("window.__pebbleTerm && window.__pebbleTerm.setActive(\(active ? "true" : "false"));")
        #if os(iOS) // nativecheck:allow
        webView?.isUserInteractionEnabled = active
        if !active {
            webView?.endEditing(true)
            webView?.window?.endEditing(true)
            webView?.resignFirstResponder()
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

    nonisolated func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
        guard let body = message.body as? [String: Any],
              let type = body["type"] as? String else { return }
        let data = body["data"] as? String
        let cols = (body["cols"] as? NSNumber)?.intValue ?? 0
        let rows = (body["rows"] as? NSNumber)?.intValue ?? 0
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
                    for b64 in queued {
                        self.writeBase64(b64)
                    }
                }
                if self.connected {
                    self.sendJSON(["type": "resize", "cols": self.lastCols, "rows": self.lastRows])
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
            default:
                break
            }
        }
    }

    private func sendJSON(_ obj: [String: Any]) {
        guard let ws = wsTask,
              let data = try? JSONSerialization.data(withJSONObject: obj),
              let text = String(data: data, encoding: .utf8) else { return }
        ws.send(.string(text)) { _ in }
    }

    private nonisolated func runReceive(ws: URLSessionWebSocketTask, gen: Int) async {
        while !Task.isCancelled {
            do {
                let message = try await ws.receive()
                let rawText: String
                switch message {
                case .string(let s): rawText = s
                case .data(let d): rawText = String(data: d, encoding: .utf8) ?? ""
                @unknown default: continue
                }
                guard let obj = try? JSONSerialization.jsonObject(with: Data(rawText.utf8)) as? [String: Any],
                      let type = obj["type"] as? String else { continue }
                let b64 = obj["data"] as? String
                let ec = (obj["exitCode"] as? NSNumber)?.intValue
                await MainActor.run { [weak self] in
                    guard let self, self.generation == gen else { return }
                    if type == "output", let b64, !b64.isEmpty {
                        if self.isWebReady {
                            self.writeBase64(b64)
                        } else {
                            self.pendingChunks.append(b64)
                        }
                    } else if type == "exit" {
                        self.exitCode = ec ?? 0
                    }
                }
            } catch {
                await MainActor.run { [weak self] in
                    guard let self, self.generation == gen else { return }
                    self.connected = false
                }
                return
            }
        }
    }

    private func writeBase64(_ b64: String) {
        let escaped = b64.replacingOccurrences(of: "'", with: "")
        evalJS("window.__pebbleTerm && window.__pebbleTerm.writeBase64('\(escaped)');")
    }

    private func evalJS(_ script: String) {
        webView?.evaluateJavaScript(script, completionHandler: nil)
    }
}

private final class TerminalScriptProxy: NSObject, WKScriptMessageHandler {
    weak var target: TerminalSurfaceController?
    init(target: TerminalSurfaceController) { self.target = target }
    func userContentController(_ userContentController: WKUserContentController, didReceive message: WKScriptMessage) {
        target?.userContentController(userContentController, didReceive: message)
    }
}

@MainActor
private func makeTerminalWebView(controller: TerminalSurfaceController) -> WKWebView {
    let config = WKWebViewConfiguration()
    let ucc = WKUserContentController()
    ucc.add(TerminalScriptProxy(target: controller), name: "pebbleTerm")
    config.userContentController = ucc
    let webView = WKWebView(frame: CGRect(x: 0, y: 0, width: 640, height: 420), configuration: config)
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

    func makeNSView(context: Context) -> WKWebView {
        makeTerminalWebView(controller: controller)
    }

    func updateNSView(_ nsView: WKWebView, context: Context) {}
}
#else
struct TerminalSurfaceView: UIViewRepresentable {
    var controller: TerminalSurfaceController
    var isActive: Bool = true

    func makeUIView(context: Context) -> WKWebView {
        let view = makeTerminalWebView(controller: controller)
        view.isOpaque = false
        view.backgroundColor = .clear
        view.scrollView.isScrollEnabled = false
        view.scrollView.contentInsetAdjustmentBehavior = .never
        view.isUserInteractionEnabled = isActive
        return view
    }

    func updateUIView(_ uiView: WKWebView, context: Context) {
        if uiView.isUserInteractionEnabled != isActive {
            uiView.isUserInteractionEnabled = isActive
        }
        if !isActive {
            uiView.endEditing(true)
        }
    }
}
#endif
