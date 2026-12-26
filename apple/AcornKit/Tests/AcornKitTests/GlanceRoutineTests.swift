import Foundation
import Testing
@testable import AcornKit

struct GlanceRoutineTests {
    /// The server's words for a single run are in UTC and in English.
    @Test func aWidgetShowsASingleRunInTheTimeOfThisDevice() throws {
        let r = try AcornJSON.decoder.decode(Routine.self, from: Data(#"""
        {"id":"r","botId":"b","name":"Call","prompt":"p","enabled":true,"humanSchedule":"Once on Jan 2, 2027 at 15:04 UTC","createdAt":"2026-12-24T08:00:00Z","updatedAt":"2026-12-24T08:00:00Z",
         "triggers":[{"id":"t","type":"schedule","schedule":{"type":"once","at":"2027-01-02T15:04:00Z"},"humanText":"Once on Jan 2, 2027 at 15:04 UTC"}]}
        """#.utf8))
        let shown = Glance(accountId: "a", bots: [], routines: [r]).routines.first?.schedule
        #expect(shown == r.scheduleText && shown?.contains("UTC") == false)
    }
}
