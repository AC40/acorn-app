#if os(macOS)
import AppKit
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI
import AcornFixtures

/// The fixtures, with a list of what the app asked the server to do.
nonisolated private final class WritesTransport: HTTPTransport, @unchecked Sendable {
    private let lock = NSLock()
    private var _writes: [String] = []
    var writes: [String] { lock.withLock { _writes } }

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        if let method = request.httpMethod, method != "GET" { lock.withLock { _writes.append("\(method) \(request.url!.path)") } }
        return try await FixtureTransport().send(request)
    }
}

/// Takes a changed queued message only when it is told to.
private actor SlowQueue: HTTPTransport {
    private(set) var isAsked = false
    private var waiting: CheckedContinuation<Item, Never>?

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        guard request.httpMethod == "PATCH" else { return try await FixtureTransport().send(request) }
        let saved = await withCheckedContinuation { waiting = $0; isAsked = true }
        return (try AcornJSON.encoder.encode(saved), HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!)
    }

    func save(as item: Item) {
        waiting?.resume(returning: item)
        waiting = nil
    }
}

/// What the message field does with keys, commands and drafts.
@MainActor
struct ComposerModelTests {
    private let server = WritesTransport()

    /// Scout works, takes words while it works and has one message queued.
    private func model(_ handle: String = "scout", _ kind: ThreadKind = .chat, busyEnter: BusyDelivery = .queue, sendKey: SendKey = .return) async throws -> ComposerModel {
        let store = AcornStore(account: Fixtures.account, transport: server)
        await Fixtures.load(store, threadsFor: [handle])
        store.turnSettings = TurnSettings()
        let bot = try #require(store.bot(handle))
        return ComposerModel(.init(bot: bot, kind: kind, hasVoiceMode: true, busyEnter: busyEnter, sendKey: sendKey, suggests: false),
                             focus: ThreadFocus(), store: store, app: AppModel(store: store))
    }

    private var group: BotGroup {
        BotGroup(id: "grp", name: "Trip", memberIds: [Fixtures.bot("scout").id], threadId: "thr_grp", createdAt: Date(), updatedAt: Date())
    }

    private func type(_ m: ComposerModel, _ text: String) {
        m.text = text
        m.selection = NSRange(location: text.utf16.count, length: 0)
    }

    /// The server starts the message that waits.
    private func start(_ item: Item, _ m: ComposerModel) {
        var begun = item
        begun.status = .done
        begun.seq = m.thread.lastSeq + 1
        m.store.apply(.itemUpdated(begun))
        m.store.apply(.botStatus(BotStatusEvent(botId: m.bot.id, status: BotStatus(state: .working))))
    }

    // MARK: Sending

    @Test func aSentMessageLeavesTheFieldAndStandsInTheThread() async throws {
        let m = try await model("fern")
        type(m, "  Look at the second offer ")
        m.focus.draft.put(replyTo: ReplyRef(itemId: "itm", seq: 1, author: Author(type: .bot, name: "Fern"), excerpt: "Two offers"), quotes: [])
        m.send()
        #expect(m.current.isEmpty)
        #expect(m.focus.draft.replyTo == nil)
        let sent = try #require(m.thread.items.last)
        #expect(sent.isLocal)
        #expect(sent.text == "Look at the second offer")
        guard case .userMessage(let d) = sent.payload else { Issue.record("not a message"); return }
        #expect(d.replyTo?.itemId == "itm")
    }

    @Test func onlyAChatHasASecondWayToSend() async throws {
        var m = try await model(busyEnter: .steer)
        #expect(m.primary == .steer)
        #expect(m.alternate == .queue)
        m = try await model(busyEnter: .queue)
        #expect(m.primary == .queue)
        #expect(m.alternate == .steer)
        m = try await model("scout", .group(group), busyEnter: .steer)
        #expect(m.primary == .queue)
        #expect(m.alternate == nil)
        m = try await model("scout", .task(try TaskViewTests.task("t", "running")))
        #expect(m.primary == .steer)
        #expect(m.alternate == nil)
        // ⌥↩ without a second way is a new line, which the text view makes.
        type(m, "more")
        #expect(!m.handleKey(ComposerKey(name: .return, option: true)))
        #expect(m.text == "more")
    }

    @Test func returnSendsOrMakesALineAsTheSettingSays() async throws {
        let m = try await model("fern", sendKey: .commandReturn)
        type(m, "one")
        #expect(!m.handleKey(ComposerKey(name: .return)))
        #expect(m.text == "one")
        #expect(m.handleKey(ComposerKey(name: .return, command: true)))
        #expect(m.text.isEmpty)
        m.around.sendKey = .return
        type(m, "two")
        #expect(!m.handleKey(ComposerKey(name: .return, shift: true)))
        #expect(m.handleKey(ComposerKey(name: .return)))
        #expect(m.thread.items.suffix(2).map(\.text) == ["one", "two"])
    }

