import AcornFixtures
@testable import AcornKit
import SwiftUI
import Testing
@testable import AcornUI

extension Stage {
    static func appWithGroup(refuse: Set<String> = []) async -> AppModel {
        let store = AcornStore(account: Fixtures.account, transport: RefusingTransport(paths: refuse))
        await Fixtures.load(store)
        store.apply(.groupUpdated(BotGroup(id: "g1", name: "Trip", memberIds: ["bot_pip", "bot_scout"], threadId: "tg1", createdAt: .now, updatedAt: .now)))
        let app = AppModel(store: store)
        app.selection = .group("g1")
        return app
    }
}

nonisolated struct RefusingTransport: HTTPTransport {
    var paths: Set<String>

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let url = request.url!
        guard paths.contains(where: url.path.hasSuffix) else { return try await FixtureTransport().send(request) }
        return (Data(#"{"error":{"code":"internal","message":"The server is tired."}}"#.utf8),
                HTTPURLResponse(url: url, statusCode: 500, httpVersion: nil, headerFields: nil)!)
    }
}

@MainActor
@Suite("Actions")
struct ActionTests {
    private static func changesTheTestersOwnMac(_ action: AppAction) -> Bool {
        switch action {
        case .copyAnswer, .quickMessage, .readAloud, .toolCalls, .theme, .textLarger, .textSmaller, .textNormal, .feedback, .reconnect: true
        case .palette, .searchMessages, .inbox, .routines, .meetings, .tasks, .files, .pages, .skills, .usage, .connections, .secrets, .settings,
             .addMail, .joinCall, .recordCall, .nextBot, .previousBot, .nextUnread, .back, .forward, .pinChat, .markUnread, .muteChat, .hideChat,
             .renameChat, .duplicateBot, .shareBot, .exportChat, .openWindow, .newBot, .newGroup, .importBot, .focusMessage, .attach, .captureWindow,
             .captureArea, .voice, .dictate, .brain, .moreEffort, .lessEffort, .botSettings, .memory, .openWork, .stop, .sideQuestion, .compact,
             .freshSession, .find, .findNext, .findPrevious, .previousQuestion, .nextQuestion, .reply, .editQueued, .steerQueued, .sendQueuedNow,
             .approve, .allowAlways, .deny, .denyWithNote, .sidebar, .unreadOnly, .details, .lock, .whatsNew, .shortcuts: false
        }
    }

    @Test func whatIsOfferedRuns() async {
        let app = await Stage.appWithGroup()
        app.openSettingsWindow = {}
        for place in [SidebarItem.inbox, .bot("bot_pip"), .group("g1")] {
            for action in AppAction.allCases where !Self.changesTheTestersOwnMac(action) {
                app.selection = place
                guard app.canPerform(action) else { continue }
                #expect(app.perform(action), "\(action.rawValue) at \(place)")
            }
        }
    }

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
        try await until("the refusal is told") { store.lastError != nil }
        #expect(store.lastError?.message == "The server is tired.")
    }

    @Test func onlyABusyChatAsksBeforeItsDelete() async throws {
        let app = await Stage.appWithGroup()
        let store = try #require(app.store), group = try #require(app.currentChat)
        #expect(!app.mustConfirm(group))
        store.apply(.groupStatus(GroupStatusEvent(groupId: "g1", status: GroupStatus(state: .working, botId: "bot_pip"))))
        app.requestDelete(group)
        #expect(app.confirmingDelete?.id == "g1" && store.group("g1") != nil)
    }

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

    @Test func settingsWaitForTheFirstSetup() async {
        let app = await Stage.app()
        app.isOnboarding = true
        #expect(!app.allowsInMenu(.settings, nil) && app.allowsInMenu(.feedback, nil))
        app.isOnboarding = false
        #expect(app.allowsInMenu(.settings, nil) && app.allowsInMenu(.feedback, nil))
        #expect(!app.allowsInMenu(.newBot, nil) && app.allowsInMenu(.newBot, MenuState(app: app)))
    }

    #if os(macOS)
    @Test func detailsWithoutRoomFloatOverTheChat() async {
        let app = await Stage.app()
        app.selection = .bot("bot_pip")
        app.showsSidePanel = true
        app.panelFits = false
        #expect(MenuState(app: app).title(.details) == "Show Details")
        #expect(app.perform(.details))
        #expect(app.floatsDetails && app.botSettings == nil && app.showsSidePanel)
        #expect(MenuState(app: app).title(.details) == "Hide Details")
        #expect(app.perform(.details) && !app.floatsDetails)
    }

    @Test func aChatWindowOpensTheWorkOfItsBot() async {
        let app = await Stage.app()
        app.selection = .bot("bot_pip")
        let window = AppModel(window: "bot_scout", of: app)
        #expect(window.perform(.openWork))
        #expect(window.botSettings?.botId == "bot_scout" && app.botSettings == nil)
    }
    #endif
}
