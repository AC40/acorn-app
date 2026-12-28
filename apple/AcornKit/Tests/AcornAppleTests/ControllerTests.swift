import AcornKit
import Foundation
import Testing
@testable import AcornApple
import AcornFixtures
import AppleFixtures

@MainActor @Suite struct ControllerTests {
    let berlin = TimeZone(identifier: "Europe/Berlin")!
    let defaults = MemoryDefaults()

    private func controller(_ s: AppleSources, _ p: FakePermissions? = nil) async -> AppleDataController {
        let c = AppleDataController(kinds: AppleKind.onMac, sources: s, permissions: p ?? FakePermissions([:]), defaults: defaults)
        for k in c.kinds { _ = await c.turnOn(k) }
        return c
    }

    private func ask(_ c: AppleDataController, _ action: String, _ params: [String: JSONValue] = [:]) async throws -> JSONValue {
        try await c.perform(ComputerRequest(requestId: "r", botId: "b", botName: "Pip", action: "apple_" + action, params: params))
    }

    private func code(_ body: () async throws -> JSONValue) async -> String {
        do { _ = try await body(); return "ok" } catch { return (error as? AcornError)?.code ?? "\(error)" }
    }

    private func time(_ s: String, _ zone: TimeZone) -> Date {
        let f = DateFormatter()
        (f.locale, f.timeZone, f.dateFormat) = (Locale(identifier: "en_US_POSIX"), zone, "yyyy-MM-dd'T'HH:mm")
        return f.date(from: s)!
    }

    private func event(_ id: String, _ title: String, _ start: String, _ minutes: Double, _ zone: TimeZone) -> EventRecord {
        let s = time(start, zone)
        return EventRecord(id: id, title: title, start: s, end: s + minutes * 60)
    }

    private func range(_ from: String, _ to: String, _ zone: TimeZone, _ more: [String: JSONValue] = [:]) -> [String: JSONValue] {
        ["from": .string(Day(from)!.start(in: zone).ISO8601Format()), "to": .string((Day(to)!.start(in: zone) + 86400).ISO8601Format()),
         "fromDay": .string(from), "toDay": .string(to), "timeZone": .string(zone.identifier), "limit": 200].merging(more) { $1 }
    }

    @Test func switchesAndPermissions() async throws {
        var s = AppleSources()
        s.reminders = MemoryReminders(lists: ["Home"], [ReminderRecord(id: "1", title: "a")])
        let p = FakePermissions([:])
        let c = AppleDataController(kinds: AppleKind.onMac, sources: s, permissions: p, defaults: defaults)
        var changes = 0
        c.onChange = { changes += 1 }
        #expect(c.report[.reminders] == AppleKindState(on: false, permission: .notAsked) && p.asked.isEmpty)
        #expect(await code { try await ask(c, "reminders_list") } == "kind_off")
        #expect(await c.turnOn(.reminders) == .granted && p.asked == [.reminders] && changes == 1)
        #expect(await code { try await ask(c, "reminders_list") } == "ok")
        p.states[.reminders] = .denied
        #expect(await code { try await ask(c, "reminders_list") } == "permission_denied")
        #expect(changes == 2 && c.report[.reminders].permission == .denied)
        c.turnOff(.reminders)
        #expect(await code { try await ask(c, "reminders_list") } == "kind_off")
        p.answers[.contacts] = .denied
        #expect(await c.turnOn(.contacts) == .denied && !c.report[.contacts].works)
        #expect(await code { try await ask(c, "health") } == "unknown_action")
        #expect(await code { try await ask(c, "photos_list") } == "unknown_action")
        #expect(c.recent.count == 4 && c.recent.allSatisfy { $0.botName == "Pip" && $0.action == "Read reminders" })
        #expect(AppleDataController(kinds: AppleKind.onMac, sources: s, permissions: p, defaults: defaults).report[.contacts].on)
    }

    @Test func nothingIsReportedWhileTheSystemAsks() async {
        let permissions = FakePermissions([:])
        let c = AppleDataController(kinds: AppleKind.onPhone, sources: AppleSources(), permissions: permissions, defaults: defaults)
        var reports: [AppleKindState] = []
        c.onChange = { reports.append(c.report[.calendar]) }
        permissions.whileAsking = { c.refresh() }
        #expect(await c.turnOn(.calendar) == .granted)
        #expect(reports == [AppleKindState(on: true, permission: .granted)])
    }

