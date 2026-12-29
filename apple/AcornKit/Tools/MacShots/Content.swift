import AcornFixtures
import AcornKit
@_spi(Tools) import AcornUI
import AppKit
import SwiftUI

@MainActor extension Command {
    private enum ChatChange: String, CaseIterable {
        case pin, unpin, up, down, mute, unmute, hide, show, unread, read, rename, delete, window, duplicateSheet, newSection
    }
    private enum Removable: String, CaseIterable { case routine, secret, rule }
    private enum Call: String, CaseIterable { case start, mute, end }
    private enum Recording: String, CaseIterable { case start, pause, resume, stop, call, sheet }
    private enum Player: String, CaseIterable { case toggle, seek, state, stop }

    private static func chat(_ name: String) throws -> ChatEntry {
        guard let chat = Shots.store.chats.first(where: { $0.name == name }) else { throw Problem("no chat \(name)") }
        return chat
    }

    private static func change(_ chat: ChatEntry, _ what: ChatChange) {
        let app = Shots.app!
        switch what {
        case .pin: app.setPinned(chat.id, true)
        case .unpin: app.setPinned(chat.id, false)
        case .up: app.movePin(chat.id, by: -1)
        case .down: app.movePin(chat.id, by: 1)
        case .mute: app.setMuted(chat.id, true)
        case .unmute: app.setMuted(chat.id, false)
        case .hide: app.setHidden(chat.id, true)
        case .show: app.setHidden(chat.id, false)
        case .unread: app.markUnread(chat)
        case .read: app.markRead(chat)
        case .rename: app.renamingChat = chat.id
        case .window: app.openChatWindow?(chat.id)
        case .duplicateSheet: app.duplicatingBot = BotRef(id: chat.id)
        case .newSection: app.namingSection = .new(chatId: chat.id)
        case .delete: app.requestDelete(chat)
        }
    }

    private static func note(_ name: String, _ help: String, _ act: @escaping @MainActor (AcornNotification) async throws -> Void) -> Command {
        Command(name, help) { f in
            let title = try f.text()
            return {
                guard let note = Shots.store.notifications.first(where: { $0.title == title }) else { throw Problem("no note \(title)") }
                try await act(note)
            }
        }
    }

    private static func remove(_ kind: Removable, _ title: String) async throws {
        let store = Shots.store!
        var found: [Deletion] = []
        switch kind {
        case .routine: found = store.routines.filter { $0.name == title }.map { .routine($0) }
        case .secret: found = try await store.api.secrets().filter { $0.name == title }.map { .secret($0) }
        case .rule: found = try await store.api.approvalRules().filter { $0.description == title }.map { .rule($0) }
        }
        if found.isEmpty { throw Problem("no \(kind.rawValue) \(title)") }
        for x in found { try await Shots.app.delete(x) }
    }

    private static func record(_ what: Recording) async {
        let app = Shots.app!
        let r = app.recordings.recorder as? FakeRecorder ?? {
            let r = FakeRecorder()
            r.runs = true
            app.recordings.recorder = r
            return r
        }()
        switch what {
        case .start: _ = await app.recordings.start(.mac, title: "Huddle")
        case .pause: app.recordings.pause()
        case .resume: app.recordings.resume()
        case .stop: app.recordings.stop()
        case .call: r.call = DetectedCall(id: "c1", app: "Slack", appId: "com.tinyspeck.slackmacgap")
        case .sheet: break
        }
    }

    private static func call(_ what: Call) throws {
        let app = Shots.app!
        switch what {
        case .start:
            app.calls.begin(try selectedBot()) { attach, _ in
                attach(SilentVoice())
                return AnyView(Color.black)
            }
        case .mute: app.calls.toggleMute()
        case .end: app.calls.end()
        }
        print("call", app.botOnCall?.name ?? "none")
    }

    private static func selectedBot() throws -> Bot {
        guard case .bot(let id)? = Shots.app.selection, let bot = Shots.store.bot(id) else { throw Problem("no bot is selected") }
        return bot
    }

