import Testing
import Foundation
@testable import AcornKit
import AcornFixtures

@Suite("Files in chat and pages")
@MainActor
struct PagesTests {
    func decode<T: Decodable>(_ t: T.Type, _ json: String) throws -> T { try AcornJSON.decoder.decode(T.self, from: Data(json.utf8)) }

    @Test func filesItemDecodes() throws {
        let it = try decode(Item.self, #"{"id":"i1","threadId":"t1","seq":4,"kind":"files","author":{"type":"bot","id":"b1","name":"Ada"},"createdAt":"2026-12-18T10:00:00Z","status":"done","text":"Numbers","data":{"files":[{"id":"u1","name":"chart.png","mimeType":"image/png","size":2048,"url":"/api/uploads/u1","source":{"root":"bot:b1","path":"/out/chart.png"}},{"id":"u2","name":"report.pdf","mimeType":"application/pdf","size":10,"url":"/api/uploads/u2","source":{"root":"shared","path":"/report.pdf"}},{"id":"u3","name":"plot.svg","mimeType":"image/svg+xml","size":1,"url":"/api/uploads/u3"}]}}"#)
        guard case .files(let d) = it.payload else { Issue.record("payload \(it.payload)"); return }
        #expect(d.files.count == 3)
        #expect(d.files[0].isImage && !d.files[1].isImage && !d.files[2].isImage)
        #expect(d.files[0].source?.fileRoot == .bot("b1") && d.files[0].source?.folder == "/out")
        #expect(d.files[1].source?.fileRoot == .shared && d.files[1].source?.folder == "/")
        #expect(d.files[2].source == nil)
        #expect(d.files[1].attachment.url == "/api/uploads/u2")
        #expect(AcornStore.isNews(it))
        #expect(AcornStore.preview(for: it) == "Numbers")
        var bare = it
        bare.text = nil
        #expect(AcornStore.preview(for: bare) == "Sent chart.png +2")
    }

    @Test func aMessageWithoutWordsHasAPreview() throws {
        func preview(_ kind: String, _ data: String) throws -> String? {
            AcornStore.preview(for: try decode(Item.self, #"{"id":"i","threadId":"t","seq":1,"kind":"\#(kind)","author":{"type":"user"},"createdAt":"2026-12-18T10:00:00Z","status":"done","text":"","data":\#(data)}"#))
        }
        let photo = #"{"id":"u1","name":"photo.jpg","mimeType":"image/jpeg","size":1,"url":"/api/uploads/u1"}"#
        #expect(try preview("user_message", #"{"attachments":[\#(photo)]}"#) == "You: photo.jpg")
        #expect(try preview("user_message", #"{"attachments":[\#(photo),\#(photo)]}"#) == "You: photo.jpg +1")
        #expect(try preview("user_message", #"{"quotes":[{"itemId":"a"},{"itemId":"b","comment":"Shorter"}]}"#) == "You: Shorter")
        #expect(try preview("user_message", "{}") == nil)
        #expect(try preview("approval", "{}") == nil)
    }

    @Test func pageCardDecodes() throws {
        let it = try decode(Item.self, #"{"id":"i2","threadId":"t1","seq":5,"kind":"page","author":{"type":"bot","id":"b1"},"createdAt":"2026-12-18T10:00:00Z","status":"done","text":"Open deals","data":{"pageId":"p1","name":"deals","title":"Open deals","format":"html","version":3,"action":"updated","excerpt":"ACME · 10"}}"#)
        guard case .page(let d) = it.payload else { Issue.record("payload \(it.payload)"); return }
        #expect(d.pageId == "p1" && d.format == .html && d.version == 3 && d.action == "updated")
        #expect(!AcornStore.isNews(it))
    }

    @Test func pageEventsKeepTheListCurrent() throws {
        let store = AcornStore(account: Fixtures.account, transport: FixtureTransport(fresh: true))
        let up1 = try decode(EventEnvelope.self, #"{"type":"page.updated","seq":1,"data":{"id":"p1","botId":"b1","name":"deals","title":"Deals","format":"markdown","version":1,"excerpt":"x","size":3,"createdAt":"2026-12-18T10:00:00Z","updatedAt":"2026-12-18T10:00:00Z","updatedBy":"bot"}}"#)
        let up2 = try decode(EventEnvelope.self, #"{"type":"page.updated","seq":2,"data":{"id":"p2","botId":"b1","name":"menu","title":"Menu","format":"html","version":1,"createdAt":"2026-12-18T11:00:00Z","updatedAt":"2026-12-18T11:00:00Z"}}"#)
        let old = try decode(EventEnvelope.self, #"{"type":"page.updated","seq":3,"data":{"id":"p2","botId":"b1","name":"menu","title":"Old","version":0,"createdAt":"2026-12-18T09:00:00Z","updatedAt":"2026-12-18T09:00:00Z"}}"#)
        store.apply(up1.event)
        store.apply(up2.event)
        store.apply(old.event)
        #expect(store.pages.map(\.id) == ["p2", "p1"])
        #expect(store.page("p2")?.title == "Menu" && store.page("p2")?.format == .html)
        let del = try decode(EventEnvelope.self, #"{"type":"page.deleted","seq":4,"data":{"id":"p1","botId":"b1","name":"deals"}}"#)
        store.apply(del.event)
        #expect(store.pages.map(\.id) == ["p2"] && store.deletedPages.contains("p1"))
    }

    @Test func pageLinks() {
        #expect(DeepLink(url: URL(string: "acorn://page/p1")!) == .page("p1"))
        #expect(DeepLink.page("p1").url.absoluteString == "acorn://page/p1")
    }

    @Test func policyGoesFirstInTheHead() {
        let wrapped = PageSandbox.wrap("<!DOCTYPE html><html lang=\"en\"><head><title>T</title><script>x()</script></head><body>B</body></html>")
        let meta = wrapped.range(of: "Content-Security-Policy")!
        #expect(wrapped.hasPrefix("<!DOCTYPE html><html lang=\"en\"><head><meta"))
        #expect(meta.lowerBound < wrapped.range(of: "<script>")!.lowerBound)
        let noHead = PageSandbox.wrap("<html><body><header>H</header></body></html>")
        #expect(noHead.hasPrefix("<html><head><meta http-equiv=\"Content-Security-Policy\""))
        #expect(noHead.contains("<header>H</header>"))
        let phone = PageSandbox.wrap(PageSandbox.withHead("<head><style>table{max-width:none}</style></head>", PageSandbox.narrowStyle))
        #expect(phone.hasPrefix("<head>" + PageSandbox.meta + PageSandbox.narrowStyle + "<style>table{max-width:none}"))
        let bare = PageSandbox.wrap("<p>Hi</p>")
        #expect(bare.hasPrefix("<head><meta http-equiv=\"Content-Security-Policy\"") && bare.hasSuffix("</head><p>Hi</p>"))
        let upper = PageSandbox.wrap("<HTML><HEAD id=x>\n</HEAD></HTML>")
        #expect(upper.hasPrefix("<HTML><HEAD id=x><meta"))
    }

    @Test func policyAllowsNoNetwork() {
        let csp = PageSandbox.csp
        #expect(csp.hasPrefix("default-src 'none'"))
        for part in ["connect-src 'none'", "frame-src 'none'", "form-action 'none'", "base-uri 'none'", "img-src data: blob:", "script-src 'unsafe-inline'"] {
            #expect(csp.contains(part), "\(part)")
        }
        #expect(!csp.contains("http") && !csp.contains("*"))
        let rules = try? JSONSerialization.jsonObject(with: Data(PageSandbox.blockRules.utf8)) as? [[String: Any]]
        let filters = rules?.compactMap { ($0["trigger"] as? [String: Any])?["url-filter"] as? String } ?? []
        #expect(filters.count == 4 && rules?.allSatisfy { ($0["action"] as? [String: Any])?["type"] as? String == "block" } == true)
        let re = try? NSRegularExpression(pattern: filters.map { "(\($0))" }.joined(separator: "|"))
        for url in ["https://example.com/x.js", "http://10.0.0.1/", "wss://x/y", "file:///etc/passwd", "ftp://x"] {
            #expect(re?.firstMatch(in: url, range: NSRange(url.startIndex..., in: url)) != nil, "\(url)")
        }
        for url in ["data:image/png;base64,AA", "about:blank", "blob:null/1"] {
            #expect(re?.firstMatch(in: url, range: NSRange(url.startIndex..., in: url)) == nil, "\(url)")
        }
    }

    @Test func linksInPages() {
        #expect(PageSandbox.decide(URL(string: "about:blank")) == .allow)
        #expect(PageSandbox.decide(URL(string: "about:blank#totals")) == .allow)
        #expect(PageSandbox.decide(URL(string: "https://example.com/a")) == .openOutside(URL(string: "https://example.com/a")!))
        #expect(PageSandbox.decide(URL(string: "mailto:a@b.c")) == .openOutside(URL(string: "mailto:a@b.c")!))
        #expect(PageSandbox.decide(URL(string: "acorn://action?text=Refresh%20the%20numbers")) == .send("Refresh the numbers"))
        #expect(PageSandbox.decide(URL(string: "acorn://action?text=%20")) == .block)
        #expect(PageSandbox.decide(URL(string: "acorn://bot/x")) == .block)
        #expect(PageSandbox.decide(URL(string: "file:///etc/passwd")) == .block)
        #expect(PageSandbox.decide(URL(string: "javascript:alert(1)")) == .block)
        #expect(PageSandbox.decide(URL(string: "about:config")) == .block)
        #expect(PageSandbox.decide(nil) == .block)
        let long = String(repeating: "a", count: 3000)
        if case .send(let t) = PageSandbox.decide(URL(string: "acorn://action?text=" + long)) { #expect(t.count == 2000) } else { Issue.record("long text") }
    }
}