    @Test func awayGoesToTheServer() async {
        let c = await controller(AppleSources())
        var sent = 0
        c.onChange = { sent += 1 }
        func away() -> Any? {
            let d = try! JSONSerialization.jsonObject(with: JSONEncoder().encode(c.report)) as! [String: Any]
            #expect(d["awake"] as? Bool == true, "bots can still use the Mac")
            return d["away"]
        }
        #expect(away() == nil)
        c.setAway(true)
        c.setAway(true)
        #expect(away() as? Bool == true && sent == 1)
        c.setAway(false)
        #expect(away() == nil && sent == 2)
    }

    #if os(macOS)
    @Test func whenNobodyIsAtTheMac() {
        #expect(!MacInUse.isAway(idle: 0, locked: false, onConsole: true))
        #expect(!MacInUse.isAway(idle: 299, locked: false, onConsole: true))
        #expect(MacInUse.isAway(idle: 300, locked: false, onConsole: true))
        #expect(MacInUse.isAway(idle: 0, locked: true, onConsole: true))
        #expect(MacInUse.isAway(idle: 0, locked: false, onConsole: false))
    }
    #endif

    @Test func awakeGoesToTheServer() async {
        let c = await controller(AppleSources())
        c.setAwake(false)
        #expect(!c.report.awake)
        let d = try! JSONSerialization.jsonObject(with: ClientMessage.appleStatus(c.report).encoded()) as! [String: Any]
        #expect(d["type"] as? String == "apple.status" && (d["data"] as? [String: Any])?["awake"] as? Bool == false)
    }

    @Test func allDayEventsKeepTheirDayInEveryZone() async throws {
        for (device, user) in [("Pacific/Kiritimati", "America/Los_Angeles"), ("America/Los_Angeles", "Pacific/Kiritimati"), ("Asia/Kathmandu", "Europe/Berlin")] {
            let dz = TimeZone(identifier: device)!, uz = TimeZone(identifier: user)!
            var holiday = event("H", "Holiday", "2026-03-04T00:00", 1440, dz)
            (holiday.allDay, holiday.firstDay, holiday.lastDay) = (true, "2026-03-04", "2026-03-04")
            var s = AppleSources()
            s.calendar = MemoryCalendar([], [.init(holiday)], zone: dz)
            let c = await controller(s)
            #expect(try await ask(c, "calendar_events", range("2026-03-04", "2026-03-04", uz))["items"]?[0]?["title"]?.stringValue == "Holiday", "\(device)")
            #expect(try await ask(c, "calendar_events", range("2026-03-03", "2026-03-03", uz))["items"]?[0] == nil)
            #expect(try await ask(c, "calendar_events", range("2026-03-05", "2026-03-05", uz))["items"]?[0] == nil)
        }
    }

    @Test func repeatsAcrossTheClockChange() async throws {
        var s = AppleSources()
        let cal = MemoryCalendar([], [.init(event("E", "Run", "2026-03-27T08:00", 30, berlin), rule: RepeatRule(every: .day, count: 5))], zone: berlin)
        s.calendar = cal
        let c = await controller(s)
        let r = try await ask(c, "calendar_events", range("2026-03-01", "2026-04-30", berlin))
        guard case .array(let items)? = r["items"] else { Issue.record("no items"); return }
        #expect(items.compactMap { $0["start"]?.stringValue }.map { String($0.prefix(13)) } == ["2026-03-27T07", "2026-03-28T07", "2026-03-29T06", "2026-03-30T06", "2026-03-31T06"])
        #expect(items[0]["repeats"]?.stringValue == "every day, 5 times")
        let id = items[1]["id"]!
        _ = try await ask(c, "calendar_event_update", ["id": id, "scope": "this", "title": "Swim"])
        let titles = try await ask(c, "calendar_events", range("2026-03-28", "2026-03-29", berlin))
        #expect(titles["items"]?[0]?["title"]?.stringValue == "Swim" && titles["items"]?[1]?["title"]?.stringValue == "Run")
        #expect(await code { try await ask(c, "calendar_event", ["id": id]) } == "not_found")
        _ = try await ask(c, "calendar_event_delete", ["id": items[2]["id"]!, "scope": "future"])
        #expect(await cal.events(from: .distantPast, to: .distantFuture).map(\.title) == ["Swim"])
    }

    private func sixPages(of count: Int) async throws -> (ids: [String], next: String, fastest: Duration) {
        let start = time("2026-01-01T00:00", berlin)
        var s = AppleSources()
        s.calendar = MemoryCalendar([], (0..<count).map { .init(EventRecord(id: "E\($0)", title: "Event \($0)", start: start + Double($0 / 4) * 900, end: start + Double($0 / 4) * 900 + 900)) }, zone: berlin)
        let c = await controller(s)
        var seen: [String] = [], cursor: JSONValue = "", fastest = Duration.seconds(3600)
        for _ in 0..<6 {
            let began = ContinuousClock.now
            let r = try await ask(c, "calendar_events", range("2026-01-01", "2026-12-31", berlin, ["cursor": cursor, "query": "event"]))
            fastest = min(fastest, ContinuousClock.now - began)
            guard case .array(let items)? = r["items"] else { break }
            seen += items.compactMap { $0["id"]?.stringValue }
            cursor = r["next"] ?? ""
        }
        return (seen, cursor.stringValue ?? "", fastest)
    }