    static var content: [Command] {
        [
            Command("library", "the sidebar's Library, any of the three: {\"pins\":[\"tasks\"],\"folded\":false,\"more\":true}") { f in
                let l = try f.inside(["pins", "folded", "more"])
                let pins = try l.texts("pins"), folded = try l.flag("folded"), more = try l.flag("more")
                if let odd = pins?.first(where: { p in LibraryPage(rawValue: p) == nil }) { throw Problem("no page \"\(odd)\" in the Library") }
                return {
                    var p = Shots.app.libraryPrefs
                    if let pins { p.pins = Set(pins.compactMap(LibraryPage.init)) }
                    if let folded { p.folded = folded }
                    if let more { p.showsMore = more }
                    Shots.app.libraryPrefs = p
                }
            },
            Command("chat", options: ["do"], "what the menu of that chat does: \"do\" is one of\n" + ChatChange.allCases.map(\.rawValue).joined(separator: ", ")) { f in
                let name = try f.text()
                guard let what: ChatChange = try f.one("do") else { throw Problem("\"chat\" needs \"do\"") }
                return { change(try chat(name), what) }
            },
            Command("section", options: ["bots"], "make a section with these chats") { f in
                let name = try f.text(), chats = try f.texts("bots") ?? []
                return { try await Shots.store.addSection(name: name, chatIds: try chats.map { try chat($0).id }) }
            },
            Command("fold", "fold or open the section with that name") { f in
                let name = try f.text()
                return {
                    guard let s = Shots.store.chatList.sections.first(where: { $0.name == name }) else { throw Problem("no section \(name)") }
                    try await Shots.store.updateSection(s.id, folded: !s.folded)
                }
            },
            note("openNote", "click the inbox note with that title") { Shots.app.open(note: $0) },
            note("deleteNote", "delete it") { Shots.app.deleteAtOnce(.notes([$0])) },
            note("snoozeNote", "snooze it for an hour") { Shots.app.snooze(SnoozeTarget(notes: [$0.id]), until: Date().addingTimeInterval(3600)) },
            note("unreadNote", "mark it as unread") { try await Shots.store.markNotificationsUnread([$0.id]) },
            Command("remove", options: ["title"], "delete a \"routine\", \"secret\" or \"rule\" with that title, as its screen does") { f in
                let kind: Removable = try f.one()
                guard let title = try f.text("title") else { throw Problem("\"remove\" needs \"title\"") }
                return { try await remove(kind, title) }
            },
            plain("undoToast", "the Undo button of the toast") {
                if Shots.app.undo == nil { throw Problem("no toast offers Undo") }
                Shots.app.runUndo()
            },
            Command("quote", "quote words of the last answer of the selected bot that has them") { f in
                let words = try f.text()
                return {
                    let bot = try selectedBot()
                    guard let item = Shots.store.thread(for: bot).items.last(where: { $0.kind == .assistantMessage && ($0.text ?? "").contains(words) }) else { throw Problem("no answer has \(words)") }
                    Shots.app.quote(MessageQuote(ReplyRef(item: item, quote: words)), in: bot.id)
                }
            },
            Command("quoteLines", "quote these lines of plan.txt in Shared: [4,7]") { f in
                let l = try f.numbers(2).map { Int($0) }
                return {
                    let bot = try selectedBot()
                    guard let lines = TextFiles.lines(try await Shots.store.api.fileContent(root: .shared, path: "/plan.txt")) else { throw Problem("plan.txt is not a text") }
                    Shots.app.quote(MessageQuote(file: QuotedFile(root: FileRoot.shared.queryValue, path: "/plan.txt", fromLine: l[0], toLine: l[1]),
                                                 text: LineSelection(l[0]...l[1]).text(in: lines)), in: bot.id)
                }
            },
            Command("record", "a recorder that hears nothing: \"start\", \"pause\", \"resume\", \"stop\"; \"call\": a call\nstarts in another app; \"sheet\": only puts it there, for the Record sheet") { f in
                let what: Recording = try f.one()
                return { await record(what) }
            },
            Command("call", "a silent call with the selected bot in its own window (window \"call\"): \"start\", \"mute\", \"end\"") { f in
                let what: Call = try f.one()
                return { try call(what) }
            },
            Command("player", options: ["to"], "the sound of the open meeting, silent: \"toggle\", \"seek\" (\"to\": seconds), \"stop\"; \"state\" only prints") { f in
                let what: Player = try f.one(), to = try f.number("to") ?? 0
                return { print("player", Shots.app.drivePlayer(what.rawValue, to: to)) }
            },
            plain("unsent", "print the unsent messages on this device") {
                print("unsent", Shots.store.outbox.messages.map { "\($0.send.stage.rawValue): \($0.draft.summary)" })
            },
            plain("list", "print the list of chats as it is on screen") {
                let app = Shots.app!
                for part in app.chatLayout.parts {
                    print("list [\(part.title)\(part.folded ? ", folded" : "")]", part.entries.map { "\($0.name)\($0.unreadCount > 0 ? " (\($0.unreadCount))" : "")" }.joined(separator: ", "))
                }
                print("list inbox=\(Shots.store.inboxCount) undo=\(app.undo?.text ?? "-") notice=\(app.notice?.text ?? "-") error=\(Shots.store.lastError?.message ?? "-")")
            },
            plain("dump", "print what the store holds (connections, skills, commands)") {
                let store = Shots.store!
                print("dump connections=\(store.connections.count) skills=\(store.skills.count) routines=\(store.routines.count) commands=\(store.agentCommands.mapValues(\.count)) error=\(store.lastError?.message ?? "-")")
            },
        ]
    }
}
