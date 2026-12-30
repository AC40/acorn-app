import AcornFixtures
@testable import AcornKit
import Foundation
import Testing
@testable import AcornUI

@MainActor @Suite("A message that left memory")
struct ForgottenMessageTests {
    @Test func stillTakesAReply() async throws {
        let app = await Stage.app(), store = try #require(app.store), bot = try #require(store.bot("bot_pip"))
        let thread = store.thread(for: bot), focus: ThreadFocus? = ThreadFocus()
        focus?.thread = thread
        let item = Item(id: "answer", threadId: bot.threadId, seq: thread.lastSeq + 1, kind: .assistantMessage, author: Author(type: .bot, id: bot.id),
                        createdAt: Date(), status: .done, text: "One")
        store.apply(.itemUpdated(item))
        #expect(focus.now(item)?.id == "answer")
        thread.forgetForRestore()
        #expect(focus.now(item) == nil && focus.latest(item).text == "One")

        var elsewhere = item
        elsewhere.threadId = "another"
        focus.reply(to: elsewhere)
        #expect(focus?.draft.replyTo == nil)
        focus.reply(to: item)
        #expect(focus?.draft.replyTo?.itemId == "answer")
    }
}
