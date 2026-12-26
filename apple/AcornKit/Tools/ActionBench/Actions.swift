import AcornKit
import AcornUI
import BenchKit
import SwiftUI

/// What one action took.
struct Sample {
    /// From the tap or key press to the first right frame, by the clock.
    var wait: Double
    /// What the main thread computed for that frame.
    var frame: Double
    /// What the main thread computed until all was at rest again.
    var all: Double
    /// The longest time the main thread was not free.
    var block: Double
}

/// The 24 actions people do most, each on the real views.
enum Actions {
    static let home = BenchHome()
    static let dog = Watchdog()
    static let folder = FileManager.default.temporaryDirectory.appendingPathComponent("acorn-action-bench")
    static var app: AppModel!
    static var store: AcornStore!
    static var results: [(name: String, samples: [Sample])] = []
    static let rounds = Int(setting("BENCH_ROUNDS") ?? "") ?? 7
    static let only = (setting("BENCH_ONLY") ?? "").split(separator: ",").map(String.init)

    /// From the environment, or in a simulator from `bench-settings.txt` in the app's documents (NAME=value lines).
    static func setting(_ name: String) -> String? {
        if let value = ProcessInfo.processInfo.environment[name] { return value }
        return file[name]
    }
    private static let file: [String: String] = {
        let url = FileManager.default.urls(for: .documentDirectory, in: .userDomainMask)[0].appendingPathComponent("bench-settings.txt")
        #if os(iOS)
        let lines = (try? String(contentsOf: url, encoding: .utf8))?.split(separator: "\n") ?? []
        #else
        let lines: [Substring] = []
        #endif
        return Dictionary(lines.compactMap { l in l.firstIndex(of: "=").map { (String(l[..<$0]), String(l[l.index(after: $0)...])) } }, uniquingKeysWith: { $1 })
    }()

    /// What a number depends on, once for each value.
    static func note(_ name: String, _ value: String) {
        if noted.updateValue(value, forKey: name) != value { print("NOTE \(name): \(value)") }
    }
    private static var noted: [String: String] = [:]

    static func rest(_ ms: Double) async { try? await Task.sleep(for: .milliseconds(ms)) }

    static func wants(_ name: String) -> Bool { only.isEmpty || only.contains { name.localizedCaseInsensitiveContains($0) } }

    /// Does an action and waits for the frame that shows it.
    static func time(_ name: String, limit: Double = 4000, _ act: () -> Void, until done: () -> Bool) async -> Sample? {
        Stage.frame()
        _ = dog.take()
        let cpu = threadCPU(), start = now()
        act()
        Stage.frame()
        while !done() {
            if now() - start > limit { print("FAIL \(name): not on screen after \(Int(limit)) ms"); return nil }
            await rest(1)
            Stage.frame()
        }
        let wait = now() - start, frame = threadCPU() - cpu
        for _ in 0..<25 { await rest(16); Stage.frame() }
        return Sample(wait: wait, frame: frame, all: threadCPU() - cpu, block: dog.take().max() ?? 0)
    }

    static func action(_ name: String, rounds: Int = rounds, before: (Int) async -> Void = { _ in }, _ act: (Int) -> Void, until done: (Int) -> Bool = { _ in true }) async {
        guard wants(name) else { return }
        // For a profiler: it starts to look here (Tools/action-profile.sh).
        print("BEGIN \(name)"); fflush(stdout)
        if let ms = Double(setting("BENCH_PAUSE_MS") ?? "") { await rest(ms) }
        var samples: [Sample] = []
        for i in 0..<rounds {
            await before(i)
            await rest(250)
            if let s = await time(name, { act(i) }, until: { done(i) }) { samples.append(s) }
        }
        results.append((name, samples))
        report(name, samples)
    }

    static func report(_ name: String, _ s: [Sample]) {
        guard !s.isEmpty else { return print("FAIL \(name): nothing measured") }
        func mid(_ key: KeyPath<Sample, Double>) -> Double { pct(s.map { $0[keyPath: key] }, 0.5) }
        print(String(format: "%-26@ wait %7.1f  frame %7.1f  all %7.1f  block %6.1f  n=%d", name as NSString, mid(\.wait), mid(\.frame), mid(\.all), mid(\.block), s.count))
    }

    // MARK: Going around

    static func newStore() -> AcornStore {
        let s = AcornStore(account: ServerAccount(serverURL: URL(string: "http://bench.invalid:1")!, token: "bench", deviceId: "bench", serverName: "bench"), transport: home)
        s.threadCacheDirectory = folder.appendingPathComponent("threads")
        s.outboxDirectory = folder.appendingPathComponent("outbox")
        return s
    }

    static func open(_ i: Int) { app.open(bot: BenchHome.botId(i)) }
    static func isOpen(_ i: Int) -> Bool { Stage.showsEnd(of: BenchHome.threadId(i)) }
    static func thread(_ i: Int) -> ThreadStore { store.thread(for: store.bot(BenchHome.botId(i))!) }

    /// The page the action starts from: the list on the iPhone, a page without a thread on the Mac.
    static func toList() {
        #if os(macOS)
        app.selection = .inbox
        #else
        app.phoneTab = .bots
        app.phonePath = []
        #endif
    }

