import AcornFixtures
import AcornKit
import Testing
@testable import AcornUI

/// What Control Center and the Action button ask of the app.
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
        app.notice = nil
        await app.take(.ask(bot: ""))
        #expect(app.composerStart == nil && app.notice == nil)
    }

    @Test func recordingNeedsARecorder() async {
        let app = await app()
        await app.take(.record)
        #expect(app.meetingSheet == nil && app.notice != nil)
        app.recordings.recorder = FakeRecorder()
        await app.take(.record)
        #expect(app.meetingSheet == .record)
    }
}