    @Test func aPageOfAHugeCalendarCostsNoMoreForEachEvent() async throws {
        let small = try await sixPages(of: 2_000), huge = try await sixPages(of: 20_000)
        #expect(huge.fastest < .seconds(25), "the server waits no longer for a page")
        #expect(huge.ids.count == 1200 && Set(huge.ids).count == 1200 && !huge.next.isEmpty)
        #expect(huge.fastest < small.fastest * 30, "\(small.fastest) for 2,000 events, \(huge.fastest) for 20,000")
    }

    @Test func edgesOfARange() async throws {
        var s = AppleSources()
        s.calendar = MemoryCalendar([CalendarInfo(name: "Home")], [
            .init(event("a", "ends at midnight", "2026-03-03T23:00", 60, berlin)), .init(event("b", "over midnight", "2026-03-03T23:30", 60, berlin)),
            .init(event("c", "no length", "2026-03-04T00:00", 0, berlin)), .init(event("d", "next day", "2026-03-05T00:00", 30, berlin)),
        ], zone: berlin)
        let c = await controller(s)
        guard case .array(let items)? = try await ask(c, "calendar_events", range("2026-03-04", "2026-03-04", berlin))["items"] else { Issue.record("no items"); return }
        #expect(items.compactMap { $0["id"]?.stringValue } == ["b", "c"])
        #expect(await code { try await ask(c, "calendar_events", range("2026-03-04", "2026-03-04", berlin, ["calendar": "Nope"])) } == "invalid")
        #expect(await code { try await ask(c, "calendar_events", [:]) } == "invalid")
    }

    @Test func reminders() async throws {
        func r(_ id: String, _ change: (inout ReminderRecord) -> Void) -> ReminderRecord {
            var x = ReminderRecord(id: id, title: id)
            x.list = "Home"
            change(&x)
            return x
        }
        var s = AppleSources()
        s.reminders = MemoryReminders(lists: ["Home", "Shopping"], [
            r("none") { _ in }, r("day") { $0.dueDay = "2026-03-04" }, r("time") { $0.due = time("2026-03-04T10:00", berlin) },
            r("late") { $0.dueDay = "2026-02-01"; $0.list = "Shopping" }, r("done") { $0.done = true; $0.doneAt = Date() },
        ])
        let c = await controller(s)
        func ids(_ p: [String: JSONValue]) async throws -> [String] {
            guard case .array(let a)? = try await ask(c, "reminders_list", p.merging(["timeZone": "Europe/Berlin"]) { $1 })["items"] else { return [] }
            return a.compactMap { $0["id"]?.stringValue }
        }
        #expect(try await ids(["state": "open"]) == ["late", "day", "time", "none"])
        #expect(try await ids(["state": "all"]).last == "done")
        #expect(try await ids(["state": "open", "dueTo": "2026-03-04T23:00:00Z", "dueToDay": "2026-03-04", "dueFrom": "2026-03-03T23:00:00Z", "dueFromDay": "2026-03-04"]) == ["day", "time"])
        #expect(try await ids(["state": "open", "list": "shopping"]) == ["late"])
        #expect(await code { try await ask(c, "reminders_list", ["list": "x"]) } == "invalid")
        let u = try await ask(c, "reminder_update", ["id": "time", "noDue": true, "done": true])
        #expect(u["due"] == nil && u["done"] == true)
    }

    @Test func contactsByNameAndNumber() async throws {
        func p(_ id: String, _ name: String, _ phone: String, _ org: String = "") -> ContactRecord {
            var c = ContactRecord(id: id, name: name)
            (c.phones, c.organization) = ([Labeled(label: "", value: phone)], org)
            return c
        }
        var s = AppleSources()
        s.contacts = MemoryContacts([p("1", "Bo Ann", "+49 170 1112223"), p("2", "Ann Bo", "030 555 66 77"), p("3", "Céline Annette", ""), p("4", "Zed", "", "Ann GmbH")])
        let c = await controller(s)
        func ids(_ q: String, _ limit: Int = 9) async throws -> [String] {
            guard case .array(let a)? = try await ask(c, "contact_find", ["query": .string(q), "limit": .number(Double(limit))])["items"] else { return [] }
            return a.compactMap { $0["id"]?.stringValue }
        }
        #expect(try await ids("ann") == ["2", "1", "3", "4"])
        #expect(try await ids("celine") == ["3"])
        #expect(try await ids("0170 111 2223") == ["1"])
        #expect(try await ids("+4930 5556677") == ["2"])
        #expect(try await ids("5556677") == ["2"])
    }

