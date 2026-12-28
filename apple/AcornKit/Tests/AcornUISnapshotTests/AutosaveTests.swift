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

    @Test func aConflictWaitsForTheUserButClosingThePageNeverLosesTheText() {
        #expect(!BotInstructionsSection.shouldSave(closing: false, changedElsewhere: true))
        #expect(BotInstructionsSection.shouldSave(closing: true, changedElsewhere: true))
        #expect(BotInstructionsSection.shouldSave(closing: false, changedElsewhere: false))
    }

    @Test func allBotsJoinBehindTheLead() {
        #expect(GroupEditor.keepingTheLead(of: ["c", "a"], adding: ["a", "b", "c"]) == ["c", "a", "b"])
    }

    @Test func savesOneAfterTheOtherAndOnlyTheNewest() async throws {
        let saver = Autosaver()
        var sent: [Int] = []
        for i in 1...4 { saver.save { try await Task.sleep(for: .milliseconds(20)); sent.append(i) } }
        try await until("the saves have ended") { !saver.isSaving }
        #expect(sent == [4])
        #expect(saver.hasSaved && saver.error == nil)
        saver.save { throw URLError(.notConnectedToInternet) }
        try await until("the saves have ended") { !saver.isSaving }
        #expect(saver.error != nil)
    }

    @Test func theLastSaveOfAClosedPageReportsItsError() async throws {
        let saver = Autosaver()
        var told: [URLError.Code] = [], firstRuns = false
        saver.save {
            firstRuns = true
            try await Task.sleep(for: .milliseconds(20))
        }
        try await until("the first save runs") { firstRuns }
        saver.save(onError: { told.append(($0 as? URLError)?.code ?? .unknown) }) { throw URLError(.notConnectedToInternet) }
        try await until("the saves have ended") { !saver.isSaving }
        #expect(told == [.notConnectedToInternet])
    }
}
