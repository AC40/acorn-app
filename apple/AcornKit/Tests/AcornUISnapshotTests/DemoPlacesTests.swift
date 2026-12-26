import AcornFixtures
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI

extension DemoTests {
    /// What a fresh app has no other value for, or what is not a place: the
    /// services, the user's own choices, the window, keys that are held, and
    /// the feedback, which is no part of the demo. Counters of commands end in "Token".
    private static let noPlaces: Set<String> = [
        "$observationRegistrar", "credentials", "transport", "accounts", "signInProblem", "store", "parent", "windowChat", "recordings", "meetingPlayer",
        "isOnboarding", "onboarding", "wasUsedBefore", "demoRecorder", "notifier", "system", "makeComputerExecutor", "appleData",
        "chatPrefs", "libraryPrefs", "showsInspector", "showsSidebar", "panelFits", "isWide", "botListOnScreen", "undoHosts",
        "heldLayout", "showsChatNumbers", "questionStep", "composerCaptureKind", "feedbackDraft", "feedbackWindow", "showsFeedback", "showsWhatsNew",
        "openChatWindow", "openPageWindow", "openSettingsWindow", "showMainWindow",
        "composerEscape", "composerHasDraft", "composerSendFromComment",
    ]

    /// The open places by the name of their field, as text.
    private func places(_ app: AppModel) -> [String: String] {
        var all: [String: String] = [:]
        for field in Mirror(reflecting: app).children {
            guard var name = field.label else { continue }
            if name.hasPrefix("_") { name.removeFirst() }
            if !Self.noPlaces.contains(name), !name.hasSuffix("Token") { all[name] = String(describing: field.value) }
        }
        return all
    }

    /// A new sheet that nobody closes here would open over the setup of the
    /// real server. This test knows each field, so it fails for a new one.
    @Test func leavingClosesEveryPlace() async throws {
        let app = AppModel(credentials: InMemoryCredentialStore(), transport: FixtureTransport())
        let fresh = places(app)
        app.startDemo()
        let store = try #require(app.store)
        try await until("the demo is there") { store.hasLoaded && !store.isRefreshing }
        let bot = try #require(store.bot("pip")), id = bot.id

        app.selection = .library(.files)
        app.history.isMoving = true
        app.pageReturn = .inbox
        app.panel = .task(id)
        app.jumpTarget = .init(botId: id, itemId: "i", seq: 1)
        app.filesTarget = FilesTarget(root: .shared, path: "/")
        app.meetingTarget = MeetingTarget(meetingId: "m", atMs: 0)
        app.settingsTarget = SettingsTarget(.voice)
        app.memoryQuery = "tea"
        app.botSettings = .init(botId: id)
        app.showsNewBot = true
        app.showsNewGroup = true
        app.editGroup = .init(groupId: "g")
        app.routineSheet = .detail("r")
        app.meetingSheet = .record
        app.snoozing = SnoozeTarget(notes: ["n"])
        app.duplicatingBot = BotRef(id: id)
        app.sharingBot = BotRef(id: id)
        app.importingBot = BotFilePick()
        app.exportingChat = .bot(bot)
        app.namingSection = .new(chatId: nil)
        app.renamingChat = id
        app.confirmingDelete = .bot(bot)
        app.showsBrainPickerFor = id
        app.shownSkill = SkillRef(name: "s")
        app.addsMailAccount = true
        app.addsConnection = true
        app.showsShortcuts = true
        app.showsCommandPalette = true
        app.paletteMessagesOnly = true
        app.composerStart = ComposerStart(chat: id, kind: .call)
        app.composerQuote = .init(chat: id, quote: MessageQuote(ReplyRef(itemId: "i", seq: 1, author: Author(type: .user), excerpt: "Hi")))
        app.composerTypeAhead = "a"
        app.undo = UndoOffer(text: "Deleted")
        app.notice = .init(text: "Copied", symbol: "checkmark")
        app.phonePage = "p"
        app.phoneMeeting = "m"
        app.phonePath = [.chat(id)]
        app.phoneTab = .settings
        app.phoneSettingsPath = [.voice]
        app.phoneLibraryPath = NavigationPath([LibraryPage.files])
        let open = places(app)
        for (name, empty) in fresh { #expect(open[name] != empty, "\(name) is new: open it here, or say above why it is no place") }

        app.leaveDemo()
        let left = places(app)
        for (name, empty) in fresh where name != "history" { #expect(left[name] == empty, "\(name) is still open") }
        #expect(app.history.back.isEmpty && app.history.forward.isEmpty && !app.history.isMoving)
    }

    @Test func signingOutOfTheLastServerClosesThemToo() throws {
        let app = AppModel(store: Fixtures.store())
        app.duplicatingBot = BotRef(id: "bot_pip")
        app.phoneSettingsPath = [.server]
        try app.signOut(Fixtures.account)
        #expect(app.isOnboarding && app.duplicatingBot == nil && app.phoneSettingsPath.isEmpty && app.selection == .inbox)
    }

    @Test func stopEndsAlsoTheAnswersThatWait() async throws {
        let server = try #require(DemoServer())
        let bots = try AcornJSON.decoder.decode([Bot].self, from: server.answer("GET", "/api/bots", query: [], body: nil))
        let scout = try #require(bots.first { $0.handle == "scout" }), thread = "/api/threads/\(scout.threadId)"
        func items() -> [Item] {
            guard let page = try? server.answer("GET", thread + "/items", query: [], body: nil) else { return [] }
            return (try? AcornJSON.decoder.decode(ItemPage.self, from: page).items) ?? []
        }
        // The first answer is in the middle, and only Stop can end it.
        server.pace = (.zero, .seconds(600))
        var states: [BotState] = []
        server.emit = { if case .botUpdated(let b) = $0 { states.append(b.status.state) } }
        let before = items().count
        for text in ["One", "Two"] { _ = try server.answer("POST", thread + "/messages", query: [], body: Data(#"{"text":"\#(text)"}"#.utf8)) }
        try await until("the first answer has begun") { items().last?.kind == .assistantMessage }
        _ = try server.answer("POST", thread + "/cancel", query: [], body: nil)
        try await until("the bot is quiet") { states.last == .idle }
        #expect(items().count == before + 3 && items().last?.status == .done)

        // The next message gets its answer.
        server.pace = (.zero, .zero)
        _ = try server.answer("POST", thread + "/messages", query: [], body: Data(#"{"text":"Three"}"#.utf8))
        try await until("the bot has answered") { items().count == before + 5 && items().last?.status == .done }
    }
}
