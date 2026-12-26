import AcornBlob
import SwiftUI
import WebKit

/// Lets the page view reach its web view (for PDF export).
@MainActor
final class PageWebHandle {
    weak var webView: WKWebView?

    func pdf() async throws -> Data {
        guard let webView else { throw AcornError(code: "no_page", message: String(localized: "The page is not shown yet.")) }
        return try await webView.pdf(configuration: WKPDFConfiguration())
    }
}

/// An HTML page in a sandbox (see `PageSandbox`): scripts run inside it;
/// it has no network and no cookies or storage that outlive the view. Its one
/// way to the app is `PageBridgeHost`, for the page's own data. Links come back to the page view, which asks first.
struct PageWebView: View {
    var html: String
    var handle: PageWebHandle
    var bridge: PageBridgeHost?
    var onLink: (PageSandbox.Decision) -> Void
    @State private var rules = PageWebView.compiled
    @State private var error: AcornError?

    var body: some View {
        if let rules {
            SandboxWebView(rules: rules, html: html, handle: handle, bridge: bridge, onLink: onLink)
        } else if let error {
            ErrorMessageView(error, retry: { Task { await prepare() } }).padding(24)
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .top)
        } else {
            Color.clear.task { await prepare() }
        }
    }

    private func prepare() async {
        do { rules = try await Self.blockRules() } catch {
            self.error = AcornError(code: "no_sandbox", message: String(localized: "This page cannot be shown safely."), hint: AcornError.from(error).message)
        }
    }

    private static var compiled: WKContentRuleList?

    /// The compiled list that blocks every network and file load. Without it no HTML of a bot is shown.
    static func blockRules() async throws -> WKContentRuleList {
        if let compiled { return compiled }
        guard let list = try await WKContentRuleListStore.default().compileContentRuleList(forIdentifier: "acorn-page-sandbox",
                                                                                          encodedContentRuleList: PageSandbox.blockRules) else {
            throw AcornError(code: "no_sandbox", message: String(localized: "The list that blocks the network is missing."))
        }
        compiled = list
        return list
    }

    static func makeConfiguration(_ rules: WKContentRuleList) -> WKWebViewConfiguration {
        let config = WKWebViewConfiguration()
        config.websiteDataStore = .nonPersistent()
        config.defaultWebpagePreferences.allowsContentJavaScript = true
        config.preferences.javaScriptCanOpenWindowsAutomatically = false
        config.userContentController = WKUserContentController()
        config.userContentController.add(rules)
        #if os(iOS)
        config.allowsInlineMediaPlayback = true
        config.dataDetectorTypes = []
        #endif
        return config
    }
}

/// The web view of an HTML page. It exists only with the network blocked.
struct SandboxWebView {
    var rules: WKContentRuleList
    var html: String
    var handle: PageWebHandle
    var bridge: PageBridgeHost?
    var onLink: (PageSandbox.Decision) -> Void

    func makeWebView(_ coordinator: Coordinator) -> WKWebView {
        let config = PageWebView.makeConfiguration(rules)
        bridge?.install(in: config.userContentController)
        let web = WKWebView(frame: .zero, configuration: config)
        bridge?.web = web
        web.navigationDelegate = coordinator
        web.uiDelegate = coordinator
        // A page draws its own background, white unless it says otherwise,
        // as in a browser: its text colours assume one.
        #if os(macOS)
        web.allowsMagnification = true
        web.pageZoom = TextScale.current
        #endif
        handle.webView = web
        coordinator.web = web
        coordinator.show(html)
        return web
    }

    final class Coordinator: NSObject, WKNavigationDelegate, WKUIDelegate {
        var onLink: (PageSandbox.Decision) -> Void
        weak var web: WKWebView?
        private var shown: String?
        private var pendingScroll: Double?

        init(onLink: @escaping (PageSandbox.Decision) -> Void) { self.onLink = onLink }

        /// Shows html; a new version keeps the reader's place.
        func show(_ html: String) {
            guard html != shown, let web else { return }
            let first = shown == nil
            shown = html
            Task {
                if !first, let y = try? await web.evaluateJavaScript("window.scrollY") as? Double { pendingScroll = y }
                #if os(iOS)
                let html = PageSandbox.withHead(html, PageSandbox.narrowStyle)
                #endif
                web.loadHTMLString(PageSandbox.wrap(html), baseURL: nil)
            }
        }

        func webView(_ webView: WKWebView, decidePolicyFor action: WKNavigationAction) async -> WKNavigationActionPolicy {
            let decision = PageSandbox.decide(action.request.url)
            // The page itself and anchors in it load; everything else is the
            // reader's choice (asked by the page view) or blocked.
            if decision == .allow { return .allow }
            if action.navigationType == .linkActivated || action.targetFrame?.isMainFrame == true {
                onLink(decision)
            }
            return .cancel
        }

        func webView(_ webView: WKWebView, didFinish navigation: WKNavigation!) {
            #if os(iOS)
            webView.evaluateJavaScript(PageSandbox.narrowTables)
            #endif
            if let y = pendingScroll {
                pendingScroll = nil
                webView.evaluateJavaScript("window.scrollTo(0, \(y))")
            }
        }

        /// window.open and target=_blank: treated like a link, never a new view.
        func webView(_ webView: WKWebView, createWebViewWith configuration: WKWebViewConfiguration, for action: WKNavigationAction,
                     windowFeatures: WKWindowFeatures) -> WKWebView? {
            let decision = PageSandbox.decide(action.request.url)
            if decision != .allow && decision != .block { onLink(decision) }
            return nil
        }
    }
}

#if os(macOS)
extension SandboxWebView: NSViewRepresentable {
    func makeCoordinator() -> Coordinator { Coordinator(onLink: onLink) }
    func makeNSView(context: Context) -> WKWebView { makeWebView(context.coordinator) }
    func updateNSView(_ web: WKWebView, context: Context) {
        context.coordinator.onLink = onLink
        context.coordinator.show(html)
    }
}
#else
extension SandboxWebView: UIViewRepresentable {
    func makeCoordinator() -> Coordinator { Coordinator(onLink: onLink) }
    func makeUIView(context: Context) -> WKWebView { makeWebView(context.coordinator) }
    func updateUIView(_ web: WKWebView, context: Context) {
        context.coordinator.onLink = onLink
        context.coordinator.show(html)
    }
}
#endif
