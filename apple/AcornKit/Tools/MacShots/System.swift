import AcornApple
import AcornFixtures
import AcornKit
import AcornUI
import AppKit
import AppleFixtures
import OffscreenWindow

@MainActor extension Command {
    private enum Lock: String, CaseIterable { case on, locked, open, off }

    private static var speech: [String: JSONValue] = [
        "inputs": [["id": "in-mac", "name": "MacBook Pro Microphone"], ["id": "in-usb", "name": "Studio USB Microphone"]],
        "outputs": [["id": "out-mac", "name": "MacBook Pro Speakers"], ["id": "out-pods", "name": "AirPods Pro"]],
        "systemInput": "in-mac", "systemOutput": "out-mac", "permission": "granted",
        "words": "Please ask keys to send the report before Friday and book a table for four people. Thank you.", "wordsPerSecond": 6,
    ]
    static let speechFile = FileManager.default.temporaryDirectory.appending(path: "acorn-shots-speech-\(ProcessInfo.processInfo.processIdentifier).json")

    private static func writeSpeech() throws {
        try JSONEncoder().encode(speech).write(to: speechFile, options: .atomic)
        setenv("ACORN_SPEECH_STANDIN", speechFile.path, 1)
    }

    static func appWithMadeUpSpeech(_ store: AcornStore) throws -> AppModel {
        try writeSpeech()
        return AppModel(store: store)
    }

    private static let finger = FakeAuthenticator(.touchID)

    private static func hub() -> SystemHub {
        if let hub = Shots.app.system { return hub }
        let folder = FileManager.default.temporaryDirectory.appending(path: "acorn-shots-\(ProcessInfo.processInfo.processIdentifier)")
        let hub = SystemHub(space: SharedSpace(root: folder), shared: nil, authenticator: finger)
        hub.start(app: Shots.app)
        return hub
    }

    private static func set(lock: Lock) async throws {
        let hub = hub()
        finger.result = .passed
        switch lock {
        case .off: try await hub.lock.setOn(false)
        case .open: await hub.lock.unlock()
        case .on: try await hub.lock.setOn(true)
        case .locked:
            try await hub.lock.setOn(true)
            finger.result = .cancelled
            hub.lock.lockNow()
        }
    }

    private static func setDefault(_ key: String, _ value: JSONValue) throws {
        if value.isNull { return UserDefaults.standard.removeObject(forKey: key) }
        UserDefaults.standard.set(try JSONSerialization.jsonObject(with: JSONEncoder().encode(value), options: .fragmentsAllowed), forKey: key)
    }

