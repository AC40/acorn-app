import AcornFixtures
import AcornKit
import Foundation
import Testing
@testable import AcornUI

@Suite("Controls", .serialized)
struct ControlTests {
    private func app() async -> AppModel {
        let store = Fixtures.store()
        await store.refreshAll()
        return AppModel(store: store)
    }

    @Test func talkAndAskOpenTheChat() async throws {
        let app = await app()
        let bot = try #require(app.store?.bots.last)
        app.selection = .inbox
        await app.take(.talk(bot: bot.id))
        #expect(app.selection == .bot(bot.id))
        #expect(app.composerStart == ComposerStart(chat: bot.id, kind: .call))
        await app.take(.ask(bot: bot.id))
        #expect(app.composerStart == ComposerStart(chat: bot.id, kind: .write))
    }

    @Test func aBotThatIsGoneIsNamed() async {
        let app = await app()
        await app.take(.talk(bot: "gone"))
        #expect(app.composerStart == nil && app.notice != nil)
    }

    @Test func recordingNeedsARecorder() async {
        let app = await app()
        await app.take(.record)
        #expect(app.meetingSheet == nil && app.notice != nil)
        app.recordings.recorder = FakeRecorder()
        await app.take(.record)
        #expect(app.meetingSheet == .record)
    }

    @Test func aSecondPressDoesNotEndTheRecording() async throws {
        let app = await app(), recorder = FakeRecorder()
        app.recordings.recorder = recorder
        await app.recordings.start(.room)
        try #require(app.recordings.isRecording)
        await app.take(.record)
        #expect(app.recordings.isRecording && recorder.state == .recording && app.meetingSheet == nil)
    }

    @Test func noLinkStartsACallOrARecording() async throws {
        let app = await app(), bot = try #require(app.store?.bots.first)
        app.recordings.recorder = FakeRecorder()
        for link in ["talk", "talk/\(bot.id)", "call/\(bot.id)", "voice/\(bot.id)", "ask/\(bot.id)", "record", "recording", "record-call", "control/record", "action/record",
                     "bot/\(bot.id)?call=1&start=call&kind=call", "bot/\(bot.id)/call", "meetings?record=1", "meetings/record", "meeting/m1?record=1", "inbox?record=1"] {
            app.handle(url: try #require(URL(string: "acorn://" + link)))
            #expect(app.composerStart == nil && app.meetingSheet == nil && !app.recordings.isRecording, "\(link)")
        }
    }
}
