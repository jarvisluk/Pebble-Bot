import Foundation
import Observation
import SwiftUI
import WebKit

@MainActor
@Observable
final class IntranetBrowserController: NSObject, WKNavigationDelegate, WKUIDelegate {
    var canGoBack = false
    var canGoForward = false
    var isLoading = false
    var currentPath = "/"
    var pageTitle = ""

    @ObservationIgnored private weak var webView: WKWebView?
    @ObservationIgnored private var pendingURL: URL?

    func attach(webView: WKWebView) {
        self.webView = webView
        webView.navigationDelegate = self
        webView.uiDelegate = self
        if let url = pendingURL {
            pendingURL = nil
            webView.load(URLRequest(url: url))
        }
    }

    func load(urlString: String) {
        guard let url = URL(string: urlString) else { return }
        guard let webView else {
            pendingURL = url
            return
        }
        if webView.url == url { return }
        webView.load(URLRequest(url: url))
    }

    func forceLoad(urlString: String) {
        guard let url = URL(string: urlString) else { return }
        guard let webView else {
            pendingURL = url
            return
        }
        webView.load(URLRequest(url: url))
    }

    func reload() {
        if let webView {
            if webView.url != nil {
                webView.reload()
            } else if let url = pendingURL {
                webView.load(URLRequest(url: url))
            }
        }
    }

    func goBack() {
        webView?.goBack()
    }

    func goForward() {
        webView?.goForward()
    }

    func blur() {
        webView?.evaluateJavaScript("document.activeElement && document.activeElement.blur && document.activeElement.blur();", completionHandler: nil)
        #if os(iOS) // nativecheck:allow
        webView?.endEditing(true)
        webView?.window?.endEditing(true)
        webView?.resignFirstResponder()
        #endif
    }

    func setActive(_ active: Bool) {
        #if os(iOS) // nativecheck:allow
        webView?.isUserInteractionEnabled = active
        if !active {
            webView?.endEditing(true)
            webView?.window?.endEditing(true)
            webView?.resignFirstResponder()
        }
        #endif
    }

    private func syncState(from webView: WKWebView) {
        canGoBack = webView.canGoBack
        canGoForward = webView.canGoForward
        isLoading = webView.isLoading
        if let t = webView.title?.trimmingCharacters(in: .whitespacesAndNewlines), !t.isEmpty {
            pageTitle = t
        }
        if let url = webView.url, let comps = URLComponents(url: url, resolvingAgainstBaseURL: false) {
            var p = comps.percentEncodedPath.isEmpty ? "/" : comps.percentEncodedPath
            let filteredItems = (comps.queryItems ?? []).filter { $0.name != "__pebble_ticket" }
            if !filteredItems.isEmpty {
                var qComps = URLComponents()
                qComps.queryItems = filteredItems
                if let q = qComps.percentEncodedQuery, !q.isEmpty {
                    p += "?\(q)"
                }
            }
            if let frag = comps.percentEncodedFragment, !frag.isEmpty {
                p += "#\(frag)"
            }
            currentPath = p
        }
    }

    func webView(_ webView: WKWebView, didStartProvisionalNavigation navigation: WKNavigation!) {
        syncState(from: webView)
    }

    func webView(_ webView: WKWebView, didCommit navigation: WKNavigation!) {
        syncState(from: webView)
    }

    func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
        syncState(from: webView)
    }

    func webView(_ webView: WKWebView, didFail navigation: WKNavigation!, withError error: Error) {
        syncState(from: webView)
    }

    func webView(_ webView: WKWebView, didFailProvisionalNavigation navigation: WKNavigation!, withError error: Error) {
        syncState(from: webView)
    }

    func webView(
        _ webView: WKWebView,
        createWebViewWith configuration: WKWebViewConfiguration,
        for navigationAction: WKNavigationAction,
        windowFeatures: WKWindowFeatures
    ) -> WKWebView? {
        if navigationAction.targetFrame == nil || navigationAction.targetFrame?.isMainFrame == false {
            webView.load(navigationAction.request)
        }
        return nil
    }
}

@MainActor
private func makeIntranetWebView(controller: IntranetBrowserController) -> WKWebView {
    let config = WKWebViewConfiguration()
    config.defaultWebpagePreferences.allowsContentJavaScript = true
    #if os(iOS) // nativecheck:allow
    config.allowsInlineMediaPlayback = true
    #endif
    let webView = WKWebView(frame: CGRect(x: 0, y: 0, width: 640, height: 480), configuration: config)
    webView.allowsBackForwardNavigationGestures = true
    controller.attach(webView: webView)
    return webView
}

#if os(macOS) // nativecheck:allow
struct IntranetBrowserSurfaceView: NSViewRepresentable {
    var controller: IntranetBrowserController
    var isActive: Bool = true

    func makeNSView(context: Context) -> WKWebView {
        makeIntranetWebView(controller: controller)
    }

    func updateNSView(_ nsView: WKWebView, context: Context) {}
}
#else
struct IntranetBrowserSurfaceView: UIViewRepresentable {
    var controller: IntranetBrowserController
    var isActive: Bool = true

    func makeUIView(context: Context) -> WKWebView {
        let view = makeIntranetWebView(controller: controller)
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
