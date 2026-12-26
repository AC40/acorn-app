import AcornFixtures
import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI

@Suite("Settings that save themselves")
@MainActor
struct AutosaveTests {
    @Test func onlyEditedFieldsAreSent() throws {
        let bot = try #require(Fixtures.bots.first)
        let old = BotProfileSection.Profile(bot)
        var edit = old
        #expect(edit.patch(from: old) == nil)
        edit.name += " "
        #expect(edit.patch(from: old) == nil, "a space at the end is no change")
        edit.name = ""
        #expect(edit.patch(from: old) == nil, "a bot keeps its name while the field is empty")
        edit.role = "Something new"
        let patch = try #require(edit.patch(from: old))
        #expect(patch.name == nil && patch.role == "Something new" && patch.avatar == nil)
    }

    /// A field that is saved when the user leaves it, like "Message when joining".
    @Test func aFieldNobodyChangedIsNotSaved() {
        var field = SavedText()
        field.load(" Hello, I take notes. ", isEditing: false)
        #expect(field.change == nil, "the server's own spaces are no change")
        field.text = "Hello "
        #expect(field.change == "Hello")
        field.load("Theirs", isEditing: true)
        #expect(field.text == "Hello " && field.change == "Hello", "an edit stays")
        field.text = ""
        #expect(field.change == "", "an empty field is a change too")
        // In the field, but nothing typed: what comes from elsewhere is not written back.
        field.load("One", isEditing: false)
        field.load("Two", isEditing: true)
        #expect(field.text == "Two" && field.change == nil)
    }

    @Test func changesFromElsewhereDoNotReplaceAnEdit() throws {
        let old = BotProfileSection.Profile(try #require(Fixtures.bots.first))
        var edit = old, now = old
        edit.name = "Mine"
        now.name = "Theirs"
        now.role = "Their role"
        edit.follow(now, from: old)
        #expect(edit.name == "Mine" && edit.role == "Their role")
        var typing = "Study "
        typing.follow("Study", from: "Study ")
        #expect(typing == "Study ", "the space before the next word stays")
    }

    @Test func savesOneAfterTheOtherAndOnlyTheNewest() async throws {
        let saver = Autosaver()
        var sent: [Int] = []
        for i in 1...4 { saver.save { try await Task.sleep(for: .milliseconds(20)); sent.append(i) } }
        while saver.isSaving { try await Task.sleep(for: .milliseconds(10)) }
        #expect(sent == [4])
        #expect(saver.hasSaved && saver.error == nil)
        saver.save { throw URLError(.notConnectedToInternet) }
        while saver.isSaving { try await Task.sleep(for: .milliseconds(10)) }
        #expect(saver.error != nil)
    }

    /// The page is closed while an older save still runs, so only `onError`
    /// can tell that the last edit was lost.
    @Test func theLastSaveOfAClosedPageReportsItsError() async throws {
        let saver = Autosaver()
        var told: [URLError.Code] = [], firstRuns = false
        saver.save {
            firstRuns = true
            try await Task.sleep(for: .milliseconds(20))
        }
        while !firstRuns { await Task.yield() }
        saver.save(onError: { told.append(($0 as? URLError)?.code ?? .unknown) }) { throw URLError(.notConnectedToInternet) }
        while saver.isSaving { try await Task.sleep(for: .milliseconds(10)) }
        #expect(told == [.notConnectedToInternet])
    }
}
