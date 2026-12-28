import AcornFixtures
import Foundation
import Testing
@testable import AcornKit

struct CalendarSwitchTests {
    @MainActor @Test func aSwitchForACalendarAccountThatIsGoneSaysSo() async throws {
        let store = AcornStore(account: Fixtures.account, transport: ScriptedServer())
        let e = await #expect(throws: AcornError.self) { try await store.setAccess(.calendars("gone"), bot: Fixtures.bots[0], on: true) }
        #expect(e?.code == "not_found" && e?.hint == "Open the calendar accounts again.")
    }
}
