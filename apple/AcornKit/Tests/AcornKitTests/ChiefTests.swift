import Foundation
import Testing
@testable import AcornKit

@Suite struct ChiefTests {
    static var calendar: Calendar {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = TimeZone(identifier: "Europe/Berlin")!
        return c
    }
    let now = ISO8601DateFormatter().date(from: "2030-03-13T09:00:00Z")!

    func work(_ due: String?, dayOnly: Bool = false, state: String = "open") throws -> WorkItem {
        let d = due.map { #","due":"\#($0)","dayOnly":\#(dayOnly)"# } ?? ""
        return try AcornJSON.decoder.decode(WorkItem.self, from: Data(#"{"id":"w","botId":"b","what":"Send it","who":"Anna Berg","owner":"user","source":"chat","state":"\#(state)"\#(d)}"#.utf8))
    }

    @Test func settingsAndTheEvent() throws {
        let c = try AcornJSON.decoder.decode(ChiefOfStaff.self, from: Data(#"{"botId":"b","on":true,"briefAt":"06:30","budget":3,"quietFrom":"22:00","quietTo":"07:00","mail":1,"calendar":true,"open":2,"lessons":[{"id":"l","botId":"b","kind":"always","text":"School","createdAt":"2030-03-01T09:00:00Z"},{"id":"m","kind":"a_new_kind","text":"x"}]}"#.utf8))
        #expect(c.on && c.hasWorkList && c.lessons[0].title == "Always tell me" && c.lessons[1].kind == .note)
        let off = try AcornJSON.decoder.decode(ChiefOfStaff.self, from: Data(#"{"botId":"b","on":true,"workList":false,"briefAt":"06:30","budget":3,"quietFrom":"22:00","quietTo":"07:00","mail":1,"calendar":true,"open":0,"lessons":[]}"#.utf8))
        #expect(off.on && !off.hasWorkList)
        #expect(String(decoding: try AcornJSON.encoder.encode(ChiefPatch(workList: false)), as: UTF8.self) == #"{"workList":false}"#)
        #expect(ChiefOfStaff.clock(c.briefAt) == (6, 30) && ChiefOfStaff.clock("nonsense") == (7, 0) && ChiefOfStaff.clock(hour: 7, minute: 5) == "07:05")
        let e = try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(#"{"type":"chief.updated","data":{"botId":"b"},"seq":0}"#.utf8))
        guard case .chiefUpdated(let bot) = e.event else { Issue.record("not a chief event"); return }
        #expect(bot == "b")
    }

    @Test func dueInWords() throws {
        let c = Self.calendar, us = Locale(identifier: "en_GB")
        #expect(try work("2030-03-13T16:00:00Z").dueText(now: now, calendar: c, locale: us) == "Today 17:00")
        #expect(try work("2030-03-13T23:00:00Z", dayOnly: true).dueText(now: now, calendar: c, locale: us) == "Tomorrow")
        #expect(try work("2030-03-19T16:00:00Z").dueText(now: now, calendar: c, locale: us)?.hasSuffix("17:00") == true)
        #expect(try work(nil).dueText(now: now, calendar: c, locale: us) == nil && (try work(nil)).detail(now: now) == "Anna Berg")
    }

    @Test func briefLineNamesTheDateFirstAndLeavesOutTheMailAddress() throws {
        var w = try work("2030-03-13T16:00:00Z")
        w.who = "Finom <no-reply@finom.example.com>"
        #expect(w.brief(now: now).hasSuffix(" · Finom") && !w.brief(now: now).contains("@"))
        #expect(w.detail(now: now).contains("no-reply@finom.example.com"))
        #expect(WorkItem.name(of: "\"Anna Berg\" <anna@example.com>") == "Anna Berg")
        #expect(WorkItem.name(of: "<anna@example.com>") == "anna@example.com")
        #expect(WorkItem.name(of: "Anna Berg") == "Anna Berg")
        w.who = nil
        #expect(!w.brief(now: now).contains("·"))
    }

    @Test func lateWorkComesFirstAndKeepsItsOrder() throws {
        var soon = try work("2030-03-14T16:00:00Z"), late = try work("2030-03-13T08:00:00Z"), later = try work("2030-03-12T08:00:00Z"), open = try work(nil)
        soon.id = "soon"; late.id = "late"; later.id = "later"; open.id = "open"
        #expect(WorkItem.lateFirst([soon, late, open, later], now: now).map(\.id) == ["late", "later", "soon", "open"])
    }

    @Test func late() throws {
        let c = Self.calendar
        #expect(try work("2030-03-13T08:00:00Z").isLate(now: now, calendar: c))
        #expect(try !work("2030-03-12T23:00:00Z", dayOnly: true).isLate(now: now, calendar: c))
        #expect(try work("2030-03-11T23:00:00Z", dayOnly: true).isLate(now: now, calendar: c))
        #expect(try !work("2030-03-11T23:00:00Z", state: "done").isLate(now: now, calendar: c))
    }

    @Test func inputHoldsOnlyWhatChanged() throws {
        #expect(String(decoding: try AcornJSON.encoder.encode(WorkInput(state: .done)), as: UTF8.self) == #"{"state":"done"}"#)
        #expect(WorkInput.due(now, dayOnly: true, calendar: Self.calendar) == "2030-03-13")
        #expect(WorkInput.due(now, dayOnly: false) == "2030-03-13T09:00:00Z" && WorkInput.due(nil, dayOnly: true) == "")
    }

    @Test func aMemoryFromOutsideAndOldServers() throws {
        let m = try AcornJSON.decoder.decode(Memory.self, from: Data(#"{"id":"m","kind":"fact","content":"x","source":"outside","saidBy":"Anna","createdAt":"2030-03-01T09:00:00Z","updatedAt":"2030-03-01T09:00:00Z"}"#.utf8))
        #expect(m.source == .outside && m.saidBy == "Anna")
        let old = try AcornJSON.decoder.decode(Memory.self, from: Data(#"{"id":"m","kind":"fact","content":"x","source":"bot","createdAt":"2030-03-01T09:00:00Z","updatedAt":"2030-03-01T09:00:00Z"}"#.utf8))
        #expect(old.saidBy == nil)
    }

    @Test func learnedLately() throws {
        let l = try AcornJSON.decoder.decode([Learned].self, from: Data(#"[{"id":"m","botId":"b","kind":"fact","content":"Kita ends at 14:00","pinned":false,"source":"outside","saidBy":"Anna Berg","past":"until 3 Mar 2030: Kita ends at 16:00","createdAt":"2030-03-01T09:00:00Z","updatedAt":"2030-03-13T09:00:00Z","change":"changed","instead":{"id":"o","botId":"b","kind":"fact","content":"Kita ends at 15:00","pinned":false,"source":"user","createdAt":"2030-03-01T09:00:00Z","updatedAt":"2030-03-01T09:00:00Z"}},{"id":"n","botId":null,"kind":"core","content":"x","pinned":false,"source":"bot","createdAt":"2030-03-01T09:00:00Z","updatedAt":"2030-03-01T09:00:00Z","change":"new"}]"#.utf8))
        #expect(l[0].changed && l[0].memory.saidBy == "Anna Berg" && l[0].before == [.memory("Kita ends at 15:00"), .past("until 3 Mar 2030: Kita ends at 16:00")])
        #expect(!l[1].changed && l[1].before.isEmpty)
        #expect(ForgetInput.words(" 5093 \n\nZoë\nzoë") == ["5093", "Zoë"])
    }
}
