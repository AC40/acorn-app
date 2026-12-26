import Testing
import Foundation
@testable import AcornKit
import AcornFixtures

@Suite("Queued messages")
@MainActor
struct QueueTests {
    private func waiting(_ id: String, thread: String, seq: Int) -> Item {
        Item(id: id, threadId: thread, seq: seq, kind: .userMessage, author: Author(type: .user, name: "You"), createdAt: Date(),
             status: .queued, text: id, data: try? JSONValue(encoding: UserMessageData()))
    }

    private func setStatus(_ store: AcornStore, _ bot: Bot, _ change: (inout BotStatus) -> Void) {
        var status = store.bot(bot.id)?.status ?? bot.status
        change(&status)
        store.apply(.botStatus(BotStatusEvent(botId: bot.id, status: status)))
    }

    /// The list follows the server's queue; messages it does not know yet
    /// (just sent) come last, in thread order.
    @Test func queuedFollowsTheServersOrder() async throws {
        let store = Fixtures.store()
        await Fixtures.load(store, threadsFor: ["scout"])
        let bot = try #require(store.bot("scout"))
        let thread = store.thread(for: bot)
        let base = thread.lastSeq
        for (n, id) in ["q-a", "q-b", "q-c"].enumerated() { store.apply(.itemCreated(waiting(id, thread: bot.threadId, seq: base + 1 + n))) }
        let others = thread.queued.map(\.id).filter { !$0.hasPrefix("q-") }
        setStatus(store, bot) { $0.queue = [] }
        #expect(Array(thread.queued.map(\.id).suffix(3)) == ["q-a", "q-b", "q-c"])

        setStatus(store, bot) { $0.queue = ["q-c", "q-a"] }
        #expect(thread.queued.map(\.id) == ["q-c", "q-a"] + others + ["q-b"])
    }

    /// A waiting message moves to the end of the thread when its turn
    /// starts (the server gives it a new seq).
    @Test func messageMovesWhenItsSeqChanges() async throws {
        let store = Fixtures.store()
        await Fixtures.load(store, threadsFor: ["scout"])
        let bot = try #require(store.bot("scout"))
        let thread = store.thread(for: bot)
        let base = thread.lastSeq
        store.apply(.itemCreated(waiting("q-a", thread: bot.threadId, seq: base + 1)))
        store.apply(.itemCreated(waiting("q-b", thread: bot.threadId, seq: base + 2)))
        #expect(thread.items.last?.id == "q-b")

        var started = waiting("q-a", thread: bot.threadId, seq: base + 3)
        started.status = .done
        store.apply(.itemUpdated(started))
        #expect(thread.items.last?.id == "q-a")
        #expect(thread.items.filter { $0.id == "q-a" }.count == 1)
        #expect(!thread.queued.contains { $0.id == "q-a" })
    }

    @Test func enterChoices() {
        #expect(BusyDelivery.queue.alternate(canSteer: true) == .steer)
        #expect(BusyDelivery.queue.alternate(canSteer: false) == .now)
        #expect(BusyDelivery.steer.alternate(canSteer: true) == .queue)
        #expect(BusyDelivery.now.alternate(canSteer: false) == .queue)
        #expect(BusyDelivery.steer.effective(canSteer: false) == .queue)
        #expect(BusyDelivery.steer.effective(canSteer: true) == .steer)
        #expect(BusyDelivery.now.effective(canSteer: false) == .now)
    }

    /// A steer the running turn took shows in the thread at once; one it
    /// could not take waits in the queue.
    @Test(arguments: [("done", false), ("queued", true)])
    func steeredMessage(status: String, waits: Bool) async throws {
        let store = AcornStore(account: Fixtures.account, transport: QueuedEchoTransport(id: "srv-steer", status: status))
        await store.refreshAll()
        let bot = try #require(store.bots.first)
        setStatus(store, bot) {
            $0.state = .working
            $0.canSteer = true
        }
        let thread = store.thread(for: bot)
        await thread.loadInitial()
        let id = try thread.post(MessageDraft(text: "also this"), deliver: .steer).id
        await store.outbox.flush()
        #expect(thread.item("srv-steer")?.text == "steer")
        #expect(thread.queued.contains { $0.id == "srv-steer" } == waits)
        #expect(thread.items.filter { $0.clientId == id }.count == 1)
    }

    /// Once the bot has worked for a while a message is answered beside the
    /// work: it goes into the thread, not into the queue for a moment.
    @Test func messageToAFreeChatDoesNotQueue() async throws {
        let store = AcornStore(account: Fixtures.account, transport: QueuedEchoTransport(id: "srv-steer"))
        await store.refreshAll()
        let bot = try #require(store.bots.first)
        setStatus(store, bot) {
            $0.state = .working
            $0.free = true
        }
        let thread = store.thread(for: bot)
        await thread.loadInitial()
        let id = try thread.post(MessageDraft(text: "how far?")).id
        #expect(thread.queued.isEmpty)
        await store.outbox.flush()
        #expect(thread.queued.isEmpty)
        #expect(thread.items.contains { $0.clientId == id })
    }

    @Test func statusListsAnswersBesideTheWork() throws {
        let json = #"{"state":"working","detail":null,"queueLength":0,"currentTurnId":"t1","free":true,"answers":[{"turnId":"t2","state":"thinking","detail":"Reads","doing":"reading"}]}"#
        let status = try AcornJSON.decoder.decode(BotStatus.self, from: Data(json.utf8))
        #expect(status.free && status.answers.count == 1)
        #expect(status.answers[0].status == BotStatus(state: .thinking, detail: "Reads", currentTurnId: "t2", doing: .reading))
        let old = try AcornJSON.decoder.decode(BotStatus.self, from: Data(#"{"state":"idle"}"#.utf8))
        #expect(!old.free && old.answers.isEmpty)
    }

    /// Queue is the default and sends no `deliver`.
    @Test func queueSendsNoDeliver() async throws {
        let store = AcornStore(account: Fixtures.account, transport: QueuedEchoTransport(id: "srv-steer"))
        await store.refreshAll()
        let bot = try #require(store.bots.first)
        setStatus(store, bot) { $0.state = .working }
        let thread = store.thread(for: bot)
        await thread.loadInitial()
        try thread.post(MessageDraft(text: "later"))
        await store.outbox.flush()
        #expect(thread.item("srv-steer")?.text == "")
        #expect(thread.queued.contains { $0.id == "srv-steer" })
    }
}
