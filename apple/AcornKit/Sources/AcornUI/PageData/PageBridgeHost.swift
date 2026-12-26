import AcornKit
import WebKit

/// The one way from the scripts of an HTML page to the app (`PageBridge`).
final class PageBridgeHost: NSObject, WKScriptMessageHandlerWithReply, WKScriptMessageHandler {
    var session: PageBridgeSession?
    weak var web: WKWebView?

    /// Scripts of the page cannot see or change anything in this world.
    private static let world = WKContentWorld.world(name: "acorn-gesture")

    func install(in controller: WKUserContentController) {
        controller.addScriptMessageHandler(self, contentWorld: .page, name: PageBridge.handler)
        controller.add(self, contentWorld: Self.world, name: PageBridge.gestureHandler)
        controller.addUserScript(WKUserScript(source: PageBridge.script, injectionTime: .atDocumentStart, forMainFrameOnly: true, in: .page))
        controller.addUserScript(WKUserScript(source: PageBridge.gestureScript, injectionTime: .atDocumentStart, forMainFrameOnly: true, in: Self.world))
    }

    /// Tells the page that a table changed.
    func changed(_ table: String) {
        guard let web else { return }
        Task { _ = try? await web.callAsyncJavaScript("window.__acornChanged && window.__acornChanged(name)", arguments: ["name": table], in: nil, contentWorld: .page) }
    }

    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) async -> (Any?, String?) {
        guard message.name == PageBridge.handler, message.frameInfo.isMainFrame, let session else { return (nil, String(localized: "Not available.")) }
        do {
            let data = Data(try await session.handle(message.body).compactJSON.utf8)
            return (try? JSONSerialization.jsonObject(with: data, options: .fragmentsAllowed), nil)
        } catch { return (nil, error.message) }
    }

    func userContentController(_ controller: WKUserContentController, didReceive message: WKScriptMessage) {
        guard message.name == PageBridge.gestureHandler, message.world == Self.world else { return }
        session?.gesture()
    }
}
