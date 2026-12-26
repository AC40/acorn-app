import Foundation
import Testing
@testable import AcornKit

@Suite struct CalendarAccountTests {
    static let overview = ##"{"accounts":[{"id":"c","name":"Fastmail","provider":"fastmail","server":"https://caldav.fastmail.com","user":"anna@example.com","botIds":["b"],"defaultCalendar":"https://x/home/","calendars":[{"id":"https://x/home/","name":"Home","color":"#FF5733"},{"id":"https://x/off/","name":"Holidays","readOnly":true}],"createdAt":"2026-03-04T09:00:00Z","status":{"state":"ok","checkedAt":"2026-03-04T09:00:00Z"}}],"providers":[{"id":"icloud","name":"iCloud","server":"https://caldav.icloud.com","userLabel":"Apple Account","passwordUrl":"https://account.apple.com/account/manage","steps":["One."]}]}"##

    @Test func overviewComesAsAnEvent() throws {
        let e = try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(#"{"type":"calendars.updated","data":\#(Self.overview),"seq":0}"#.utf8))
        guard case .calendarsUpdated(let o) = e.event else { Issue.record("not a calendar event"); return }
        let a = try #require(o.account("c"))
        #expect(a.writable.map(\.name) == ["Home"] && a.statusLine == "Connected · 2 calendars" && o.providers[0].userLabel == "Apple Account")
    }

    @Test func aNewerServerDoesNotBreakTheList() throws {
        let a = try AcornJSON.decoder.decode(CalendarAccount.self, from: Data(#"{"id":"c","status":{"state":"a_new_word"}}"#.utf8))
        #expect(a.status.state == .ok && a.calendars.isEmpty && a.botIds.isEmpty)
        #expect(try AcornJSON.decoder.decode(MeetingCalendar.self, from: Data(#"{"id":"c","kind":"account","name":"Fastmail"}"#.utf8)).kind == .account)
    }

    @Test func statesInWords() throws {
        var a = try #require(try AcornJSON.decoder.decode(CalendarOverview.self, from: Data(Self.overview.utf8)).accounts.first)
        a.status = CalendarStatus(state: .signIn)
        #expect(a.statusLine == "Enter a new password")
        a.status = CalendarStatus(state: .unreachable, message: "No answer.")
        #expect(a.statusLine == "No answer.")
    }

    /// PATCH changes only what is there: an empty password must not go along.
    @Test func inputHoldsOnlyWhatChanged() throws {
        #expect(String(decoding: try AcornJSON.encoder.encode(CalendarAccountInput(botIds: ["b"])), as: UTF8.self) == #"{"botIds":["b"]}"#)
    }
}
