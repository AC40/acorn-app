import AcornFixtures
import Foundation
import Testing
@testable import AcornKit

@Suite("Thread store")
@MainActor
struct ThreadStoreTests {
    @Test func loadsAndAppliesDeltas() async {
        let store = Fixtures.store()
        await Fixtures.load(store, threadsFor: ["scout"])
        let bot = store.bot("scout")!
        let thread = store.thread(for: bot)
        #expect(thread.items.count == 6)  // includes the queued message
        #expect(thread.queued.count == 1)
        let streaming = thread.items.last!
        store.apply(.itemDelta(ItemDelta(itemId: streaming.id, threadId: bot.threadId, seq: streaming.seq, textDelta: " and more")))
        #expect(thread.items.last?.text?.hasSuffix(" and more") == true)
    }
}

@Suite("Sending")
@MainActor
struct SendingTests {
    /// A message to a free bot stays one row in the thread from the tap to
    /// its turn: it never visits the queue (that made the thread jump).
    @Test func messageToAFreeBotNeverShowsAsQueued() async throws {
        let store = AcornStore(account: Fixtures.account, transport: QueuedEchoTransport())
        await store.refreshAll()
        let bot = try #require(store.bots.first { !$0.status.state.isBusy })
        let thread = store.thread(for: bot)
        await thread.loadInitial()
        let queuedBefore = thread.queued.count
        let id = try thread.post(MessageDraft(text: "hello")).id
        #expect(thread.queued.count == queuedBefore)
        await store.outbox.flush()
        #expect(thread.queued.count == queuedBefore)
        #expect(thread.items.filter { $0.clientId == id }.map(\.id) == ["srv-1"])
        // The live event of the same item, still queued, changes nothing.
        var echoed = try #require(thread.item("srv-1"))
        echoed.status = .queued
        store.apply(.itemCreated(echoed))
        #expect(thread.queued.count == queuedBefore)
        #expect(thread.items.filter { $0.clientId == id }.count == 1)
    }
}
