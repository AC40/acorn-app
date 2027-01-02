#if os(macOS)
import AppKit
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI
import AcornFixtures

nonisolated private final class WritesTransport: HTTPTransport, @unchecked Sendable {
    private let lock = NSLock()
    private var _writes: [String] = []
    var writes: [String] { lock.withLock { _writes } }

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        if let method = request.httpMethod, method != "GET" { lock.withLock { _writes.append("\(method) \(request.url!.path)") } }
        if request.url!.path.hasSuffix("/brain/preview") {
            return (Data(#"{"losesContext":true}"#.utf8), HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!)
        }
        return try await FixtureTransport().send(request)
    }
}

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

@MainActor
struct ComposerModelTests {
    private let server = WritesTransport()

    private func model(_ handle: String = "scout", _ kind: ThreadKind = .chat, sendKey: SendKey = .return) async throws -> ComposerModel {
        let store = AcornStore(account: Fixtures.account, transport: server)
        await Fixtures.load(store, threadsFor: [handle])
        store.turnSettings = TurnSettings()
        let bot = try #require(store.bot(handle))
        return ComposerModel(.init(bot: bot, kind: kind, hasVoiceMode: true, sendKey: sendKey, suggests: false),
                             focus: ThreadFocus(), store: store, app: AppModel(store: store))
    }

    private var group: BotGroup {
        BotGroup(id: "grp", name: "Trip", memberIds: [Fixtures.bot("scout").id], threadId: "thr_grp", createdAt: Date(), updatedAt: Date())
    }

    private func type(_ m: ComposerModel, _ text: String) {
        m.text = text
        m.selection = NSRange(location: text.utf16.count, length: 0)
    }

    private func start(_ item: Item, _ m: ComposerModel) {
        var begun = item
        begun.status = .done
        begun.seq = m.thread.lastSeq + 1
        m.store.apply(.itemUpdated(begun))
        m.store.apply(.botStatus(BotStatusEvent(botId: m.bot.id, status: BotStatus(state: .working))))
    }

    @Test func onlyADraftHoldsTheFieldOpen() async throws {
        let m = try await model("fern")
        #expect(!m.holdsTheFieldOpen)
        type(m, "Hi")
        #expect(m.holdsTheFieldOpen)
        type(m, "")
        #expect(!m.holdsTheFieldOpen)
        m.addPaste("A long text")
        #expect(m.holdsTheFieldOpen)
        m.attached.remove(try #require(m.attached.list.first), store: m.store)
        #expect(!m.holdsTheFieldOpen)
        type(m, "Look at the second offer")
        m.send()
        #expect(!m.holdsTheFieldOpen)
    }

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

    @Test func theFilesOfASentMessageStayOnTheDeviceUntilTheyAreUploaded() async throws {
        let m = try await model("fern"), bytes = Data("offer".utf8)
        let file = try #require(m.attached.add(name: "offer.txt", mime: "text/plain", data: bytes, store: m.store))
        m.send()
        #expect(m.attached.isEmpty)
        #expect(m.store.outbox.data(of: file) == bytes)
    }

    @Test func aSwitchThatLosesTheContextAsksFirst() async throws {
        let m = try await model("fern"), other = Brain(kind: .api, provider: "other", model: "m")
        m.propose(other)
        try await until("the question") { m.showsPicker }
        #expect(m.proposedBrain == other)
        #expect(!server.writes.contains { $0.hasSuffix("/brain") })
    }

    @Test(.readsTheSource) func theClipboardIsReachedOnlyThroughTheComposersBoard() throws {
        let direct = try SourceFiles.swift().filter { $0.text.contains("NSPasteboard.general") }.map(\.name)
        #expect(direct.isEmpty, "Use ComposerPasteboard.current: the off-screen checks must not touch the clipboard of the user")
    }

    private func delivery(_ m: ComposerModel, _ key: ComposerKey) -> String? {
        type(m, "more")
        #expect(m.handleKey(key))
        #expect(m.text.isEmpty)
        #expect(m.store.outbox.messages.last?.draft.text == "more")
        return m.store.outbox.messages.last?.deliver
    }

    @Test func optionReturnSteersWhileTheBotWorks() async throws {
        let m = try await model()
        #expect(m.canSteer)
        #expect(delivery(m, ComposerKey(name: .return)) == nil)
        #expect(delivery(m, ComposerKey(name: .return, option: true)) == "steer")
        m.around.sendKey = .commandReturn
        #expect(!m.handleKey(ComposerKey(name: .return, option: true)))
        #expect(delivery(m, ComposerKey(name: .return, option: true, command: true)) == "steer")
    }

    @Test func optionReturnSendsNormallyWhereNothingCanBeSteered() async throws {
        let unable = try await model()
        unable.around.bot.status.canSteer = false
        let idle = try await model("fern")
        let task = try await model("scout", .task(try TaskViewTests.task("t", "running")))
        for m in [unable, idle, task] {
            #expect(!m.canSteer)
            #expect(delivery(m, ComposerKey(name: .return, option: true)) == nil)
        }
        #expect(try await !model("scout", .group(group)).canSteer)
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

    @Test(arguments: [true, false]) func whatIsTypedWhileAnEditIsSavedStays(typesOn: Bool) async throws {
        let slow = SlowQueue()
        let store = AcornStore(account: Fixtures.account, transport: slow)
        await Fixtures.load(store, threadsFor: ["scout"])
        let m = ComposerModel(.init(bot: try #require(store.bot("scout")), kind: .chat, hasVoiceMode: true, sendKey: .return, suggests: false),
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
        #expect(m.stillWorking == "\(m.bot.name) is still working.")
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
        #expect(m.handleKey(up))
        type(m, "second thoughts")
        #expect(!m.handleKey(up))
        #expect(m.text == "second thoughts")
    }

    @Test func aMessageWaitsForWhatWasJustDropped() async throws {
        let m = try await model(), offer = FileManager.default.temporaryDirectory.appendingPathComponent("\(UUID().uuidString).txt")
        try Data("Two offers".utf8).write(to: offer)
        defer { try? FileManager.default.removeItem(at: offer) }
        type(m, "Which one?")
        m.attached.add(dropped: [], store: m.store)
        #expect(m.canSend)
        m.attached.add(dropped: [NSItemProvider(object: offer as NSURL)], store: m.store)
        #expect(!m.canSend)
        try await until("the file is read") { m.attached.reading == 0 }
        #expect(m.canSend && m.attached.list.map(\.name) == [offer.lastPathComponent])
    }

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

    @Test func acornIsOpenedOnlyAfterItHasEnded() async throws {
        let old = Process()
        old.executableURL = URL(fileURLWithPath: "/bin/sleep")
        old.arguments = ["1"]
        try old.run()
        let opener = AppRestart.opener(pid: old.processIdentifier, path: "-p\(old.processIdentifier)", open: "/bin/ps")
        opener.standardOutput = FileHandle.nullDevice
        try opener.run()
        try await until("the opener is done") { !opener.isRunning }
        #expect(!opener.isRunning && opener.terminationStatus == 1)
    }
}
#endif
