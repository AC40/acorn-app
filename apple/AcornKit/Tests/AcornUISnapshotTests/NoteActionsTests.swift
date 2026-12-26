import Foundation
import Testing
import AcornFixtures
import AcornKit
@testable import AcornUI

@Suite("Inbox: actions on an entry", .timeLimit(.minutes(1))) @MainActor struct NoteActionsTests {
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

    /// Refuses all that has to do with one id.
    nonisolated struct Refusing: HTTPTransport {
        var id: String
        func send(_ r: URLRequest) async throws -> (Data, HTTPURLResponse) {
            let fails = r.url!.path.contains(id)
            let note = #"{"id":"\#(r.url!.pathComponents.count > 3 ? r.url!.pathComponents[3] : "x")","botId":"b1","title":"Brief","body":"x","itemId":null,"createdAt":"2026-12-20T08:00:00Z","read":false}"#
            return (Data((fails ? #"{"error":{"code":"x","message":"No."}}"# : note).utf8),
                    HTTPURLResponse(url: r.url!, statusCode: fails ? 500 : 200, httpVersion: nil, headerFields: nil)!)
        }
    }

    private func app(refusing id: String) -> AppModel { AppModel(store: AcornStore(account: Fixtures.account, transport: Refusing(id: id))) }

    /// What was done before one failed can still be taken back.
    @Test func aDeleteThatStopsHalfwayOffersItsUndo() async throws {
        let app = app(refusing: "bad")
        let notes = try ["a", "b", "bad", "c"].map { try note($0, "Brief", at: "2026-12-20T08:00:00Z") }
        await #expect(throws: AcornError.self) { try await app.delete(.notes(notes)) }
        #expect(app.undo?.text == "Deleted 2 notes")
    }

    @Test func aSnoozeThatStopsHalfwayOffersItsUndo() async throws {
        let app = app(refusing: "bad")
        app.snooze(SnoozeTarget(notes: ["a", "bad", "c"]), until: Date() + 3600)
        while app.store?.lastError == nil { try Task.checkCancellation(); await Task.yield() }
        #expect(app.undo?.text.hasPrefix("Note snoozed until ") == true)
    }

    /// The user clicked a message and does not get there: they learn why.
    @Test func aMessageThatCannotBeFoundSaysWhy() async throws {
        let app = app(refusing: "itm_1")
        app.locate("itm_1", openedChat: "b1")
        while app.store?.lastError == nil { try Task.checkCancellation(); await Task.yield() }
        #expect(app.store?.lastError?.message == "No.")
    }
}
