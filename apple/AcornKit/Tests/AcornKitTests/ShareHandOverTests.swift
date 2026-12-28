import Testing
import Foundation
@testable import AcornKit
import AcornFixtures

@Suite("Shared items in the outbox")
@MainActor
struct ShareHandOverTests {
    let server = ShakyServer()
    let root = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)

    private func open() async throws -> (AcornStore, ThreadStore) {
        let mode = server.mode
        server.mode = .up
        let store = AcornStore(account: Fixtures.account, transport: server)
        store.outboxDirectory = root.appendingPathComponent(Outbox.folderName)
        store.outbox.backoff.base = 60
        await store.refreshAll()
        let thread = store.thread(for: try #require(store.bot("scout")))
        await thread.loadInitial()
        server.mode = mode
        return (store, thread)
    }

    private func shared(_ share: ShareOutbox, _ thread: ThreadStore, text: String) throws -> ShareItem {
        let stage = try share.stage()
        let file = try stage.add(Data("abc".utf8), name: "a.txt")
        let item = ShareItem(accountId: Fixtures.account.id, chat: GlanceChat(id: thread.botId, isGroup: false, name: "Scout", handle: "scout", role: "", avatars: [], threadId: thread.threadId),
                             text: text, files: [file])
        try share.save(item, from: stage)
        return item
    }

    @Test func waitsInTheChatAndGoesOutOnce() async throws {
        server.mode = .away
        let share = ShareOutbox(space: SharedSpace(root: root.appendingPathComponent("space")))
        var (store, thread) = try await open()
        try thread.post(MessageDraft(text: "first"))
        let item = try shared(share, thread, text: "a note")
        #expect(store.outbox.adopt(item.id, from: share, owner: thread.botId, thread: thread.threadId))
        #expect(share.items().isEmpty)
        #expect(thread.items.suffix(2).map(\.text) == ["first", "a note"])
        #expect(!store.outbox.adopt(item.id, from: share, owner: thread.botId, thread: thread.threadId))
        #expect(store.outbox.messages.count == 2)
        store.stop()

        (store, thread) = try await open()
        let file = try #require(store.outbox.messages.last?.draft.files.first)
        #expect(store.outbox.data(of: file) == Data("abc".utf8))
        server.mode = .up
        await store.outbox.flush()
        #expect(server.texts == ["first", "a note"])
        #expect(server.uploads == 1)
        #expect(server.bodies.last?["clientId"] as? String == item.id)
        #expect(store.outbox.messages.isEmpty)
    }

    @Test func staysWholeWhenTheChatCannotKeepIt() async throws {
        let share = ShareOutbox(space: SharedSpace(root: root.appendingPathComponent("space")))
        let (store, thread) = try await open()
        let item = try shared(share, thread, text: "a note")
        let inTheWay = root.appendingPathComponent(Outbox.folderName).appendingPathComponent(item.id + ".json")
        try FileManager.default.createDirectory(at: inTheWay.appendingPathComponent("x"), withIntermediateDirectories: true)
        #expect(!store.outbox.adopt(item.id, from: share, owner: thread.botId, thread: thread.threadId))
        #expect(store.outbox.messages.isEmpty)
        let kept = try #require(share.items().first)
        let file = try #require(kept.files.first)
        #expect(kept.id == item.id)
        #expect(try Data(contentsOf: share.url(of: file, in: kept.id)) == Data("abc".utf8))
    }

    @Test func leavesWhatIsBeingSent() async throws {
        let share = ShareOutbox(space: SharedSpace(root: root.appendingPathComponent("space")))
        let (store, thread) = try await open()
        let item = try shared(share, thread, text: "busy")
        let claim = try #require(share.claim(item.id))
        #expect(!store.outbox.adopt(item.id, from: share, owner: thread.botId, thread: thread.threadId))
        #expect(share.items().count == 1 && store.outbox.messages.isEmpty)
        claim.release()
    }
}
