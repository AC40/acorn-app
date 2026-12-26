import Testing
import Foundation
@testable import AcornKit
@testable import AcornUI

@Suite("Event triggers")
@MainActor
struct EventTriggerTests {
    @Test func configKeepsWhatItWas() throws {
        let json = #"{"source":"github","accountId":"a1","events":["issue.opened"],"filters":[{"field":"label","op":"is","values":["bug","crash"]}],"repos":["acme/site"],"url":"/hooks/events/t1","signed":true}"#
        let c = try AcornJSON.decoder.decode(EventConfig.self, from: Data(json.utf8))
        #expect(EventDraft(c).config == c.sent)
        #expect(c.url != nil && c.sent.url == nil && c.sent.signed == nil)
    }

    @Test func emptyFiltersAreLeftOut() {
        var d = EventDraft(.email)
        d.filters = [.init(field: "from", op: .contains, text: " , "), .init(field: "subject", op: .contains, text: "invoice, bill ")]
        #expect(d.config.filters == [EventFilter(field: "subject", op: .contains, values: ["invoice", "bill"])])
        #expect(d.missing("Email") != nil)
        d.accountId = "a"
        #expect(d.missing("Email") == nil)
    }

    @Test func aValueKeepsItsComma() throws {
        for values in [["Invoice, final"], ["Invoice, final", "bill"], ["the \"big\", red one", "x"], ["\"quoted\""], [" spaced "], ["say \"hi\""]] {
            var c = EventDraft(.email).config
            c.filters = [EventFilter(field: "subject", op: .contains, values: values)]
            #expect(EventDraft(c).config.filters == c.filters)
        }
        func values(_ text: String) -> [String] { EventDraft.Filter(field: "subject", op: .contains, text: text).values }
        #expect(values(#""Invoice, final", bill"#) == ["Invoice, final", "bill"])
        // Quotes that do not hold a whole value are letters like others.
        #expect(values(#""open, "a" b, c"#) == [#""open"#, #""a" b"#, "c"])
    }

    @Test func aCheckIsOpenUntilTheNextResult() throws {
        func state(_ at: String) throws -> TriggerState { try AcornJSON.decoder.decode(TriggerState.self, from: Data(#"{"lastCheckAt":"\#(at)"}"#.utf8)) }
        let old = try state("2026-12-17T09:40:00Z")
        let ask = CheckAsk(after: old.lastCheckAt)
        #expect(ask.isOpen(old))
        #expect(!ask.isOpen(try state("2026-12-17T09:41:00Z")))
        #expect(CheckAsk(after: nil).isOpen(nil))
    }

    @Test func aTypedRepositoryCounts() {
        var d = EventDraft(.github)
        #expect(d.missing("GitHub") != nil)
        d.repo = "https://github.com/acme/site/issues"
        #expect(d.config.repos == ["acme/site"] && d.missing("GitHub") == nil)
        #expect(EventDraft.repoName("git@github.com:acme/site.git") == "acme/site")
        #expect(EventDraft.repoName("acme") == nil)
    }

    @Test func privateAddresses() {
        for a in ["http://box.tail1.ts.net:7777/x", "http://192.168.1.4/x", "http://100.80.1.1:7777", "http://localhost:7777", "http://box:7777", "http://172.20.0.1"] {
            #expect(ServerAddress.isPrivate(a), "\(a)")
        }
        for a in ["https://acorn.example.com/hooks", "http://8.8.8.8/x", "http://172.40.0.1"] { #expect(!ServerAddress.isPrivate(a), "\(a)") }
    }

    @Test func aNewerTriggerStaysAsItIs() throws {
        let t = try AcornJSON.decoder.decode(RoutineTrigger.self, from: Data(#"{"id":"t","type":"event","paused":false,"event":{"source":"slack","events":["x"]},"state":{"waiting":2}}"#.utf8))
        #expect(t.type == .event && t.event?.app == nil && t.state?.waiting == 2)
        #expect(try TriggerDraft(t).trigger().event?.source == "slack")
    }
}
