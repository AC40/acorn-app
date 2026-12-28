#if os(macOS)
import AcornApple
import AcornKit
import AppleFixtures
import Foundation

enum HTMLTag: String {
    case p, div, td, tr, table, a, span, html, body, style, head, b, i, strong, li, ul, title, script, h1, h2, font, center, img, other
}

struct Counts: ExpressibleByStringInterpolation, CustomStringConvertible {
    struct StringInterpolation: StringInterpolationProtocol {
        fileprivate var text = ""
        init(literalCapacity: Int, interpolationCount: Int) {}
        mutating func appendLiteral(_ literal: String) { text += literal }
        mutating func appendInterpolation(_ number: Int) { text += String(number) }
        mutating func appendInterpolation(_ tags: [HTMLTag: Int]) {
            text += tags.sorted { $0.key.rawValue < $1.key.rawValue }.map { "\($0.key.rawValue) \($0.value)" }.joined(separator: ", ")
        }
    }

    let description: String
    init(stringLiteral value: String) { description = value }
    init(stringInterpolation: StringInterpolation) { description = stringInterpolation.text }
}

func timed<T>(_ name: String, _ body: () async throws -> T, _ count: (T) -> Counts) async {
    let start = ContinuousClock.now
    do {
        let r = try await body()
        let ms = (ContinuousClock.now - start) / .milliseconds(1)
        print("\(name): \(count(r)), \(String(format: "%.0f", ms)) ms")
    } catch { print("\(name): failed \((error as? AppleDataError)?.code.rawValue ?? "?") \(error.localizedDescription.prefix(160))") }
}

func probe() async {
    let notes = NotesDatabase(scripts: RecordingScripts()), mail = MailDatabase(scripts: RecordingScripts()), messages = MessagesDatabase(scripts: RecordingScripts())
    await timed("notes, first 20", { try notes.search("", folder: "", limit: 20, cursor: "") }) { "\($0.items.count) notes, \($0.items.filter { !$0.title.isEmpty && !$0.folder.isEmpty && !$0.account.isEmpty }.count) with title, folder and account, \($0.missing) not on this Mac, \($0.items.filter { $0.created != nil }.count) with created" }
    await timed("notes, a word nobody uses (reads all)", { try notes.search("qzxwvkqj", folder: "", limit: 20, cursor: "") }) { "\($0.items.count) found" }
    await timed("notes, read the texts of 100", { () -> [Bool] in
        try notes.search("", folder: "", limit: 100, cursor: "").items.filter { !$0.locked }.map { (try? notes.note($0.id)?.text) != nil }
    }) { "\($0.filter { $0 }.count) of \($0.count) readable" }
    await timed("mailboxes", { try mail.mailboxes() }) { "\($0.count) mailboxes, \($0.filter { $0.account.hasPrefix("Account ") }.count) without an account name" }
    var q = MailQuery()
    await timed("mail, first 20", { try mail.search(q) }) { r in "\(r.items.count) mails, \(r.items.filter { !$0.from.address.isEmpty && !$0.subject.isEmpty && abs($0.date.timeIntervalSinceNow) < 90 * 86400 }.count) with sender, subject and a date in the last 90 days" }
    q.words = "qzxwvkqj"
    await timed("mail, a word nobody uses (reads all)", { try mail.search(q) }) { "\($0.items.count) found" }
    q.words = ""
    q.to = "qzxwvkqj"
    await timed("mail, a recipient nobody has (reads all)", { try mail.search(q) }) { "\($0.items.count) found" }
    q.to = ""
    q.limit = 300
    await timed("mail, read the newest 300", { () -> [MailRecord] in try mail.search(q).items.compactMap { try mail.mail($0.id) } }) { all in
        "\(all.count) mails, \(all.filter { !$0.partial }.count) with text from their file, \(all.filter { !$0.to.isEmpty }.count) with recipients, \(all.filter { ($0.text ?? "").contains("</") }.count) with leftover tags, \(all.filter { ($0.text ?? "").contains("\u{FFFD}") }.count) with broken letters"
    }
    await timed("mail, which tags are left over", { () -> [HTMLTag: Int] in
        var n: [HTMLTag: Int] = [:]
        for m in try mail.search(q).items { for t in Set((try mail.mail(m.id)?.text ?? "").matches(of: #/<\/([a-zA-Z0-9]{1,8})/#).map { HTMLTag(rawValue: $0.1.lowercased()) ?? .other }) { n[t, default: 0] += 1 } }
        return n
    }) { "\($0)" }
    await timed("messages, chats", { try await messages.chats("", unread: false, limit: 100, cursor: "") }) { "\($0.items.count) chats, \($0.items.filter { !$0.lastText.isEmpty }.count) with a last text" }
    await timed("messages, newest 200", { try await messages.messages(chat: "", query: "", since: nil, before: nil, limit: 200, cursor: "") }) { "\($0.items.count) messages, \($0.items.filter { !$0.text.isEmpty }.count) with text" }
    await timed("messages, a word nobody uses (reads all)", { try await messages.messages(chat: "", query: "qzxwvkqj", since: nil, before: nil, limit: 20, cursor: "") }) { "\($0.items.count) found" }
}

@MainActor enum Keep { static var all: [Any] = [] }

@MainActor func serve(_ a: [String]) {
    guard a.count >= 3, let url = URL(string: a[0]) else { print("usage: serve <url> <token> <folder> …"); exit(2) }
    func list(_ name: String) -> [AppleKind] { a.first { $0.hasPrefix(name + "=") }.map { $0.dropFirst(name.count + 1).split(separator: ",").compactMap { AppleKind(rawValue: String($0)) } } ?? [] }
    let phone = a.contains("phone"), kinds = phone ? AppleKind.onPhone : AppleKind.onMac
    let world = DemoWorld(folder: URL(filePath: a[2]))
    let permissions = FakePermissions(Dictionary(uniqueKeysWithValues: kinds.map { ($0, list("denied").contains($0) ? .denied : $0 == .health ? .asked : .granted) }))
    let defaults = UserDefaults(suiteName: "acorn-apple-bridge-\(ProcessInfo.processInfo.processIdentifier)")!
    let controller = AppleDataController(kinds: kinds, sources: world.sources(phone: phone), permissions: permissions, defaults: defaults)
    let store = AcornStore(account: ServerAccount(serverURL: url, token: a[1], deviceId: "", serverName: "test"))
    store.appleHost = controller
    Keep.all = [store, controller, permissions]
    store.start()
    Task {
        for k in kinds where !list("off").contains(k) { _ = await controller.turnOn(k) }
        print("serving \(phone ? "phone" : "mac")")
        fflush(stdout)
        var seen = 0
        while true {
            try? await Task.sleep(for: .milliseconds(300))
            let uses = controller.recent.count
            for u in controller.recent.prefix(max(uses - seen, 0)).reversed() { print("\(u.botName): \(u.action)\(u.failed ? " (failed)" : "")") }
            seen = uses
            for s in await world.newlySent() { print("WOULD SEND with \(s.app.rawValue): \(s.arguments)") }
            fflush(stdout)
        }
    }
}

let arguments = Array(CommandLine.arguments.dropFirst())
switch arguments.first {
case "probe": await probe()
case "serve":
    serve(Array(arguments.dropFirst()))
    while true { try? await Task.sleep(for: .seconds(3600)) }
default: print("AppleBridge probe | serve …")
}
#endif