    static func settled(_ i: Int) async {
        open(i)
        for _ in 0..<200 where !isOpen(i) { await rest(10); Stage.frame() }
        await rest(500)
    }

    static func status(_ i: Int, _ status: BotStatus) { store.apply(.botStatus(Ev.status(BenchHome.botId(i), status))) }

    // MARK: The run

    static func run() async {
        Stage.prepare()
        try? FileManager.default.removeItem(at: folder)
        BenchHome.onEvent = { store?.apply($0) }
        // A first visit, so that the device knows the threads as it does in daily use.
        store = newStore()
        await store.refreshAll()
        for i in 0..<12 { await thread(i).loadInitial() }
        store.saveThreadCaches()
        let kept = try! AcornJSON.encoder.encode(store.snapshot)
        dog.start()

        await action("start the app", before: { _ in await rest(300) }, { _ in
            store = newStore()
            store.restore(try! AcornJSON.decoder.decode(AcornStore.Snapshot.self, from: kept))
            app = AppModel(store: store)
            toList()
            Stage.show(app)
        }, until: { _ in Stage.listIsShown })
        if app == nil {
            store = newStore()
            app = AppModel(store: store)
            toList()
            Stage.show(app)
        }
        await store.refreshAll()
        // As long as a person takes to look at the window: the app builds pages ahead.
        await rest(8000)

        await action("open a bot", rounds: 7, before: { _ in toList() }, { open($0 + 1) }, until: { isOpen($0 + 1) })
        for i in 0..<8 { await settled(i) }
        await action("open it again", before: { _ in toList() }, { open($0 + 1) }, until: { isOpen($0 + 1) })
        if setting("BENCH_MORE") != nil {
            // For the search of causes, not among the 24: the panel stays as it is.
            await action("from chat to chat", before: { i in await settled(i % 2 + 1); await rest(300) }, { open(($0 + 1) % 2 + 1) }, until: { isOpen(($0 + 1) % 2 + 1) })
            #if os(macOS)
            app.showsSidePanel = false
            await action("without the panel", before: { _ in toList() }, { open($0 % 6 + 1) }, until: { isOpen($0 % 6 + 1) })
            app.showsSidePanel = true
            #endif
        }
        #if os(macOS)
        await action("go back", before: { i in await settled(i + 1); await rest(400); toList(); await rest(800) }, { _ in _ = app.perform(.back) }, until: { isOpen($0 + 1) })
        #else
        await action("go back", before: { await settled($0 + 1) }, { _ in app.phonePath = [] }, until: { _ in Stage.listIsShown })
        #endif
        await inThread()
        await approvals()
        await pages()
        finish()
    }

    static func inThread() async {
        await settled(0)
        let bot = BenchHome.botId(0), t = thread(0)

        await action("type a letter", rounds: 24, { _ in Stage.type("a") })
        var height: CGFloat = 0
        await action("send a message", before: { i in Stage.type(" hello \(i)"); await rest(300); height = Stage.threadHeight }, { i in
            if !Stage.pressReturn() {
                try! t.post(MessageDraft(text: "hello \(i)"))
                Stage.clearMessage()
            }
        }, until: { i in
            #if os(macOS)
            Stage.shows("hello \(i)") || Stage.threadHeight > height
            #else
            t.items.last?.text == "hello \(i)"
            #endif
        })

        await stream(0)
        if wants("scroll") {
            var s: [Sample] = []
            for i in 0..<120 {
                let cpu = threadCPU(), start = now()
                Stage.scroll(by: i < 60 ? -90 : 90)
                Stage.frame()
                s.append(Sample(wait: now() - start, frame: threadCPU() - cpu, all: 0, block: 0))
                await rest(16)
            }
            results.append(("scroll (a frame)", s))
            report("scroll (a frame)", s)
        }
        await action("load older messages", rounds: 5, { _ in older = t.items.count; Task { try await t.loadOlder() } }, until: { _ in t.items.count > older })
        await settled(1); await settled(0)

        await action("copy an answer", { _ in app.notice = nil; _ = app.perform(.copyAnswer) }, until: { _ in app.notice != nil })
        await action("reply", rounds: 5, before: { await settled($0 + 1); note("focus", Stage.focus) }, { _ in _ = app.perform(.reply) })
        await settled(0)
        await action("stop a bot", before: { i in status(0, BotStatus(state: .working, detail: "Reading", currentTurnId: "turn_\(i)")) }, { _ in
            _ = app.perform(.stop)
        }, until: { _ in store.bot(bot).map { !$0.status.state.isBusy || $0.status.detail?.hasPrefix("Stopping") == true } ?? false })
        await action("find in a chat", { _ in _ = app.perform(.find) })
        #if os(macOS)
        await action("show the details", { _ in _ = app.perform(.details) })
        #else
        await action("show the details", before: { i in if i % 2 == 0 { await settled(i % 3 + 1) } }, { _ in _ = app.perform(.details) })
        #endif
    }
    static var older = 0

