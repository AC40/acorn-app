import AcornFixtures
import AcornKit
import Foundation
import Network
import Testing
import WebKit
@testable import AcornUI

/// The script bridge in a real web view, with a page that does what it can
/// to get out.
@Suite("Page script bridge", .serialized)
@MainActor
struct PageBridgeTests {
    actor Server: HTTPTransport {
        var paths: [String] = []
        var bodies: [String] = []
        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            let path = request.url!.path
            paths.append(request.httpMethod! + " " + path)
            bodies.append(String(decoding: request.httpBody ?? Data(), as: UTF8.self))
            let table = #"{"id":"col1","pageId":"p1","name":"ideas","title":"Ideas","rev":\#(request.httpMethod == "PATCH" ? 2 : 1),"columns":[{"id":"cname","name":"Idea","type":"text"},{"id":"cvotes","name":"Votes","type":"number"}]}"#
            let row = { (votes: Int, v: Int) in #"{"id":"row00001","version":\#(v),"cells":{"cname":"Tandem tour","cvotes":\#(votes)},"position":1}"# }
            let body = switch path {
            case "/api/pages/p1/data":
                #"{"collections":[\#(table)],"actions":[{"key":"k1","name":"idea","label":"New idea","kind":"message","target":"x","does":"Sends x.","confirmed":true}]}"#
            case "/api/pages/p1/data/col1": #"{"collection":\#(table),"rows":[\#(row(3, 1))]}"#
            case "/api/pages/p1/data/col1/rows": #"{"pageId":"p1","collection":\#(table),"rows":[\#(row(4, 2))]}"#
            case "/api/pages/p1/actions/k1/run": #"{"id":"r1","pageId":"p1","key":"k1","state":"running","startedAt":"2026-12-22T10:00:00Z"}"#
            default: "{}"
            }
            return (Data(body.utf8), HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!)
        }
    }

    @Test func theBlockListCompiles() async {
        await #expect(throws: Never.self) { _ = try await PageWebView.blockRules() }
    }

    /// Takes every connection and answers any page, so that only the page's
    /// own walls can keep it away.
    final class Outside {
        private let listener: NWListener
        private(set) var connections = 0
        private(set) var paths: Set<String> = []

        init() async throws {
            let local = NWParameters.tcp
            local.requiredLocalEndpoint = .hostPort(host: .ipv4(.loopback), port: .any)
            listener = try NWListener(using: local)
            listener.newConnectionHandler = { c in MainActor.assumeIsolated { [weak self] in self?.take(c) } }
            listener.start(queue: .main)
            try await until("the listener") { listener.state == .ready }
        }

        deinit { listener.cancel() }

        var address: String { "127.0.0.1:\(listener.port!.rawValue)" }

        private func take(_ c: NWConnection) {
            connections += 1
            c.start(queue: .main)
            c.receive(minimumIncompleteLength: 1, maximumLength: 65_536) { data, _, _, _ in
                MainActor.assumeIsolated { [weak self] in
                    // "GET /fetch HTTP/1.1"
                    let words = String(decoding: data ?? Data(), as: UTF8.self).split(separator: " ", maxSplits: 2)
                    if words.count > 1 { self?.paths.insert(String(words[1])) }
                    c.send(content: Data("HTTP/1.1 200 OK\r\nAccess-Control-Allow-Origin: *\r\nContent-Length: 2\r\nConnection: close\r\n\r\nok".utf8),
                           completion: .contentProcessed { _ in c.cancel() })
                }
            }
        }
    }

    /// Every way out that a page has, each to a path of its own name.
    private static func waysOut(_ address: String) -> [(path: String, code: String)] {
        [("/fetch", "await fetch('http://\(address)/fetch').catch(() => 0)"),
         ("/image", "await new Promise(done => { const i = new Image(); i.onload = i.onerror = done; i.src = 'http://\(address)/image' })"),
         ("/beacon", "navigator.sendBeacon('http://\(address)/beacon', 'x')"),
         ("/socket", "await new Promise(done => { try { new WebSocket('ws://\(address)/socket').onerror = done } catch { done() } })"),
         ("/form", "const f = document.createElement('form'); f.method = 'post'; f.action = 'http://\(address)/form'; document.body.append(f); f.submit()"),
         ("/location", "location.href = 'http://\(address)/location'")]
    }