    static var system: [Command] {
        [
            toggle("reduceMotion", "this process sees Reduce Motion as on; the Mac's own setting stays") { ReduceMotion.isOn = $0 },
            toggle("reduceTransparency", "this process sees Reduce Transparency as on; the Mac's own setting stays") { SystemLook.pretend(#selector(getter: NSWorkspace.accessibilityDisplayShouldReduceTransparency), $0) },
            toggle("moreContrast", "this process sees Increase Contrast as on; the Mac's own setting stays") { SystemLook.pretend(#selector(getter: NSWorkspace.accessibilityDisplayShouldIncreaseContrast), $0) },
            Command("net", "the server for our requests only: \"offline\" cannot be reached, \"refuse\" refuses messages,\n\"hang\" lets them hang, \"slow\" takes 4 s for a file,\n\"slowSend\": a message reaches the server 0.7 s late, \"slowAnswerToSend\": the answer to it comes 0.7 s after its event,\n\"breakOff\": the connection breaks while a message goes out, then offline, \"up\"") { f in
                let mode: SwitchTransport.Mode = try f.one()
                return {
                    Shots.net.mode = mode
                    if mode == .up { Shots.store.outbox.wake() }
                }
            },
            Command("lock", "the app lock, with a stand-in for Touch ID (never the real question):\n\"on\", \"locked\", \"open\" or \"off\"") { f in
                let lock: Lock = try f.one()
                return { try await set(lock: lock) }
            },
            Command("share", options: ["to", "gone"], "a shared text that waits for the server, for the chat \"to\"\n(\"gone\":true: for one that is not in the list)") { f in
                let text = try f.text(), to = try f.text("to"), gone = try f.flag("gone") ?? false
                return {
                    guard var g = Shots.store.glance.chats.first(where: { $0.name == to }) else { throw Problem("no chat \(to ?? "in \"to\"")") }
                    if gone { g.id = "gone" }
                    let hub = hub(), stage = try hub.outbox.stage()
                    try hub.outbox.save(ShareItem(id: stage.id, accountId: Shots.store.account.id, chat: g, text: text, files: []), from: stage)
                    hub.refreshWaiting()
                }
            },
            Command("speech", "made-up microphones, speakers and words (the keys of SpeechStandIn; null removes one).\nNo run opens a microphone or makes a sound.") { f in
                let given = try f.inside(["inputs", "outputs", "systemInput", "systemOutput", "permission", "recording", "words", "wordsPerSecond"]).values
                return {
                    for (k, v) in given { speech[k] = v.isNull ? nil : v }
                    try writeSpeech()
                }
            },
            Command("apple", "made-up Apple data on this device: {\"on\":[\"mail\"],\"denied\":[\"notes\"],\"noSend\":[\"mail\"]}") { f in
                let a = try f.inside(["on", "denied", "noSend"])
                func kinds(_ key: String) throws -> [AppleKind] {
                    try (a.texts(key) ?? []).map { name in
                        guard let kind = AppleKind(rawValue: name) else { throw Problem("no Apple data \"\(name)\"") }
                        return kind
                    }
                }
                let on = try kinds("on"), denied = try kinds("denied"), noSend = try kinds("noSend")
                return {
                    let permissions = FakePermissions([:])
                    for k in on { permissions.states[k] = .granted }
                    for k in denied { permissions.answers[k] = .denied }
                    for k in noSend { permissions.send[k] = .denied }
                    let world = DemoWorld(folder: FileManager.default.temporaryDirectory.appending(path: "acorn-shots-apple"))
                    let host = AppleDataController(kinds: AppleKind.onMac, sources: world.sources(phone: false), permissions: permissions, defaults: UserDefaults(suiteName: "acorn-shots-\(UUID())")!)
                    for k in on + denied { _ = await host.turnOn(k) }
                    Shots.app.appleData = host
                }
            },
            toggle("screenAccess", "what macOS says about Screen Recording") { ScreenGrab.previewAllowed = $0 },
            Command("screenPicture", "the picture file (next to the script) that stands in for a capture of the display") { f in
                let name = try f.text()
                return {
                    guard let source = CGImageSourceCreateWithURL(Shots.folder.appendingPathComponent(name) as CFURL, nil),
                          let image = CGImageSourceCreateImageAtIndex(source, 0, nil) else { throw Problem("no picture \(name)") }
                    ScreenGrab.previewPicture = image
                }
            },
            Command("default", "set a text in UserDefaults (\"\" removes it): [\"key\",\"text\"]") { f in
                let d = try f.texts()
                guard d.count == 2 else { throw Problem("\"default\" needs a key and a text") }
                return { try setDefault(d[0], d[1].isEmpty ? .null : .string(d[1])) }
            },
            Command("defaults", "set values of any kind in UserDefaults (null removes one): {\"key\":true}") { f in
                let all = try f.object()
                return { for (k, v) in all { try setDefault(k, v) } }
            },
            Command("switch", options: ["on"], "turn one of our own settings on, or off with \"on\":false") { f in
                let key = try f.text(), on = try f.flag("on") ?? true
                return { UserDefaults.standard.set(on, forKey: key) }
            },
            Command("quit", options: ["mac"], "what ⌘Q asks, without quitting (window \"quit\"); \"mac\": a bot with this name uses the Mac") { f in
                _ = try f.flag()
                let name = try f.text("mac")
                return {
                    Shots.app.botUsingThisMac = { name }
                    let reply = QuitQuestion.reply(Shots.app) { alert in
                        alert.layout()
                        print("quit asks", alert.messageText, alert.informativeText)
                        Shots.quitAlert = alert
                        alert.window.animationBehavior = .none
                        (alert.window as? NSPanel)?.hidesOnDeactivate = false
                        alert.window.setFrameOrigin(OffscreenWindow.origin)
                        alert.window.orderBack(nil)
                        return false
                    }
                    print("quit", reply == .terminateNow ? "at once" : "stays open")
                }
            },
            plain("visible", "print the first words of the texts on screen, from the top") { printVisible() },
            Command("readable", "print whether VoiceOver and other readers find these words in Acorn's windows,\nand all they find in the title bars (\"lock\" hides them all)") { f in
                let wanted = try f.texts()
                return {
                    let (all, bars) = Reader.words(AXUIElementCreateApplication(getpid()))
                    for w in wanted { print("readable", w, all.contains { $0.contains(w) } ? "YES" : "no") }
                    print("readable in all: \(all.count) texts; bars:", bars)
                }
            },
            Command("menus", options: ["window"], "print what each pop-up menu of the window offers") { f in
                _ = try f.flag()
                let which = try f.window()
                return {
                    for p in Shots.views(NSPopUpButton.self, in: try Shots.window(which)) {
                        print("menu", p.frame.size, p.itemTitles, "shows", p.titleOfSelectedItem ?? "nothing")
                        for item in p.itemArray { if let says = item.subtitle, !says.isEmpty { print("menu item", item.title, "says", says) } }
                    }
                }
            },
            Command("textfit", "check that every message text is as high as its row; the value names the check") { f in
                let label = try f.text()
                return { try checkTextFit(label) }
            },
        ]
    }

    private static func printVisible() {
        guard let v = Shots.main.contentView else { return }
        let shown = Shots.textsOnScreen.map { t in
            let r = v.convert(t.bounds, from: t)
            return (top: v.isFlipped ? r.minY : v.bounds.height - r.maxY, bottom: v.isFlipped ? r.maxY : v.bounds.height - r.minY, words: t.string.prefix(28).replacingOccurrences(of: "\n", with: " "))
        }
        print("visible", shown.filter { $0.bottom > 60 }.sorted { $0.top < $1.top }.prefix(4).map { "\(Int($0.top)): \($0.words)" })
    }

    private static func checkTextFit(_ label: String) throws {
        var checked = 0, wrong = 0
        for t in Shots.views(NSTextView.self, in: Shots.main) where !t.isEditable && t.frame.width > 0 && !t.string.isEmpty {
            guard let lm = t.layoutManager, let tc = t.textContainer else { continue }
            lm.ensureLayout(for: tc)
            checked += 1
            let need = lm.usedRect(for: tc).height
            if abs(need - t.frame.height) > 8 {
                wrong += 1
                print("  textfit \(label): frame \(t.frame.size) container \(tc.size.width) needs \(need): \(t.string.prefix(40))")
            }
        }
        if wrong > 0 { throw Problem("textfit \(label): \(checked) texts, \(wrong) wrong") }
        print("PASS textfit \(label): \(checked) texts")
    }
}
