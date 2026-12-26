import AcornFixtures
import AcornKit
import Foundation
import Testing
@testable import AcornUI

/// Which bot a control finds when the app knows only the list of last time.
@Suite("The bot of a control")
struct ControlBotTests {
    /// The app after a start: the saved list is there and lacks the bot "pip".
    private func app(_ answer: ScriptedTransport.Answer) -> AppModel {
        let store = AcornStore(account: Fixtures.account, transport: ScriptedTransport(answers: ["GET /api/bots/bot_pip": answer]))
        store.restore(.init(bots: Fixtures.bots.filter { $0.id != "bot_pip" }))
        return AppModel(store: store)
    }

    @Test func aBotMadeElsewhereIsAskedFor() async throws {
        let pip = try String(decoding: AcornJSON.encoder.encode(Fixtures.bot("pip")), as: UTF8.self)
        let app = app(.json(200, pip))
        await app.take(.talk(bot: "bot_pip"))
        #expect(app.selection == .bot("bot_pip") && app.composerStart == ComposerStart(chat: "bot_pip", kind: .call))
        #expect(app.notice == nil)
    }

    @Test func onlyTheServerSaysThatABotIsGone() async {
        let gone = app(.json(404, #"{"error":{"code":"not_found","message":"This bot does not exist."}}"#))
        await gone.take(.ask(bot: "bot_pip"))
        #expect(gone.notice != nil && gone.composerStart == nil && gone.store?.lastError == nil)

        let offline = app(.unreachable)
        await offline.take(.ask(bot: "bot_pip"))
        #expect(offline.notice == nil && offline.composerStart == nil && offline.store?.lastError?.isConnectivity == true)
    }

    @Test func withoutAChoiceItIsTheBotThatWasActiveLast() async throws {
        let app = AppModel(store: Fixtures.store())
        // Nothing is loaded yet.
        await app.take(.talk(bot: ""))
        let store = try #require(app.store), last = try #require(store.bots.first)
        #expect(app.composerStart == ComposerStart(chat: last.id, kind: .call))

        store.restore(.init(bots: store.bots, chatList: ChatList(chats: [last.id: ChatPlace(hidden: true)])))
        await app.take(.ask(bot: ""))
        #expect(app.composerStart == ComposerStart(chat: store.bots[1].id, kind: .write), "A hidden bot is not meant")
    }

    @Test func withoutAnyBotTheAppOnlyOpens() async {
        let app = AppModel(store: Fixtures.store(fresh: true))
        await app.take(.talk(bot: ""))
        #expect(app.composerStart == nil && app.notice == nil)
    }
}