    @Test func theButtonStopsWhileTheBotWorksAndTheFieldIsEmpty() async throws {
        let m = try await model()
        #expect(m.mainAction == .stop)
        type(m, "wait")
        #expect(m.mainAction == .send)
        let idle = try await model("fern")
        #expect(idle.mainAction == .call)
        idle.around.hasVoiceMode = false
        #expect(idle.mainAction == .send)
    }

    // MARK: Commands

    @Test func wordsAfterACommandThatTakesNoneStayInTheField() async throws {
        let m = try await model()
        type(m, "/stop and look at the other one")
        m.send()
        #expect(m.text == "and look at the other one")
        try await until("the turn was stopped") { server.writes.contains { $0.hasSuffix("/cancel") } }
    }

    @Test func aRefusedCommandStaysInTheField() async throws {
        let inGroup = try await model("scout", .group(group))
        type(inGroup, "/routine every morning")
        inGroup.send()
        #expect(inGroup.text == "/routine every morning")
        #expect(inGroup.error?.message == "/routine works in a bot's own chat, not in a group.")

        let chat = try await model()
        type(chat, "/effort purple")
        chat.send()
        #expect(chat.text == "/effort purple")
        #expect(chat.error?.message.hasPrefix("No level named “purple”") == true)
    }

    @Test func aCommandOfTheAgentIsSentToIt() async throws {
        let m = try await model("fern")
        type(m, "/review 12")
        m.send()
        #expect(m.text.isEmpty)
        #expect(m.thread.items.last?.text == "/review 12")
    }

    @Test func aChosenMentionIsKeptUntilItsWordIsDeleted() async throws {
        let m = try await model("fern")
        type(m, "Ask @pi")
        let menu = try #require(m.menu)
        #expect(m.chosen(in: menu)?.title == "Pip")
        #expect(m.handleKey(ComposerKey(name: .tab)))
        #expect(m.mentions.map(\.label) == ["Pip"])
        let before = m.text
        type(m, "Ask")
        m.textChanged(from: before, to: m.text)
        #expect(m.mentions.isEmpty)
    }

    @Test func escapeClosesTheMenuUntilAnotherWordIsTyped() async throws {
        let m = try await model("fern")
        type(m, "/re")
        #expect(m.menu != nil)
        #expect(m.handleKey(ComposerKey(name: .escape)))
        #expect(m.menu == nil)
        type(m, "")
        m.triggerChanged()
        type(m, "/re")
        #expect(m.menu != nil)
    }

    // MARK: Editing a queued message

    @Test func theDraftComesBackAfterAnEdit() async throws {
        let m = try await model()
        let waiting = try #require(m.thread.queued.last)
        type(m, "my draft")
        m.beginEdit(waiting)
        #expect(m.text == waiting.text)
        #expect(m.handleKey(ComposerKey(name: .escape)))
        #expect(m.edit == nil)
        #expect(m.text == "my draft")
    }

