import Foundation
import Testing
@testable import AcornKit
@testable import AcornUI
import AcornFixtures

/// Answers questions about files with `files`, or refuses them.
nonisolated private struct FilesTransport: HTTPTransport {
    var fails = false

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let url = request.url!
        guard url.path.contains("/files/find") else { return try await FixtureTransport().send(request) }
        let answer = fails ? #"{"error":{"code":"invalid_input","message":"No."}}"# : #"{"files":[]}"#
        return (Data(answer.utf8), HTTPURLResponse(url: url, statusCode: fails ? 400 : 200, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"])!)
    }
}

/// The server's copy of the message, with the thumb up.
nonisolated private struct ReactionsTransport: HTTPTransport {
    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        guard request.url!.path == "/api/items/a1/reactions" else { return try await FixtureTransport().send(request) }
        let json = #"""
        {"id":"a1","threadId":"thr_grp","seq":1,"kind":"assistant_message","author":{"type":"bot","id":"bot_scout"},"createdAt":"2026-12-18T12:00:00Z",
         "status":"done","text":"x","reactions":[{"emoji":"👍","author":{"type":"user"},"createdAt":"2026-12-18T12:00:00Z"}]}
        """#
        return (Data(json.utf8), HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"])!)
    }
}

/// What a click on a link in a thread does.
@MainActor
struct ThreadLinksTests {
    private func opener(fails: Bool = false) async -> (LinkOpener, AppModel, AcornStore) {
        let store = AcornStore(account: Fixtures.account, transport: FilesTransport(fails: fails))
        await store.refreshAll()
        let app = AppModel(store: store), opener = LinkOpener()
        opener.app = app
        opener.store = store
        return (opener, app, store)
    }

    @Test func webLinksAreTheSystems() async {
        let (opener, app, store) = await opener()
        #expect(!opener.open(URL(string: "https://example.com/a.md")!, of: "bot_scout"))
        #expect(!opener.open(URL(string: "mailto:a@example.com")!, of: "bot_scout"))
        withExtendedLifetime((app, store)) {}
    }

    @Test func aBotsNameLeadsToItsChat() async {
        let (opener, app, store) = await opener()
        let bot = store.bots[1]
        app.selection = .inbox
        #expect(opener.open(DeepLink.bot(bot.id).url, of: "bot_scout"))
        #expect(app.selection == .bot(bot.id))
    }

    /// A bot's text may not pair the app with a server.
    @Test func aPairingLinkInATextDoesNothing() async throws {
        let (opener, app, store) = await opener()
        app.selection = .inbox
        let onboarding = app.isOnboarding
        for link in ["acorn://pair?url=https://evil.example&code=123456", "acorn://oauth-done?connection=c", "acorn://nonsense"] {
            #expect(opener.open(URL(string: link)!, of: "bot_scout"), "never to the system, which would hand it to the app")
        }
        #expect(app.selection == .inbox && app.isOnboarding == onboarding && app.onboarding.serverText.isEmpty)
        withExtendedLifetime(store) {}
    }

    @Test func aFileThatIsNotThereIsSaid() async throws {
        let (opener, app, store) = await opener()
        #expect(opener.open(URL(string: "gone-\(UUID().uuidString).md")!, of: "bot_scout"))
        try await until("the notice") { app.notice != nil }
        #expect(app.notice?.text == "That file is not in the bot's folder")
        #expect(store.lastError == nil)
    }

    /// Not to know is not the same as "not there".
    @Test func aFailedLookupIsAnError() async throws {
        let (opener, app, store) = await opener(fails: true)
        #expect(opener.open(URL(string: "notes-\(UUID().uuidString).md")!, of: "bot_scout"))
        try await until("the error") { store.lastError != nil }
        #expect(app.notice == nil)
    }

    /// The files API knows bots only, not the ids of tasks, side questions and groups.
    @Test func filesBelongToTheBotAtWork() throws {
        let bot = Fixtures.bot("scout")
        #expect(ThreadKind.chat.filesOwner(bot) == bot.id)
        var standIn = bot
        standIn.id = "grp"
        let group = ThreadKind.group(BotGroup(id: "grp", name: "Trip", memberIds: ["bot_pip"], threadId: "thr_grp", createdAt: Date(), updatedAt: Date()))
        #expect(group.filesOwner(standIn) == "bot_pip" && group.filesOwner(bot) == bot.id)
        standIn.id = "job"
        #expect(ThreadKind.task(try TaskViewTests.task("job", "running")).filesOwner(standIn) == "bot_pip")
        #expect(ThreadKind.side(SideChat(id: "s", botId: "bot_pip", threadId: "side-1")).filesOwner(standIn) == "bot_pip")
    }

    /// The row's bot is the member that wrote the message, and its own chat
    /// does not have it.
    @Test func aReactionInAGroupIsInTheGroupsThread() async throws {
        let store = AcornStore(account: Fixtures.account, transport: ReactionsTransport())
        let thread = ThreadStore(threadId: "thr_grp", botId: "grp", store: store)
        let item = Item(id: "a1", threadId: "thr_grp", seq: 1, kind: .assistantMessage, author: Author(type: .bot, id: "bot_scout", name: "Scout"),
                        createdAt: Date(), status: .done, text: "Flights are cheap.")
        thread.upsert(item)
        let focus = ThreadFocus()
        focus.thread = thread
        try await focus.toggleReaction("👍", on: item)
        #expect(thread.item("a1")?.hasUserReaction("👍") == true)
        // Not silently nothing for a message that is not there.
        var other = item
        other.id = "a2"
        await #expect(throws: AcornError.self) { try await focus.toggleReaction("👍", on: other) }
        withExtendedLifetime(store) {}
    }
}
