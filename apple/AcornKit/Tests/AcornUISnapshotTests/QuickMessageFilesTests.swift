#if os(macOS)
import AcornFixtures
import AppKit
import SwiftUI
import Testing
import UniformTypeIdentifiers
@testable import AcornKit
@testable import AcornUI

nonisolated final class QuickServer: HTTPTransport, @unchecked Sendable {
    private let picture: Data
    private let lock = NSLock()
    private var _messages: [SendMessageRequest] = []
    private var _uploads = 0
    var messages: [SendMessageRequest] { lock.withLock { _messages } }
    var uploads: Int { lock.withLock { _uploads } }

    init(picture: Data = Data()) { self.picture = picture }

    private func answer(_ request: URLRequest, _ data: Data) -> (Data, HTTPURLResponse) {
        (data, HTTPURLResponse(url: request.url!, statusCode: 200, httpVersion: nil, headerFields: nil)!)
    }

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let url = request.url!, body = request.httpBody ?? Data()
        if url.path.hasPrefix("/api/uploads/") { return answer(request, picture) }
        if request.httpMethod == "POST", url.path == "/api/uploads" {
            lock.withLock { _uploads += 1 }
            let head = String(decoding: body.prefix(600), as: UTF8.self)
            let name = head.firstMatch(of: /filename="([^"]*)"/).map { String($0.1) } ?? "file"
            let mime = head.firstMatch(of: /Content-Type: ([^\r\n]+)/).map { String($0.1) } ?? "application/octet-stream"
            let id = UUID().uuidString
            return answer(request, try AcornJSON.encoder.encode(AttachmentRef(id: id, name: name, mimeType: mime, size: body.count, url: "/api/uploads/\(id)")))
        }
        guard request.httpMethod == "POST", url.path.hasSuffix("/messages") else { return try await FixtureTransport().send(request) }
        let sent = try AcornJSON.decoder.decode(SendMessageRequest.self, from: body)
        lock.withLock { _messages.append(sent) }
        let data = UserMessageData(attachments: sent.attachments ?? [], clientId: sent.clientId)
        let item = Item(id: "mine", threadId: url.pathComponents[3], seq: 9000, kind: .userMessage, author: Author(type: .user), createdAt: Date(),
                        status: .done, text: sent.text, data: try JSONValue(encoding: data))
        return answer(request, try AcornJSON.encoder.encode(item))
    }
}

@MainActor
enum QuickStage {
    static func message() -> QuickMessage {
        let name = "quick-files-\(UUID().uuidString)", defaults = UserDefaults(suiteName: name)!
        defaults.removePersistentDomain(forName: name)
        return QuickMessage(defaults: defaults)
    }

    static func store(_ server: QuickServer) async -> AcornStore {
        let store = AcornStore(account: Fixtures.account, transport: server)
        await Fixtures.load(store)
        return store
    }

    static func view(_ message: QuickMessage, _ app: AppModel) -> some View {
        QuickMessageView(message: message, isVisible: { false }, takeKeys: {}, close: {}, reshaped: {}).environment(app)
    }

    static func picture(_ top: CGColor = CGColor(red: 0.95, green: 0.72, blue: 0.42, alpha: 1), width: Int = 240, height: Int = 160) throws -> Data {
        let c = try #require(CGContext(data: nil, width: width, height: height, bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpace(name: CGColorSpace.sRGB)!,
                                       bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue))
        c.setFillColor(top)
        c.fill(CGRect(x: 0, y: 0, width: width, height: height))
        c.setFillColor(CGColor(red: 0.25, green: 0.42, blue: 0.36, alpha: 1))
        c.fill(CGRect(x: 0, y: 0, width: width, height: height / 3))
        let image = try #require(c.makeImage())
        return try #require(ImageMarkup.encode(image, jpeg: false))
    }
}

private final class FakeDrop: NSObject, NSDraggingInfo {
    let draggingPasteboard: NSPasteboard
    init(_ board: NSPasteboard) { draggingPasteboard = board }
    var draggingDestinationWindow: NSWindow? { nil }
    var draggingSourceOperationMask: NSDragOperation { .copy }
    var draggingLocation: NSPoint { .zero }
    var draggedImageLocation: NSPoint { .zero }
    var draggedImage: NSImage? { nil }
    var draggingSource: Any? { nil }
    var draggingSequenceNumber: Int { 1 }
    func slideDraggedImage(to screenPoint: NSPoint) {}
    var draggingFormation: NSDraggingFormation = .default
    var animatesToDestination = false
    var numberOfValidItemsForDrop = 1
    func enumerateDraggingItems(options enumOpts: NSDraggingItemEnumerationOptions, for view: NSView?, classes: [AnyClass],
                                searchOptions: [NSPasteboard.ReadingOptionKey: Any], using block: (NSDraggingItem, Int, UnsafeMutablePointer<ObjCBool>) -> Void) {}
    var springLoadingHighlight: NSSpringLoadingHighlight { .none }
    func resetSpringLoading() {}
}

