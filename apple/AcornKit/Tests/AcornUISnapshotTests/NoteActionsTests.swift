import Foundation
import Testing
import AcornKit
@testable import AcornUI

@Suite("Inbox: actions on an entry") @MainActor struct NoteActionsTests {
    private func note(_ id: String, _ title: String, at created: String, extra: String = "") throws -> AcornNotification {
        try AcornJSON.decoder.decode(AcornNotification.self, from: Data(
            #"{"id":"\#(id)","botId":"b1","title":"\#(title)","body":"x","itemId":null,"createdAt":"\#(created)","read":false\#(extra)}"#.utf8))
    }

    @Test func aReturnedNoteIsOnTop() throws {
        let old = try note("a", "Old", at: "2026-12-20T08:00:00Z", extra: #","returnedAt":"2026-12-22T09:00:00Z""#)
        let digest = InboxDigest([old, try note("b", "Newer", at: "2026-12-21T08:00:00Z")])
        #expect(digest.new.map(\.newest.id) == ["a", "b"])
    }

    @Test func aSnoozedEntryHoldsAllItsRuns() throws {
        let stacks = SnoozedNotes.stacks([try note("a", "Brief", at: "2026-12-20T08:00:00Z"), try note("b", "Brief", at: "2026-12-21T08:00:00Z")])
        #expect(stacks.count == 1 && stacks[0].notes.count == 2)
    }

    @Test func aDeletedEntrySaysHowMany() throws {
        let a = try note("a", "Brief", at: "2026-12-20T08:00:00Z"), b = try note("b", "Brief", at: "2026-12-21T08:00:00Z")
        #expect(Deletion.notes([a]).doneText == "Deleted the note")
        #expect(Deletion.notes([a, b]).doneText == "Deleted 2 notes")
    }
}
