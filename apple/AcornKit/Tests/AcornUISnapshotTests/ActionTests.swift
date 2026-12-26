import AcornFixtures
@testable import AcornKit
import SwiftUI
import Testing
@testable import AcornUI

extension Stage {
    /// Made-up data, a group of two bots (it is open), and answers that fail for the paths that `refuse` names.
    static func appWithGroup(refuse: Set<String> = []) async -> AppModel {
        let store = AcornStore(account: Fixtures.account, transport: RefusingTransport(paths: refuse))
        await Fixtures.load(store)
        store.apply(.groupUpdated(BotGroup(id: "g1", name: "Trip", memberIds: ["bot_pip", "bot_scout"], threadId: "tg1", createdAt: .now, updatedAt: .now)))
        let app = AppModel(store: store)
        app.selection = .group("g1")
        return app
    }
}

/// The fixtures, but requests whose path ends with one of the words fail.
nonisolated struct RefusingTransport: HTTPTransport {
    var paths: Set<String>

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let url = request.url!
        guard paths.contains(where: url.path.hasSuffix) else { return try await FixtureTransport().send(request) }
        return (Data(#"{"error":{"code":"internal","message":"The server is tired."}}"#.utf8),
                HTTPURLResponse(url: url, statusCode: 500, httpVersion: nil, headerFields: nil)!)
    }
}

/// What the menus, the keys and the palette offer, and what happens then.
@MainActor
@Suite("Actions")
struct ActionTests {
    /// These change the clipboard, the settings or the screen of who runs the tests.
    static let reachesOutside: Set<AppAction> = [.copyAnswer, .quickMessage, .readAloud, .toolCalls, .theme, .textLarger, .textSmaller, .textNormal, .feedback, .reconnect]

    /// An item that is not gray does something, wherever the reader is.
    @Test func whatIsOfferedRuns() async {
        let app = await Stage.appWithGroup()
        app.openSettingsWindow = {}
        for place in [SidebarItem.inbox, .bot("bot_pip"), .group("g1")] {
            for action in AppAction.allCases where !Self.reachesOutside.contains(action) {
                app.selection = place
                guard app.canPerform(action) else { continue }
                #expect(app.perform(action), "\(action.rawValue) at \(place)")
            }
        }
    }

    /// A group has no memory, brain or side question of its own.
    @Test func whatOneBotHasIsNotOfferedInAGroup() async {
        let app = await Stage.appWithGroup()
        for action in [AppAction.memory, .openWork, .brain, .moreEffort, .lessEffort, .voice, .sideQuestion, .compact, .freshSession, .duplicateBot, .editQueued, .steerQueued, .sendQueuedNow] {
            #expect(!app.canPerform(action), "\(action.rawValue)")
        }
        for action in [AppAction.focusMessage, .attach, .copyAnswer, .find, .renameChat, .botSettings, .details] {
            #expect(app.canPerform(action), "\(action.rawValue)")
        }
    }

    @Test func aFailedStopIsSaid() async throws {
        let app = await Stage.appWithGroup(refuse: ["/cancel"])
        let store = try #require(app.store)
        store.apply(.groupStatus(GroupStatusEvent(groupId: "g1", status: GroupStatus(state: .working, botId: "bot_pip"))))
        #expect(app.perform(.stop))
        try await eventually { store.lastError != nil }
        #expect(store.lastError?.message == "The server is tired.")
    }

    /// What waits for work asks first; the rest goes at once and can be undone.
    @Test func onlyABusyChatAsksBeforeItsDelete() async throws {
        let app = await Stage.appWithGroup()
        let store = try #require(app.store), group = try #require(app.currentChat)
        #expect(!app.mustConfirm(group))
        store.apply(.groupStatus(GroupStatusEvent(groupId: "g1", status: GroupStatus(state: .working, botId: "bot_pip"))))
        app.requestDelete(group)
        #expect(app.confirmingDelete?.id == "g1" && store.group("g1") != nil)
    }

    /// A chat or a task that is gone is no page of the Bots tab.
    @Test func whatIsGoneLeavesThePathOfThePhone() async throws {
        let app = await Stage.appWithGroup()
        let store = try #require(app.store)
        app.phonePath = [.chat("g1"), .task("gone")]
        app.groupsChanged(to: ["g1"])
        #expect(app.phonePath == [.chat("g1")])
        store.apply(.groupDeleted(id: "g1"))
        app.groupsChanged(to: [])
        #expect(app.phonePath.isEmpty && app.selection == .inbox)
    }

    /// Before the first pairing there are no settings; feedback works always.
    @Test func settingsWaitForTheFirstSetup() async {
        let app = await Stage.app()
        app.isOnboarding = true
        #expect(!app.allowsInMenu(.settings, nil) && app.allowsInMenu(.feedback, nil))
        app.isOnboarding = false
        #expect(app.allowsInMenu(.settings, nil) && app.allowsInMenu(.feedback, nil))
        // No window is in front: only what needs none.
        #expect(!app.allowsInMenu(.newBot, nil) && app.allowsInMenu(.newBot, MenuState(app: app)))
    }

    #if os(macOS)
    /// In a narrow window nothing can stand beside the chat: its settings open.
    @Test func detailsWithoutRoomOpenTheSettings() async {
        let app = await Stage.app()
        app.selection = .bot("bot_pip")
        app.showsSidePanel = true
        app.panelFits = false
        #expect(MenuState(app: app).title(.details) == "Show Details")
        #expect(app.perform(.details))
        #expect(app.botSettings?.botId == "bot_pip" && app.showsSidePanel)
    }

    /// The own window of a bot shows that bot's work, whatever the main window has open.
    @Test func aChatWindowOpensTheWorkOfItsBot() async {
        let app = await Stage.app()
        app.selection = .bot("bot_pip")
        let window = AppModel(window: "bot_scout", of: app)
        #expect(window.perform(.openWork))
        #expect(window.botSettings?.botId == "bot_scout" && app.botSettings == nil)
    }
    #endif

    /// Waits for work that a key press started.
    private func eventually(_ done: () -> Bool) async throws {
        for _ in 0..<200 where !done() { try await Task.sleep(for: .milliseconds(10)) }
        #expect(done())
    }
}