@Suite("Files in the quick message", .serialized)
@MainActor
struct QuickMessageFilesTests {
    private struct Desk {
        var message: QuickMessage
        var store: AcornStore
        var server: QuickServer
        var window: NSWindow
        var field: ComposerNSTextView
    }

    private func textView(in view: NSView) -> ComposerNSTextView? {
        (view as? ComposerNSTextView) ?? view.subviews.lazy.compactMap { textView(in: $0) }.first
    }

    private func desk() async throws -> Desk {
        let server = QuickServer(), store = await QuickStage.store(server), message = QuickStage.message()
        let window = NSWindow(contentRect: NSRect(origin: NSPoint(x: -20000, y: -20000), size: QuickPanel.size), styleMask: [.borderless], backing: .buffered, defer: true)
        window.isReleasedWhenClosed = false
        let content = NSHostingView(rootView: QuickStage.view(message, AppModel(store: store)))
        window.contentView = content
        content.layoutSubtreeIfNeeded()
        try await until("the field is there") { textView(in: content) != nil }
        return Desk(message: message, store: store, server: server, window: window, field: try #require(textView(in: content)))
    }

    private func board(_ fill: (NSPasteboard) -> Void) -> NSPasteboard {
        let board = NSPasteboard(name: NSPasteboard.Name(UUID().uuidString))
        board.clearContents()
        fill(board)
        return board
    }

    private func paste(into field: ComposerNSTextView, _ fill: (NSPasteboard) -> Void) {
        let before = ComposerPasteboard.current, own = board(fill)
        ComposerPasteboard.current = own
        defer {
            ComposerPasteboard.current = before
            own.releaseGlobally()
        }
        field.paste(nil)
    }

    private func file(_ name: String, _ text: String = "Two offers") throws -> URL {
        let folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let url = folder.appendingPathComponent(name)
        try Data(text.utf8).write(to: url)
        return url
    }

    private func remove(_ file: URL) { try? FileManager.default.removeItem(at: file.deletingLastPathComponent()) }

    @Test func aPastedPictureIsAttached() async throws {
        let d = try await desk(), png = try QuickStage.picture()
        #expect(d.field.accessibilityIdentifier() == "quick.text")
        paste(into: d.field) { $0.setData(png, forType: .png) }
        #expect(d.message.attached.list.map(\.name) == ["Pasted Image.png"])
        #expect(d.message.text.isEmpty && d.message.canSend(in: d.store))
        paste(into: d.field) {
            $0.setString("https://example.com/oak.png", forType: .string)
            $0.setData(png, forType: .png)
        }
        #expect(d.message.attached.list.count == 2 && d.message.text.isEmpty, "a picture from a browser brings its address")
    }

    @Test func aPastedFileIsAttached() async throws {
        let d = try await desk(), offer = try file("Offer.txt")
        defer { remove(offer) }
        paste(into: d.field) { _ = $0.writeObjects([offer as NSURL]) }
        #expect(d.message.attached.reading == 1 && !d.message.canSend(in: d.store))
        try await until("the file is read") { d.message.attached.reading == 0 }
        #expect(d.message.attached.list.map(\.name) == ["Offer.txt"] && d.message.text.isEmpty)
    }

    @Test func pastedTextStaysText() async throws {
        let d = try await desk(), png = try QuickStage.picture()
        paste(into: d.field) { $0.setString("Look at ", forType: .string) }
        paste(into: d.field) {
            $0.setString("the second offer", forType: .string)
            $0.setData(png, forType: .png)
        }
        #expect(d.message.text == "Look at the second offer" && d.message.attached.isEmpty)
    }

    @Test func aLongPasteIsAFileThatCanGoBack() async throws {
        let d = try await desk(), long = String(repeating: "word ", count: 1000)
        d.message.text = "Read: "
        d.message.selection = NSRange(location: 6, length: 0)
        paste(into: d.field) { $0.setString(long, forType: .string) }
        let pasted = try #require(d.message.attached.list.first)
        #expect(pasted.pasted == true && d.message.text == "Read: ")
        d.message.putBack(pasted, in: d.store)
        #expect(d.message.text == "Read: " + long && d.message.attached.isEmpty)
    }

    @Test func picturesAndFilesCanBeDropped() async throws {
        let d = try await desk(), png = try QuickStage.picture(), offer = try file("Offer.txt")
        defer { remove(offer) }
        let picture = NSItemProvider()
        picture.suggestedName = "Oak"
        picture.registerDataRepresentation(forTypeIdentifier: UTType.png.identifier, visibility: .all) { done in
            done(png, nil)
            return nil
        }
        d.message.attach(dropped: [NSItemProvider(object: offer as NSURL), picture], in: d.store)
        try await until("both are read") { d.message.attached.list.count == 2 }
        #expect(Set(d.message.attached.list.map(\.name)) == ["Offer.txt", "Oak.png"])
    }

    @Test func aMessageWaitsForWhatWasJustDropped() async throws {
        let store = await QuickStage.store(QuickServer()), q = QuickStage.message(), offer = try file("Offer.txt"), plan = try file("Plan.txt")
        defer {
            remove(offer)
            remove(plan)
        }
        q.text = "Which one?"
        q.attach(dropped: [NSItemProvider(object: offer as NSURL), NSItemProvider(object: plan as NSURL)], in: store)
        #expect(!q.canSend(in: store))
        q.send(store)
        #expect(q.sent == nil && q.text == "Which one?")
        try await until("both are read") { q.attached.reading == 0 }
        q.send(store)
        #expect(Set(q.sent?.draft.files.map(\.name) ?? []) == ["Offer.txt", "Plan.txt"])
    }

    @Test func aPictureDroppedOnTheFieldIsAttached() async throws {
        let d = try await desk(), png = try QuickStage.picture()
        let own = board { $0.setData(png, forType: .png) }
        defer { own.releaseGlobally() }
        let drop = FakeDrop(own)
        #expect(d.field.draggingEntered(drop) == .copy && d.message.dropOnField)
        #expect(d.field.performDragOperation(drop))
        #expect(!d.message.dropOnField && d.message.attached.list.count == 1)
    }

    @Test func aPictureAloneIsSent() async throws {
        let server = QuickServer(), store = await QuickStage.store(server), q = QuickStage.message()
        #expect(!q.canSend(in: store))
        q.attach(picture: try QuickStage.picture(), in: store)
        q.send(store)
        #expect(q.attached.isEmpty && q.text.isEmpty && q.error == nil)
        #expect(q.sentFiles(in: store).map(\.name) == ["Pasted Image.png"])
        await store.outbox.flush()
        let sent = try #require(server.messages.first)
        #expect(server.messages.count == 1 && sent.text.isEmpty && sent.attachments?.map(\.name) == ["Pasted Image.png"])
        #expect(q.item(in: store)?.id == "mine" && q.sentFiles(in: store).first?.url.hasPrefix("/api/uploads/") == true)
    }

    @Test func aPictureOfTheScreenStaysHereUntilReturn() async throws {
        ScreenGrab.previewAllowed = true
        defer { ScreenGrab.previewAllowed = nil }
        let server = QuickServer(), store = await QuickStage.store(server), q = QuickStage.message(), png = try QuickStage.picture()
        q.attachDisplay(in: store) { png }
        #expect(q.attached.reading == 1 && !q.canSend(in: store))
        try await until("the picture is there") { q.attached.reading == 0 }
        let file = try #require(q.attached.list.first)
        #expect(file.name.hasPrefix("Screenshot ") && file.isImage && q.attached.uploading.isEmpty)
        try await Task.sleep(for: .milliseconds(100))
        #expect(server.uploads == 0 && store.outbox.ref(of: file) == nil)
        q.attached.remove(file, store: store)
        #expect(store.outbox.data(of: file) == nil && !q.canSend(in: store))
        q.attachDisplay(in: store) { png }
        try await until("the picture is there again") { !q.attached.isEmpty }
        q.send(store)
        try await until("the picture is sent") { !server.messages.isEmpty }
        #expect(server.uploads == 1)
        #expect(server.messages.first?.attachments?.count == 1)
    }

    @Test func aMissingPermissionIsExplained() async throws {
        defer { ScreenGrab.previewAllowed = nil }
        let store = await QuickStage.store(QuickServer()), q = QuickStage.message()
        var taken = 0
        ScreenGrab.previewAllowed = false
        q.attachDisplay(in: store) { taken += 1; return Data() }
        #expect(q.needsScreenAccess && taken == 0 && !q.attached.isInUse)
        q.open()
        #expect(q.needsScreenAccess)
        ScreenGrab.previewAllowed = true
        q.open()
        #expect(!q.needsScreenAccess)
        q.attachDisplay(in: store) { throw AcornError(code: "capture", message: "No picture") }
        try await until("the error is there") { q.error != nil }
        #expect(q.error?.message == "No picture" && q.attached.isEmpty)
    }

    @Test func theKeyForTheScreenIsFree() {
        #expect(AppAction.allCases.allSatisfy { $0.defaultCombo != QuickMessageBody.displayKey })
        #expect(!CustomShortcuts.reserved.contains(QuickMessageBody.displayKey))
    }

    @Test func thePictureLeavesOutTheWindowAndWhatHangsOnIt() {
        let panel = CoveringWindow(id: 1, layer: 3, frame: CGRect(x: 400, y: 200, width: 680, height: 620))
        let tooltip = CoveringWindow(id: 2, layer: 25, frame: CGRect(x: 900, y: 260, width: 120, height: 20))
        let main = CoveringWindow(id: 3, layer: 0, frame: CGRect(x: 300, y: 100, width: 1000, height: 800))
        let menuBarItem = CoveringWindow(id: 4, layer: 25, frame: CGRect(x: 1200, y: 0, width: 30, height: 24))
        #expect(CoveringWindow.belonging(to: [1], in: [panel, tooltip, main, menuBarItem]) == [1, 2])
        #expect(CoveringWindow.belonging(to: [], in: [panel]).isEmpty && CoveringWindow.belonging(to: [9], in: [panel]).isEmpty)
    }

    @Test func theDisplayUnderThePointerIsChosen() {
        let screens = [NSRect(x: 0, y: 0, width: 1512, height: 982), NSRect(x: 1512, y: -98, width: 1920, height: 1080), NSRect(x: -1080, y: 0, width: 1080, height: 1920)]
        #expect(NSScreen.index(of: NSPoint(x: 700, y: 400), in: screens) == 0)
        #expect(NSScreen.index(of: NSPoint(x: 1512, y: 400), in: screens) == 1)
        #expect(NSScreen.index(of: NSPoint(x: -5, y: 1900), in: screens) == 2)
        #expect(NSScreen.index(of: NSPoint(x: 700, y: 982), in: screens) == 0, "the top edge of a display belongs to it")
        #expect(NSScreen.index(of: NSPoint(x: 9000, y: 0), in: screens) == nil)
        let pixels = ScreenGrab.pixels(of: CGSize(width: 1512, height: 982), scale: 2)
        #expect(pixels.width == 3024 && pixels.height == 1964)
    }

    @Test func aFileThatIsStillReadHoldsTheMessage() async throws {
        let store = await QuickStage.store(QuickServer()), q = QuickStage.message(), offer = try file("Offer.txt")
        defer { remove(offer) }
        q.text = "Which one?"
        q.attach([offer], in: store)
        q.send(store)
        #expect(q.sent == nil && q.text == "Which one?")
        try await until("the file is read") { q.attached.reading == 0 }
        q.send(store)
        #expect(q.sent?.draft.text == "Which one?" && q.sent?.draft.files.count == 1)
    }

    @Test func aMessageThatCannotBeKeptStaysInTheField() async throws {
        let store = await QuickStage.store(QuickServer()), q = QuickStage.message(), files = FileManager.default
        q.text = "Which one?"
        q.attach(picture: try QuickStage.picture(), in: store)
        let folder = store.outbox.directory.path
        try files.setAttributes([.posixPermissions: 0o500], ofItemAtPath: folder)
        defer { try? files.setAttributes([.posixPermissions: 0o700], ofItemAtPath: folder) }
        q.send(store)
        #expect(q.error != nil && q.sent == nil)
        #expect(q.text == "Which one?" && q.attached.list.count == 1)
    }

    @Test func filesOutliveTheWindow() async throws {
        let d = try await desk()
        d.message.attach(picture: try QuickStage.picture(), in: d.store)
        d.window.contentView = nil
        d.message.open()
        let again = NSHostingView(rootView: QuickStage.view(d.message, AppModel(store: d.store)))
        d.window.contentView = again
        again.layoutSubtreeIfNeeded()
        try await until("the field is there again") { textView(in: again) != nil }
        #expect(d.message.attached.list.count == 1 && d.message.canSend(in: d.store))
    }

    @Test func aNameWithAPictureIsEnough() async throws {
        let store = await QuickStage.store(QuickServer()), q = QuickStage.message(), bot = try #require(store.bots.last)
        #expect(QuickMessage.addressee("@\(bot.handle)", bots: store.bots) == nil)
        q.text = "@\(bot.handle)"
        q.attach(picture: try QuickStage.picture(), in: store)
        q.send(store)
        #expect(q.sent?.ownerId == bot.id && q.sent?.draft.text.isEmpty == true && q.sent?.draft.files.count == 1)
        #expect(q.bot(in: store)?.id == bot.id)
        q.text = "@\(bot.handle) what is this?"
        q.attach(picture: try QuickStage.picture(), in: store)
        q.send(store)
        #expect(q.sent?.ownerId == bot.id && q.sent?.draft.text == "what is this?")
    }

    @Test func filesNeverGoToAnotherServer() async throws {
        let first = await QuickStage.store(QuickServer()), server = QuickServer(), second = await QuickStage.store(server), q = QuickStage.message()
        let offer = try file("Offer.txt")
        defer { remove(offer) }
        q.text = "hello"
        q.attach(picture: try QuickStage.picture(), in: first)
        q.attach([offer], in: first)
        let old = q.attached, picture = try #require(old.list.first)
        q.use(second)
        #expect(q.attached.isEmpty && q.attached.reading == 0 && q.text == "hello")
        #expect(first.outbox.data(of: picture) == nil)
        try await until("the old file is read") { old.reading == 0 }
        let kept = try FileManager.default.contentsOfDirectory(atPath: first.outbox.directory.appendingPathComponent("files").path)
        #expect(old.isEmpty && kept.isEmpty, "a list that was dropped takes nothing more")
        q.send(second)
        await second.outbox.flush()
        #expect(server.messages.map(\.text) == ["hello"] && server.messages.first?.attachments == nil)
    }

    private func press(_ field: ComposerNSTextView, _ mods: NSEvent.ModifierFlags = []) throws {
        field.keyDown(with: try #require(NSEvent.keyEvent(with: .keyDown, location: .zero, modifierFlags: mods, timestamp: 0, windowNumber: 0, context: nil,
                                                          characters: "\r", charactersIgnoringModifiers: "\r", isARepeat: false, keyCode: 36)))
    }

    @Test func keysWorkAsBefore() async throws {
        let d = try await desk(), q = d.message, store = d.store
        func write(_ text: String) {
            q.text = text
            q.selection = NSRange(location: text.utf16.count, length: 0)
        }
        write("one")
        try press(d.field, .command)
        #expect(q.text == "one" && q.sent == nil, "Command+Return does nothing")
        try press(d.field, .option)
        #expect(q.text == "one\n" && q.sent == nil, "Option+Return makes a new line")
        write("two")
        try press(d.field)
        #expect(q.text.isEmpty && q.sent?.draft.text == "two", "Return sends")
        write("three")
        try press(d.field, .shift)
        #expect(q.text.isEmpty && q.sent?.draft.text == "three", "Shift+Return sends")

        var closed = 0
        func handles(_ key: ComposerKey) -> Bool { q.handleKey(key, in: store) { closed += 1 } }
        write("four")
        #expect(!handles(ComposerKey(name: .return, control: true)) && q.text == "four", "Control+Return is left to the system, which breaks the line")
        let first = q.bot(in: store)?.id
        #expect(handles(ComposerKey(name: .tab)) && q.bot(in: store)?.id != first)
        #expect(handles(ComposerKey(name: .tab, shift: true)) && q.bot(in: store)?.id == first)
        #expect(handles(ComposerKey(name: .escape)) && closed == 1)
        #expect(!handles(ComposerKey(name: .up)))
        #expect(q.sent?.draft.text == "three")
    }

    @Test func theFieldFillsTheRow() async throws {
        let d = try await desk(), scroll = try #require(d.field.enclosingScrollView)
        func frame() -> NSRect { scroll.convert(scroll.bounds, to: nil) }
        #expect(d.window.contentView?.bounds.width == 680)
        #expect(abs(frame().minX - 93) < 8 && abs(frame().maxX - 586) < 8, "the field runs from \(frame().minX) to \(frame().maxX)")
    }

    nonisolated enum Away: CaseIterable { case click, press, dragPast, drop }

    private final class Hand {
        var isPressed = true
        var hasClosed = false
        var hasStayed = false
    }

    @Test(arguments: Away.allCases) func onlyADropKeepsTheWindowOpen(_ away: Away) async throws {
        let store = await QuickStage.store(QuickServer()), q = QuickStage.message(), png = try QuickStage.picture()
        let hand = Hand(), leave = QuickLeave(isPressed: { hand.isPressed })
        hand.isPressed = away != .click
        leave.decide(about: q, close: { hand.hasClosed = true }, stay: { hand.hasStayed = true })
        #expect(hand.hasClosed == (away == .click))
        guard away != .click else { return }
        if away != .press { q.dragged(over: true) }
        hand.isPressed = false
        if away == .drop { q.attach(picture: png, in: store) }
        try await until("it is decided") { hand.hasClosed || hand.hasStayed }
        #expect(hand.hasStayed == (away == .drop) && hand.hasClosed == (away != .drop))
    }
}