    @Test func namesFromContactsNeedTheContactsSwitchAndPermission() async throws {
        var bo = ContactRecord(id: "1", name: "Bo Ann")
        bo.phones = [Labeled(label: "", value: "+49 170 1112223")]
        let permissions = FakePermissions([:])
        let c = await controller(AppleSources(), permissions)
        let names = ContactNames(contacts: MemoryContacts([bo])) { await MainActor.run { AppleDataController.sharesContacts(defaults, permissions) } }
        #expect(await names.name("0170 1112223") == "Bo Ann")
        c.turnOff(.contacts)
        #expect(await names.name("0170 1112223") == nil)
        _ = await c.turnOn(.contacts)
        #expect(await names.name("0170 1112223") == "Bo Ann")
        permissions.states[.contacts] = .denied
        #expect(await names.name("0170 1112223") == nil)
    }

    @Test func anIdNamesOneDateOfARepeatingEvent() {
        let first = OccurrenceID(base: "A:B@google.com", date: time("2026-03-28T08:00", berlin)), second = OccurrenceID(base: first.base, date: first.date! + 86400)
        #expect(first.text != second.text)
        for id in [first, second, OccurrenceID(base: "A:B@google.com", date: nil), OccurrenceID(base: "plain", date: nil)] { #expect(OccurrenceID(id.text) == id) }
    }

    @Test func longTextsComeInParts() async throws {
        let p = Params(["offset": 5, "limit": 4])
        #expect(AppleActions.part("👨‍👩‍👧bcdefghij", p) == ("fghi", 5, 10))
        #expect(AppleActions.part("abc", p) == ("", 3, 3))
    }

    @Test(arguments: [("-5~x", ["a", "b"]), ("99999~x", []), ("rubbish", ["a", "b"]), ("1~x", ["b", "c"]), ("9~a", ["b", "c"])])
    func aCursorCanBeAnything(_ cursor: String, _ items: [String]) {
        #expect(page(["a", "b", "c"], limit: 2, cursor: cursor, id: \.self).items == items)
    }

    @Test func aNumberTooLargeCountsAsNotGiven() {
        let p = Params(["offset": 9.3e18, "alarmMinutes": [5, 9.3e18]])
        #expect(p.int("offset") == nil && p.ints("alarmMinutes") == [5])
    }

    @Test(arguments: [
        RepeatRule(every: .day, interval: 3, count: 5), RepeatRule(every: .week, interval: 2, weekdays: [2, 7]),
        RepeatRule(every: .month, until: Day("2026-03-29")), RepeatRule(every: .year, until: Day("2026-10-25")),
    ]) func rulesGoToTheSystemAndBack(_ rule: RepeatRule) {
        for zone in ["Europe/Berlin", "Pacific/Kiritimati", "America/Los_Angeles"].map({ TimeZone(identifier: $0)! }) {
            #expect(RepeatRule(rule.rule(in: zone), in: zone) == rule, "\(zone)")
        }
    }

    @Test func theLastDayOfARuleCountsWhole() {
        for day in ["2026-03-28", "2026-03-29", "2026-10-25", "2026-12-31"] {
            #expect(RepeatRule(every: .day, until: Day(day)).rule(in: berlin).recurrenceEnd?.endDate == time(day + "T23:59", berlin) + 59)
        }
    }

    @Test func daysAndNights() {
        let sp = TimeZone(identifier: "America/Sao_Paulo")!
        #expect(Day("2018-11-04")!.start(in: sp) == time("2018-11-04T01:00", sp))
        #expect(Day("2026-13-01") == nil && Day("today") == nil)
        let night = SleepNights.hours([(time("2026-03-03T22:30", berlin), time("2026-03-03T23:30", berlin)), (time("2026-03-03T23:45", berlin), time("2026-03-04T06:00", berlin)),
                                       (time("2026-03-03T23:00", berlin), time("2026-03-04T05:00", berlin)), (time("2026-03-04T13:00", berlin), time("2026-03-04T13:30", berlin))],
                                      from: Day("2026-03-03")!.start(in: berlin), to: Day("2026-03-05")!.start(in: berlin), zone: berlin)
        #expect(night == ["2026-03-04": 8.0])
        #expect(ContactNames.key("+49 170 1234567") == ContactNames.key("0170/1234567"))
    }
}
