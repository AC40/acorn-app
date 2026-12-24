import AcornFixtures
import AcornKit
import Foundation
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
        #expect(await PageWebView.blockRules() != nil)
    }

    @Test func aHostilePageGetsNowhere() async throws {
        let server = Server()
        let store = AcornStore(account: Fixtures.account, transport: server)
        let context = PageDataContext(pageId: "p1", store: store)
        await context.data.start()
        let view = PageWebView(html: "<!doctype html><button id=b onclick=\"acorn.action('idea').then(r=>window.pressed=r.state,e=>window.pressed='no: '+e.message)\">x</button>",
                               handle: PageWebHandle(), bridge: context.bridge) { _ in }
        #if os(macOS)
        _ = NSApplication.shared
        #endif
        let coordinator = PageWebView.Coordinator(onLink: { _ in })
        let web = view.makeWebView(coordinator)
        defer { withExtendedLifetime(coordinator) {} }
        for _ in 0..<100 where (try? await web.evaluateJavaScript("typeof acorn + document.querySelectorAll('button').length")) as? String != "object1" {
            try await Task.sleep(for: .milliseconds(50))
        }
        func js(_ code: String) async -> String {
            let wrapped = "try { return String(await (async () => { \(code) })()) } catch (e) { return 'ERR ' + (e && e.message || e) }"
            do { return try await web.callAsyncJavaScript(wrapped, arguments: [:], in: nil, contentWorld: .page) as? String ?? "nil" } catch { return "failed: \(error)" }
        }
        #expect(await js("return typeof acorn + ' ' + location.href + ' ' + document.body?.innerHTML.length") == "object about:blank 129")
        // What it may do.
        #expect(await js("return JSON.stringify(await acorn.data.rows('ideas'))").contains(#""Votes":3"#))
        #expect(await js("return (await acorn.data.update('ideas','row00001',{Votes:4},1)).Votes") == "4")
        #expect(await js("window.heard=''; acorn.data.onChange(n => window.heard = n); await acorn.data.rows(); return 1") == "1")
        context.bridge.changed("ideas")
        try await Task.sleep(for: .milliseconds(200))
        #expect(await js("return window.heard") == "ideas")
        // Another page, the network, storage, the app's own handlers.
        for code in ["acorn.data.rows('secret')", "acorn.data.rows('../../p2/data/x')", "window.webkit.messageHandlers.acorn.postMessage({op:'rows',page:'p2'})",
                     "window.webkit.messageHandlers.acorn.postMessage({op:'rows',table:'ideas',pageId:'p2'})", "window.webkit.messageHandlers.acorn.postMessage('x')",
                     "fetch('https://example.com')", "fetch('http://127.0.0.1:7777/api/bots')", "fetch('file:///etc/passwd')"] {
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