@MainActor
@Suite("Quick message pictures", .serialized, .pictures)
struct QuickMessagePictures {
    nonisolated enum Moment: String, CaseIterable { case empty, picture, several, full, sent, sentWithText = "sent-with-text" }

    static func record(_ scene: Moment, as name: String, height: CGFloat = QuickPanel.size.height, look: Look = Look()) async throws {
        let png = try QuickStage.picture(), wide = try QuickStage.picture(CGColor(red: 0.45, green: 0.62, blue: 0.86, alpha: 1), width: 400, height: 120)
        let store = await QuickStage.store(QuickServer(picture: png)), app = AppModel(store: store), q = QuickStage.message()
        func attachSeveral() {
            q.attach(picture: png, in: store)
            q.attach(picture: wide, in: store)
            q.attached.add(name: "Offer for the kitchen.pdf", mime: "application/pdf", data: Data(count: 84_022), store: store)
            q.attach(longText: String(repeating: "word ", count: 1000), in: store)
        }
        switch scene {
        case .empty: break
        case .picture: q.attach(picture: png, in: store)
        case .several:
            q.text = "Which of these fits better?"
            attachSeveral()
        case .full:
            q.text = "What is on it?"
            q.attach(picture: png, in: store)
            q.send(store)
            await store.outbox.flush()
            answer(q, store, Array(repeating: "An oak on a hill, in the light of the evening.", count: 24).joined(separator: "\n\n"))
            q.text = Array(repeating: "One more line of a long message", count: 9).joined(separator: "\n")
            attachSeveral()
        case .sent, .sentWithText:
            if scene == .sentWithText { q.text = "What is on it?" }
            q.attach(picture: png, in: store)
            if scene == .sentWithText { q.attached.add(name: "Offer.pdf", mime: "application/pdf", data: Data(count: 2_000), store: store) }
            q.send(store)
            await store.outbox.flush()
            answer(q, store, "An oak on a hill, in the light of the evening.")
        }
        await Snapshot.record(name, size: CGSize(width: QuickPanel.size.width, height: height), settle: 1.0, look: look) { QuickStage.view(q, app) }
    }

    private static func answer(_ q: QuickMessage, _ store: AcornStore, _ text: String) {
        guard let bot = q.bot(in: store) else { return }
        var status = bot.status
        status.state = .idle
        store.apply(.botStatus(BotStatusEvent(botId: bot.id, status: status)))
        for (seq, kind, words) in [(9001, ItemKind.assistantMessage, text), (9002, .turnSummary, nil)] as [(Int, ItemKind, String?)] {
            store.apply(.itemCreated(Item(id: "a\(seq)", threadId: bot.threadId, seq: seq, kind: kind, author: Author(type: .bot), createdAt: Date(), status: .done, text: words)))
        }
    }

    @Test(arguments: Moment.allCases) func quickMessage(_ scene: Moment) async throws {
        try await Self.record(scene, as: "quick-files-\(scene.rawValue)")
    }

    @Test func onASmallScreenAndWithLargeText() async throws {
        try await Self.record(.full, as: "quick-files-small-screen", height: 460)
        try await Self.record(.several, as: "quick-files-large-text", look: Look(scale: 1.5))
    }
}
#endif