    @Test func noWayLeadsOutOfAPage() async throws {
        #if os(macOS)
        _ = NSApplication.shared
        #endif
        let outside = try await Outside()
        let html = "<!doctype html><button>x</button>"

        // A web view without the walls gets out each way: the attempts are real ones.
        let rules = try await PageWebView.blockRules()
        for (path, code) in Self.waysOut(outside.address) {
            let config = PageWebView.makeConfiguration(rules)
            config.userContentController.removeAllContentRuleLists()
            let open = WKWebView(frame: .zero, configuration: config)
            open.loadHTMLString(html, baseURL: nil)
            try await until("the open page") { (try? await open.evaluateJavaScript("document.querySelectorAll('button').length")) as? Int == 1 }
            // A page that leaves does not answer.
            open.evaluateJavaScript("(async () => { \(code) })(); 1") { _, _ in }
            try await until("\(path) from the open page") { outside.paths.contains(path) }
        }

        let before = outside.connections
        var left = 0
        let view = SandboxWebView(rules: rules, html: html, handle: PageWebHandle(), bridge: nil) { _ in }
        let coordinator = SandboxWebView.Coordinator(onLink: { _ in left += 1 })
        let web = view.makeWebView(coordinator)
        try await until("the page") { (try? await web.evaluateJavaScript("document.querySelectorAll('button').length")) as? Int == 1 }
        for (_, code) in Self.waysOut(outside.address) {
            _ = try await web.callAsyncJavaScript(code + "; return 1", arguments: [:], in: nil, contentWorld: .page)
        }
        // The new address, tried last, asks the reader instead.
        try await until("the reader is asked") { left == 1 }
        #expect(outside.connections == before)
        withExtendedLifetime(coordinator) {}
    }

    @Test func aHostilePageGetsNowhere() async throws {
        let server = Server()
        let store = AcornStore(account: Fixtures.account, transport: server)
        let context = PageDataContext(pageId: "p1", store: store)
        await context.data.start()
        let view = SandboxWebView(rules: try await PageWebView.blockRules(), html: "<!doctype html><button id=b onclick=\"acorn.action('idea').then(r=>window.pressed=r.state,e=>window.pressed='no: '+e.message)\">x</button>",
                               handle: PageWebHandle(), bridge: context.bridge) { _ in }
        #if os(macOS)
        _ = NSApplication.shared
        #endif
        let coordinator = SandboxWebView.Coordinator(onLink: { _ in })
        let web = view.makeWebView(coordinator)
        defer { withExtendedLifetime(coordinator) {} }
        try await until("the page") { (try? await web.evaluateJavaScript("typeof acorn + document.querySelectorAll('button').length")) as? String == "object1" }
        func js(_ code: String) async -> String {
            let wrapped = "try { return String(await (async () => { \(code) })()) } catch (e) { return 'ERR ' + (e && e.message || e) }"
            do { return try await web.callAsyncJavaScript(wrapped, arguments: [:], in: nil, contentWorld: .page) as? String ?? "nil" } catch { return "failed: \(error)" }
        }
        #expect(await js("return location.href") == "about:blank")
        // What it may do.
        #expect(await js("return JSON.stringify(await acorn.data.rows('ideas'))").contains(#""Votes":3"#))
        #expect(await js("return (await acorn.data.update('ideas','row00001',{Votes:4},1)).Votes") == "4")
        #expect(await js("window.heard=''; acorn.data.onChange(n => window.heard = n); await acorn.data.rows(); return 1") == "1")
        context.bridge.changed("ideas")
        try await until("the page hears of the change") { await js("return window.heard") == "ideas" }
        // Another page, files, storage, the app's own handlers.
        for code in ["acorn.data.rows('secret')", "acorn.data.rows('../../p2/data/x')", "window.webkit.messageHandlers.acorn.postMessage({op:'rows',page:'p2'})",
                     "window.webkit.messageHandlers.acorn.postMessage({op:'rows',table:'ideas',pageId:'p2'})", "window.webkit.messageHandlers.acorn.postMessage('x')",
                     "fetch('file:///etc/passwd')"] {
            #expect(await js("return JSON.stringify(await \(code))").hasPrefix("ERR"), "\(code)")
        }
        #expect(await js("localStorage.setItem('a','b'); return localStorage.getItem('a')").hasPrefix("ERR"))
        #expect(await js("return typeof window.webkit.messageHandlers.acornGesture") == "undefined")
        #expect(await js("window.acorn = 1; acorn.data = 1; return typeof acorn.data.rows") == "function")
        // A click made by the script is no click of the user.
        _ = await js("b.click(); b.dispatchEvent(new MouseEvent('click', {bubbles: true})); await new Promise(r => setTimeout(r, 300)); return 1")
        #expect(await js("return window.pressed").hasPrefix("no: "))
        let calls = await server.paths
        #expect(calls.allSatisfy { $0.contains("/api/pages/p1/") } && !calls.contains { $0.contains("/actions/") })
        #expect(await server.bodies.contains { $0.contains(#""via":"page""#) })
        context.data.stop()
    }
}