    static func stream(_ i: Int) async {
        guard wants("a word comes in") else { return }
        let t = thread(i), turn = "turn_live"
        status(i, BotStatus(state: .working, currentTurnId: turn))
        let answer = Item(id: "live", threadId: t.threadId, seq: t.lastSeq + 1, turnId: turn, kind: .assistantMessage, author: Author(type: .bot, id: BenchHome.botId(i), name: "Bot"),
                          createdAt: Date(), status: .streaming, text: "", data: [:])
        store.apply(.itemCreated(answer))
        await rest(400)
        let words = (Gen.assistant(9001) + Gen.assistant(9002)).split(separator: " ", omittingEmptySubsequences: false).prefix(160)
        var s: [Sample] = []
        for w in words {
            let cpu = threadCPU(), start = now()
            store.apply(.itemDelta(Ev.delta(answer, w + " ")))
            Stage.frame()
            s.append(Sample(wait: now() - start, frame: threadCPU() - cpu, all: 0, block: 0))
            await rest(16)
        }
        var done = answer
        done.text = words.joined(separator: " ")
        done.status = .done
        store.apply(.itemUpdated(done))
        status(i, BotStatus(state: .idle))
        await rest(400)
        results.append(("a word comes in", s))
        report("a word comes in", s)
    }

    static func approvals() async {
        await settled(2)
        var asked: ApprovalRequest!
        func ask(_ n: Int) async {
            let (a, item) = home.ask(bot: 2, n)
            asked = a
            store.apply(.itemCreated(item))
            store.apply(.approvalRequested(a))
            await rest(400)
        }
        /// The card in the thread says what was decided.
        func answered() -> Bool {
            guard case .approval(let a)? = thread(2).item(asked.itemId!)?.payload else { return false }
            return a.state != .pending
        }
        await action("approve", before: { await ask($0) }, { _ in let a = asked!; Task { try? await store.decide(a, .allowOnce) } }, until: { _ in answered() })
        await action("deny", before: { await ask(100 + $0) }, { _ in let a = asked!; Task { try? await store.decide(a, .deny) } }, until: { _ in answered() })
    }

    static func pages() async {
        let phone = { () -> Bool in
            #if os(macOS)
            false
            #else
            true
            #endif
        }()
        await settled(3)
        await action("open the inbox", before: { _ in toList(); await settled(3); app.phoneTab = .bots }, { _ in app.selection = .inbox; app.phoneTab = .inbox })
        await action("open a note", before: { _ in app.selection = .inbox; app.phoneTab = .inbox; app.phonePath = [] }, { i in app.open(note: store.notifications[i]) }, until: { i in isOpen(i) })
        #if os(macOS)
        await action("open search", before: { _ in app.showsCommandPalette = false }, { _ in _ = app.perform(.palette) }, until: { _ in Stage.searchField != nil })
        if wants("search, a letter"), !app.showsCommandPalette { _ = app.perform(.palette) }
        #else
        await action("open search", before: { _ in toList(); await rest(600); Stage.searchField?.resignFirstResponder(); await rest(600) },
                     { _ in Stage.searchField?.becomeFirstResponder() }, until: { _ in Stage.searchField?.isFirstResponder == true })
        #endif
        await action("search, a letter", rounds: 4, { i in Stage.typeInSearch(String("rout".dropFirst(i).prefix(1))) })
        #if os(macOS)
        app.showsCommandPalette = false
        #else
        Stage.searchField?.text = ""
        Stage.searchField?.sendActions(for: .editingChanged)
        Stage.searchField?.resignFirstResponder()
        #endif
        await rest(600)
        toList()
        await action("pin a chat", { i in app.setPinned(BenchHome.botId(5 + i / 2), i % 2 == 0) }, until: { i in store.chatList.isPinned(BenchHome.botId(5 + i / 2)) == (i % 2 == 0) })
        await action("open files", before: { _ in await settled(3); app.filesTarget = nil }, { _ in
            if phone { app.filesTarget = FilesTarget(root: .shared, path: "/") } else { app.selection = .library(.files) }
        })
        app.filesTarget = nil
        await action("open routines", before: { _ in await settled(3); app.phoneTab = .bots }, { _ in app.handle(url: URL(string: "acorn://routines")!) })
        #if os(macOS)
        await action("open the settings", before: { _ in Stage.closeSettings() }, { _ in _ = app.perform(.settings) }, until: { _ in Stage.settingsAreShown })
        #else
        await action("open the settings", before: { _ in app.phoneTab = .bots }, { _ in app.phoneTab = .settings })
        #endif
        Stage.closeSettings()
    }

    /// All numbers once more in a form for a script.
    static func finish() {
        for r in results where !r.samples.isEmpty {
            func mid(_ key: KeyPath<Sample, Double>) -> Double { (pct(r.samples.map { $0[keyPath: key] }, 0.5) * 10).rounded() / 10 }
            print("RESULT\t\(r.name)\t\(mid(\.wait))\t\(mid(\.frame))\t\(mid(\.all))\t\(mid(\.block))\t\(r.samples.count)")
        }
        print("DONE \(results.count) actions, footprint \(Int(footprintMB())) MB")
    }
}