    /// A slow server: what is typed after Return is not thrown away with the edit.
    @Test(arguments: [true, false]) func whatIsTypedWhileAnEditIsSavedStays(typesOn: Bool) async throws {
        let slow = SlowQueue()
        let store = AcornStore(account: Fixtures.account, transport: slow)
        await Fixtures.load(store, threadsFor: ["scout"])
        let m = ComposerModel(.init(bot: try #require(store.bot("scout")), kind: .chat, hasVoiceMode: true, busyEnter: .queue, sendKey: .return, suggests: false),
                              focus: ThreadFocus(), store: store, app: AppModel(store: store))
        var waiting = try #require(m.thread.queued.last)
        type(m, "my draft")
        m.beginEdit(waiting)
        type(m, "my change")
        m.send()
        try await until("the change is on its way") { await slow.isAsked }
        if typesOn { type(m, "my change, and more") }
        waiting.text = "my change"
        waiting.seq = m.thread.lastSeq + 1
        await slow.save(as: waiting)
        try await until("the change is saved") { m.edit == nil || m.thread.queued.last?.seq == waiting.seq }
        #expect((m.edit != nil) == typesOn)
        #expect(m.text == (typesOn ? "my change, and more" : "my draft"))
    }

    /// The bot starts the message while the user changes it: nothing typed is lost.
    @Test func anEditThatComesTooLateKeepsTheChangeAndTheDraft() async throws {
        let m = try await model()
        let waiting = try #require(m.thread.queued.last)
        type(m, "my draft")
        m.beginEdit(waiting)
        type(m, "my change")
        start(waiting, m)
        m.queueChanged()
        #expect(m.edit == nil)
        #expect(m.text.contains("my change"))
        #expect(m.text.contains("my draft"))
        #expect(m.error?.code == "not_queued")
    }

    /// The same while another chat is open: the field finds out when it comes back.
    @Test func anEditThatCameTooLateInTheBackgroundKeepsBothToo() async throws {
        let m = try await model()
        let waiting = try #require(m.thread.queued.last)
        type(m, "my draft")
        m.beginEdit(waiting)
        type(m, "my change")
        m.keepDraft()
        start(waiting, m)
        let again = ComposerModel(m.around, focus: ThreadFocus(), store: m.store, app: m.app)
        again.takeDraft()
        #expect(again.edit == nil)
        #expect(again.text.contains("my change"))
        #expect(again.text.contains("my draft"))
    }

    /// Nothing was typed in either: the next visit does not say it again.
    @Test func anEmptyEditThatCameTooLateIsOver() async throws {
        let m = try await model()
        let waiting = try #require(m.thread.queued.last)
        m.beginEdit(waiting)
        type(m, "")
        m.keepDraft()
        start(waiting, m)
        let again = ComposerModel(m.around, focus: ThreadFocus(), store: m.store, app: m.app)
        again.takeDraft()
        #expect(again.error?.code == "not_queued")
        let later = ComposerModel(m.around, focus: ThreadFocus(), store: m.store, app: m.app)
        later.takeDraft()
        #expect(later.error == nil)
    }

    // MARK: Keys

    @Test func escapeClosesOneThingAtATimeAndThenAsksBeforeItStops() async throws {
        let m = try await model()
        m.beginEdit(try #require(m.thread.queued.last))
        #expect(m.escape())
        #expect(m.edit == nil)
        m.focus.draft.put(replyTo: ReplyRef(itemId: "itm", seq: 1, author: Author(type: .bot, name: "Scout"), excerpt: "Three units"), quotes: [])
        #expect(m.escape())
        #expect(m.focus.draft.replyTo == nil)
        #expect(m.escapeArmed == nil)
        #expect(m.escape())
        #expect(m.escapeArmed != nil)
        #expect(!server.writes.contains { $0.hasSuffix("/cancel") })
        #expect(m.escape())
        #expect(m.escapeArmed == nil)
        try await until("the turn was stopped") { server.writes.contains { $0.hasSuffix("/cancel") } }

        #expect(try await !model("fern").escape())
    }

    @Test func upWalksThroughTheSentMessagesAndDownComesBack() async throws {
        let m = try await model("fern")
        for text in ["first", "second"] {
            type(m, text)
            m.send()
        }
        let up = ComposerKey(name: .up), down = ComposerKey(name: .down)
        #expect(m.handleKey(up))
        #expect(m.text == "second")
        #expect(m.handleKey(up))
        #expect(m.text == "first")
        #expect(m.handleKey(down))
        #expect(m.text == "second")
        #expect(m.handleKey(down))
        #expect(m.text.isEmpty)
        // Changed, it is a new message: the arrows move the cursor again.
        #expect(m.handleKey(up))
        type(m, "second thoughts")
        #expect(!m.handleKey(up))
        #expect(m.text == "second thoughts")
    }

    /// A chat asks for the keyboard before its field is in the window.
    @Test func theFieldTakesTheKeyboardWhenItEntersTheWindow() async throws {
        let editor = ComposerEditor()
        editor.focus()
        let field = ComposerTextView(text: .constant("hello"), selection: .constant(NSRange()), editor: editor, onKey: { _ in false },
                                     onFiles: { _ in }, onImage: { _ in }, onLongText: { _ in })
        let window = NSWindow(contentRect: NSRect(x: -20000, y: -20000, width: 200, height: 100), styleMask: [.borderless], backing: .buffered, defer: true)
        window.isReleasedWhenClosed = false
        window.contentView = NSHostingView(rootView: field)
        window.contentView?.layoutSubtreeIfNeeded()
        try await until("the field has the keyboard") { window.firstResponder is ComposerNSTextView }
    }

    // MARK: Reopen

    /// Opened too early, macOS only brings the app that is ending to the front.
    @Test func acornIsOpenedOnlyAfterItHasEnded() async throws {
        let old = Process()
        old.executableURL = URL(fileURLWithPath: "/bin/sleep")
        old.arguments = ["1"]
        try old.run()
        // `ps` in the place of `open`: it fails when the old process is gone.
        let opener = ScreenGrab.opener(pid: old.processIdentifier, path: "-p\(old.processIdentifier)", open: "/bin/ps")
        opener.standardOutput = FileHandle.nullDevice
        try opener.run()
        try await until("the opener is done") { !opener.isRunning }
        #expect(!opener.isRunning && opener.terminationStatus == 1)
    }
}
#endif
