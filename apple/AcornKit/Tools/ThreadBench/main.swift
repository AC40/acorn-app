// Timing of the real Mac thread UI with a long thread, off screen and
// without a server: the window sits far off screen in a process that never
// activates (as MacShots), the store is fed by an in-memory server with a
// generated thread, and live events are applied as the event stream would.
//
//   swift build -c release --product ThreadBench && .build/release/ThreadBench [items]
//
// Phases: open the long thread, stay idle, stream an answer at the end,
// scroll up (older pages load), stream again while reading far up, open
// the thread again. Main-thread stalls come from a watchdog thread that
// pings the main queue every 3 ms.
import AppKit
import SwiftUI
import AcornKit
import AcornUI

// MARK: - Generated thread

nonisolated enum Gen {
    static let longBot = "bot_long"
    static let shortBot = "bot_short"
    static let start = Date(timeIntervalSince1970: 1_790_000_000)

    static func bot(_ id: String, name: String, handle: String, seed: Int) -> [String: Any] {
        ["id": id, "handle": handle, "name": name, "role": "Writes code", "avatar": ["colors": ["#8BC98A", "#3F8F6B", "#D8EFA0"], "seed": seed],
         "instructions": "", "brain": ["kind": "acp", "agentId": "claude-acp", "model": "claude-opus-5-5"],
         "permissions": [String: Any](), "approvalPreset": "balanced",
         "status": ["state": "idle"], "threadId": "thr_" + handle, "createdAt": "2026-10-01T09:00:00Z", "updatedAt": "2026-12-18T09:00:00Z",
         "unreadCount": 0, "lastActivityAt": id == longBot ? "2026-12-18T09:00:00Z" : "2026-12-17T09:00:00Z"]
    }

    static let words = ["thread", "layout", "store", "cache", "window", "server", "route", "token", "stream", "anchor", "parser", "index",
                        "budget", "socket", "profile", "render", "commit", "branch", "signal", "buffer", "metric", "folder", "record", "queue"]
    static func word(_ i: Int) -> String { words[(i &* 7 &+ 3) % words.count] }
    static func sentence(_ i: Int, _ n: Int) -> String {
        let s = (0..<n).map { word(i &+ $0 &* 5) }.joined(separator: " ")
        return s.prefix(1).uppercased() + s.dropFirst() + "."
    }

    static func code(_ i: Int, lines: Int) -> String {
        (0..<lines).map { l in
            switch l % 5 {
            case 0: return "func \(word(i + l))\(i)(_ value: Int) -> String {"
            case 1: return "    let \(word(i + l + 1)) = value * \(l + 2) // \(word(l)) step"
            case 2: return "    guard \(word(i + l)) > 0 else { return \"none\" }"
            case 3: return "    return \"\\(\(word(i + l + 1)))-\(i)\""
            default: return "}"
            }
        }.joined(separator: "\n")
    }

    static func assistant(_ i: Int) -> String {
        var s = "## \(sentence(i, 4).dropLast())\n\n"
        s += "\(sentence(i, 14)) \(sentence(i + 1, 10)) See `\(word(i))\(i).swift` and **\(word(i + 2))**.\n\n"
        s += (0..<4).map { "- \(sentence(i + $0, 7))" }.joined(separator: "\n") + "\n\n"
        if i % 2 == 0 { s += "```swift\n\(code(i, lines: 12 + i % 9))\n```\n\n" }
        s += "\(sentence(i + 3, 18)) [Docs](https://example.com/\(i)).\n"
        if i % 5 == 0 { s += "\n| Name | Value |\n|---|---:|\n| \(word(i)) | \(i) |\n| \(word(i + 1)) | \(i * 2) |\n" }
        return s
    }

    /// About eight items a turn: a message, thinking, tool calls, the answer, the summary.
    static func items(thread: String, botId: String, count: Int) -> [Item] {
        var out: [Item] = []
        var seq = 0
        var t = start
        var turn = 0
        let bot = Author(type: .bot, id: botId, name: "Long")
        func add(_ kind: ItemKind, _ author: Author, text: String?, data: JSONValue?, seconds: Double = 4, reactions: [Reaction] = []) {
            seq += 1
            out.append(Item(id: "itm_\(thread)_\(seq)", threadId: thread, seq: seq, turnId: "turn_\(turn)", kind: kind, author: author,
                            createdAt: t, updatedAt: t.addingTimeInterval(seconds), status: .done, text: text, data: data, reactions: reactions))
            t = t.addingTimeInterval(seconds + 3)
        }
        while out.count < count {
            turn += 1
            t = t.addingTimeInterval(Double(3600 + (turn % 7) * 900))
            let u: JSONValue = ["attachments": [], "voice": false]
            add(.userMessage, Author(type: .user, name: "You"), text: "\(sentence(turn, 9)) Can you check `\(word(turn))\(turn)`?", data: u,
                reactions: turn % 9 == 0 ? [Reaction(emoji: "👍", author: Author(type: .bot, id: botId))] : [])
            add(.thinking, bot, text: (0..<4).map { sentence(turn + $0, 12) }.joined(separator: " "), data: [:], seconds: 6)
            for c in 0..<(2 + turn % 3) {
                let big = (turn * 3 + c) % 13 == 0
                let output = big ? String(repeating: code(turn + c, lines: 40) + "\n", count: 20) : code(turn + c, lines: 8 + c * 6)
                let kind = ["read", "execute", "search", "edit"][c % 4]
                let call: JSONValue = ["toolCallId": .string("call_\(turn)_\(c)"), "title": .string("Read Sources/\(word(turn + c))/File\(turn).swift"),
                                       "kind": .string(kind), "status": "completed",
                                       "input": kind == "execute" ? ["command": .string("swift test --filter \(word(turn))")] : ["path": .string("Sources/File\(turn).swift")],
                                       "output": .string(output), "locations": [["path": .string("Sources/File\(turn).swift")]]]
                add(.toolCall, bot, text: nil, data: call, seconds: 1)
                if c == 0 && turn % 2 == 0 { add(.thinking, bot, text: sentence(turn + 9, 20), data: [:], seconds: 3) }
            }
            add(.assistantMessage, bot, text: assistant(turn), data: [:], seconds: 9,
                reactions: turn % 6 == 0 ? [Reaction(emoji: "❤️", author: Author(type: .user))] : [])
            add(.turnSummary, bot, text: nil, data: ["durationMs": .number(Double(20000 + turn * 37)), "toolCalls": .number(Double(2 + turn % 3)),
                                                    "brain": ["kind": "acp", "agentId": "claude-acp", "model": "claude-opus-5-5"],
                                                    "usage": ["inputTokens": .number(Double(18000 + turn)), "outputTokens": 1200]], seconds: 0)
        }
        return Array(out.prefix(count))
    }
}

/// Answers the API from memory: the bots, pages of the two threads, and
/// empty lists for everything else.
nonisolated final class BenchServer: HTTPTransport, @unchecked Sendable {
    let lock = NSLock()
    var threads: [String: [Item]] = [:]
    let bots: Data

    init(longCount: Int) {
        threads["thr_long"] = Gen.items(thread: "thr_long", botId: Gen.longBot, count: longCount)
        threads["thr_short"] = Gen.items(thread: "thr_short", botId: Gen.shortBot, count: 12)
        bots = try! JSONSerialization.data(withJSONObject: [Gen.bot(Gen.longBot, name: "Long", handle: "long", seed: 3),
                                                            Gen.bot(Gen.shortBot, name: "Short", handle: "short", seed: 9)])
    }

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        let url = request.url!
        func respond(_ data: Data, _ status: Int = 200) -> (Data, HTTPURLResponse) {
            (data, HTTPURLResponse(url: url, statusCode: status, httpVersion: "HTTP/1.1", headerFields: ["Content-Type": "application/json"])!)
        }
        let parts = url.path.split(separator: "/").map(String.init)
        let method = request.httpMethod ?? "GET"
        let query = URLComponents(url: url, resolvingAgainstBaseURL: false)?.queryItems ?? []
        func q(_ name: String) -> Int? { query.first { $0.name == name }?.value.flatMap(Int.init) }
        if method == "GET", url.path == "/api/bots" { return respond(bots) }
        if method == "GET", parts.count == 4, parts[1] == "threads", parts[3] == "items" {
            let all = lock.withLock { threads[parts[2]] ?? [] }
            let limit = q("limit") ?? 50
            var page: [Item]
            var more: Bool
            if let after = q("after") {
                let newer = all.filter { $0.seq > after }
                page = Array(newer.prefix(limit)); more = newer.count > limit
            } else {
                let older = q("before").map { b in all.filter { $0.seq < b } } ?? all
                page = Array(older.suffix(limit)); more = older.count > limit
            }
            return respond(try AcornJSON.encoder.encode(ItemPage(items: page, hasMore: more)))
        }
        if method == "GET" { return respond(Data("[]".utf8)) }
        return respond(Data("{}".utf8))
    }

    func append(_ item: Item) { lock.withLock { threads[item.threadId, default: []].append(item) } }
}

extension ItemPage {
    nonisolated init(items: [Item], hasMore: Bool) {
        let json = try! AcornJSON.encoder.encode(["items": items])
        var page = try! AcornJSON.decoder.decode(ItemPage.self, from: json)
        page.hasMore = hasMore
        self = page
    }
}

/// Events built the way the event stream decodes them.
nonisolated enum Ev {
    static func decode<T: Decodable>(_ v: some Encodable, as: T.Type) -> T {
        try! AcornJSON.decoder.decode(T.self, from: AcornJSON.encoder.encode(v))
    }
    static func status(_ botId: String, _ status: BotStatus) -> BotStatusEvent {
        struct E: Encodable { var botId: String; var status: BotStatus }
        return decode(E(botId: botId, status: status), as: BotStatusEvent.self)
    }
    static func delta(_ item: Item, _ text: String) -> ItemDelta {
        struct E: Encodable { var itemId: String; var threadId: String; var seq: Int; var textDelta: String }
        return decode(E(itemId: item.id, threadId: item.threadId, seq: item.seq, textDelta: text), as: ItemDelta.self)
    }
}

// MARK: - Measuring

/// Pings the main queue from a background thread; the delay until the
/// main thread runs the ping is how long it was busy.
nonisolated final class Watchdog: @unchecked Sendable {
    private let lock = NSLock()
    private var samples: [Double] = []
    func start() {
        Thread.detachNewThread { [self] in
            while true {
                let t0 = DispatchTime.now().uptimeNanoseconds
                let sem = DispatchSemaphore(value: 0)
                DispatchQueue.main.async {
                    let ms = Double(DispatchTime.now().uptimeNanoseconds - t0) / 1e6
                    self.lock.withLock { self.samples.append(ms) }
                    if ms > 50, ProcessInfo.processInfo.environment["BENCH_STALLS"] != nil {
                        print(String(format: "  stall %.0fms at t=%.3fs", ms, Double(t0) / 1e9 - Watchdog.origin))
                    }
                    sem.signal()
                }
                sem.wait()
                usleep(3000)
            }
        }
    }
    nonisolated(unsafe) static var origin = Double(DispatchTime.now().uptimeNanoseconds) / 1e9
    func take() -> [Double] { lock.withLock { defer { samples = [] }; return samples } }
}

nonisolated func cpuSeconds() -> Double {
    var u = rusage()
    getrusage(RUSAGE_SELF, &u)
    return Double(u.ru_utime.tv_sec) + Double(u.ru_utime.tv_usec) / 1e6 + Double(u.ru_stime.tv_sec) + Double(u.ru_stime.tv_usec) / 1e6
}

nonisolated func footprintMB() -> Double {
    var info = task_vm_info_data_t()
    var count = mach_msg_type_number_t(MemoryLayout<task_vm_info_data_t>.size / MemoryLayout<integer_t>.size)
    let kr = withUnsafeMutablePointer(to: &info) { p in
        p.withMemoryRebound(to: integer_t.self, capacity: Int(count)) { task_info(mach_task_self_, task_flavor_t(TASK_VM_INFO), $0, &count) }
    }
    return kr == KERN_SUCCESS ? Double(info.phys_footprint) / 1_048_576 : -1
}

func now() -> Double { Double(DispatchTime.now().uptimeNanoseconds) / 1e6 }

func pct(_ xs: [Double], _ p: Double) -> Double {
    guard !xs.isEmpty else { return 0 }
    let s = xs.sorted()
    return s[min(s.count - 1, Int(Double(s.count - 1) * p))]
}

/// One line of results for a phase.
func report(_ name: String, cpu: Double, wall: Double, stalls: [Double], extra: String = "") {
    if ProcessInfo.processInfo.environment["BENCH_STALLS"] != nil { print(String(format: "  [end of %@ at t=%.3fs]", name, Double(DispatchTime.now().uptimeNanoseconds) / 1e9 - Watchdog.origin)) }
    let over50 = stalls.filter { $0 > 50 }.count
    let jank = stalls.filter { $0 > 16.7 }.reduce(0) { $0 + $1 - 16.7 }
    print(String(format: "%-14@ wall=%7.0fms cpu=%7.0fms (%3.0f%% of a core) stall max=%6.1fms p95=%5.1fms >50ms=%3d jank=%6.0fms %@",
                 name, wall, cpu * 1000, wall > 0 ? cpu * 1000 / wall * 100 : 0, stalls.max() ?? 0, pct(stalls, 0.95), over50, jank, extra))
}

@MainActor enum Bench {
    static var window: NSWindow!
    static var host: NSHostingController<AnyView>!
    static let dog = Watchdog()

    /// Set when wheel events do nothing (a locked screen): the clip view is
    /// moved instead. An event may take effect a moment later, so this is
    /// known only after some of them.
    static var wheelIsDead = false
    static var deadWheels = 0, lastWheelY: CGFloat = -1
    static func wheel(_ sv: NSScrollView, by points: Int32) {
        let clip = sv.contentView, y = clip.bounds.origin.y
        let end = max(0, (sv.documentView?.frame.height ?? 0) - clip.bounds.height)
        if !wheelIsDead {
            if let cg = CGEvent(scrollWheelEvent2Source: nil, units: .pixel, wheelCount: 1, wheel1: points, wheel2: 0, wheel3: 0), let e = NSEvent(cgEvent: cg) {
                sv.scrollWheel(with: e)
            }
            deadWheels = y == lastWheelY && (points > 0 ? y > 0 : y < end) ? deadWheels + 1 : 0
            lastWheelY = y
            if deadWheels < 40 { return }
            wheelIsDead = true
            print("NOTE wheel events do nothing here: moving the clip view")
        }
        clip.scroll(to: CGPoint(x: 0, y: min(max(-clip.contentInsets.top, y - CGFloat(points)), max(end, 0))))
        sv.reflectScrolledClipView(clip)
    }

    static func settle(_ ms: Int) async { try? await Task.sleep(for: .milliseconds(ms)) }

    /// The thread's scroll view: the tallest document right of the sidebar.
    static func threadScrollView() -> NSScrollView? {
        var found: [NSScrollView] = []
        func walk(_ v: NSView) {
            if let s = v as? NSScrollView { found.append(s) }
            v.subviews.forEach(walk)
        }
        walk(window.contentView!.superview ?? window.contentView!)
        return found.max { ($0.documentView?.frame.height ?? 0) < ($1.documentView?.frame.height ?? 0) }
    }

    private typealias CaptureFn = @convention(c) (CGRect, UInt32, UInt32, UInt32) -> Unmanaged<CGImage>?

    /// A picture of the window from the window server ($BENCH_SHOTS/name.png).
    static func shot(_ name: String) {
        guard let dir = ProcessInfo.processInfo.environment["BENCH_SHOTS"], let sym = dlsym(UnsafeMutableRawPointer(bitPattern: -2), "CGWindowListCreateImage") else { return }
        let fn = unsafeBitCast(sym, to: CaptureFn.self)
        guard let image = fn(.null, 8, UInt32(window.windowNumber), 1 | 8)?.takeRetainedValue(),
              let data = NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:]) else { print("FAIL shot", name); return }
        try? FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try? data.write(to: URL(fileURLWithPath: dir).appendingPathComponent(name + ".png"))
    }

    /// Points of content below the visible part of the thread (0 = at its end).
    static func endGap() -> Double {
        guard let sv = threadScrollView(), let doc = sv.documentView else { return -1 }
        let visible = sv.contentView.bounds
        return Double(doc.frame.height + sv.contentInsets.bottom - visible.maxY)
    }

    /// The end gap now and over the next second: a thread that opens at its
    /// end must stay there.
    static func gapTrace() async -> String {
        var parts: [String] = []
        for ms in [0, 50, 150, 400, 1000] {
            if let last = parts.last.flatMap({ Int($0.split(separator: "=")[0]) }), ms > last { await settle(ms - last) }
            layoutNow()
            parts.append(String(format: "%d=%.0f", ms, endGap()))
        }
        return "gap(ms=pt) " + parts.joined(separator: " ")
    }

    static func layoutNow() {
        host.view.layoutSubtreeIfNeeded()
        window.displayIfNeeded()
        CATransaction.flush()
    }

    /// Streams an answer at the end of the thread the way a turn arrives.
    static func stream(_ store: AcornStore, server: BenchServer, bot: Bot, label: String, deltas: Int) async {
        let thread = store.thread(for: bot)
        let base = (thread.items.last?.seq ?? 0) + 1
        let turn = "turn_live_\(label)"
        var status = BotStatus(state: .thinking, currentTurnId: turn)
        _ = dog.take()
        let cpu0 = cpuSeconds(), t0 = now()
        store.apply(.botStatus(Ev.status(bot.id, status)))
        let user = Item(id: "live_u_\(label)", threadId: bot.threadId, seq: base, turnId: turn, kind: .userMessage, author: Author(type: .user, name: "You"),
                        createdAt: Date(), status: .done, text: "Please write it up.", data: ["attachments": [], "voice": false])
        // While reading far up the bot answers on its own (a routine, a
        // queued turn): a message of the user would bring the end back.
        let startY = threadScrollView()?.contentView.bounds.origin.y ?? 0
        if label != "readup" {
            server.append(user)
            store.apply(.itemCreated(user))
        }
        await settle(16)
        var answer = Item(id: "live_a_\(label)", threadId: bot.threadId, seq: base + 1, turnId: turn, kind: .assistantMessage,
                          author: Author(type: .bot, id: bot.id, name: bot.name), createdAt: Date(), status: .streaming, text: "", data: [:])
        server.append(answer)
        store.apply(.itemCreated(answer))
        status.state = .working
        store.apply(.botStatus(Ev.status(bot.id, status)))
        let text = Gen.assistant(9001) + Gen.assistant(9002)
        let chars = Array(text)
        let step = max(1, chars.count / deltas)
        var sync: [Double] = []
        var i = 0
        var n = 0
        while i < chars.count && n < deltas {
            let piece = String(chars[i..<min(chars.count, i + step)])
            i += step
            n += 1
            let s0 = now()
            store.apply(.itemDelta(Ev.delta(answer, piece)))
            if n % 40 == 0 {
                status.detail = "Writing \(n)"
                store.apply(.botStatus(Ev.status(bot.id, status)))
            }
            layoutNow()
            sync.append(now() - s0)
            await settle(16)
        }
        answer.text = String(chars[0..<min(i, chars.count)])
        answer.status = .done
        store.apply(.itemUpdated(answer))
        store.apply(.botStatus(Ev.status(bot.id, BotStatus(state: .idle))))
        await settle(300)
        layoutNow()
        let gapAfter = endGap()
        let shift = (threadScrollView()?.contentView.bounds.origin.y ?? 0) - startY
        let cpu = cpuSeconds() - cpu0, wall = now() - t0
        shot("stream-" + label)
        report("stream-" + label, cpu: cpu, wall: wall, stalls: dog.take(),
               extra: String(format: "deltas=%d cpu/delta=%.2fms sync/delta p50=%.2fms p95=%.2fms max=%.1fms items=%d", n, cpu * 1000 / Double(n),
                             pct(sync, 0.5), pct(sync, 0.95), sync.max() ?? 0, thread.items.count) + String(format: " gap-after=%.0f view-moved=%.0fpt", gapAfter, shift))
    }

    static func run(items: Int) async {
        let server = BenchServer(longCount: items)
        let account = ServerAccount(serverURL: URL(string: "http://bench.invalid:1")!, token: "bench", deviceId: "bench", serverName: "bench")
        let store = AcornStore(account: account, transport: server)
        await store.refreshAll()
        guard let long = store.bot(Gen.longBot), let short = store.bot(Gen.shortBot) else { print("FAIL no bots"); exit(1) }
        let app = AppModel(store: store)
        // BENCH_DETAILS=0: without the details panel. Off screen SwiftUI sometimes opens and
        // closes it without end (seen on 2026-12-22, with any build), and the numbers mean nothing.
        if ProcessInfo.processInfo.environment["BENCH_DETAILS"] == "0" { app.showsInspector = false }
        app.selection = .bot(short.id)
        host = NSHostingController(rootView: AnyView(AcornRootView().environment(app).frame(minWidth: 640, minHeight: 480)))
        host.sceneBridgingOptions = .all
        let w = NSWindow(contentRect: NSRect(x: -32000, y: -32000, width: 1240, height: 820),
                         styleMask: [.titled, .closable, .miniaturizable, .resizable, .fullSizeContentView], backing: .buffered, defer: false)
        w.contentViewController = host
        w.isReleasedWhenClosed = false
        w.animationBehavior = .none
        w.toolbar = NSToolbar(identifier: "main")
        w.toolbarStyle = .unified
        w.titleVisibility = .hidden
        w.titlebarAppearsTransparent = true
        w.setContentSize(CGSize(width: 1240, height: 820))
        w.setFrameOrigin(NSPoint(x: -32000, y: -32000))
        w.orderBack(nil)
        window = w
        await settle(1500)
        dog.start()
        print(String(format: "items=%d footprint=%.0fMB (short thread open)", items, footprintMB()))

        // Open the long thread.
        _ = dog.take()
        var cpu0 = cpuSeconds(), t0 = now()
        app.selection = .bot(long.id)
        let thread = store.thread(for: long)
        var first: Double = -1
        while now() - t0 < 10_000 {
            layoutNow()
            if thread.loaded, first < 0, (threadScrollView()?.documentView?.frame.height ?? 0) > 2000 { first = now() - t0; break }
            await settle(1)
        }
        let openGap = await gapTrace()
        await settle(500)
        shot("1-open")
        report("open", cpu: cpuSeconds() - cpu0, wall: now() - t0, stalls: dog.take(),
               extra: String(format: "first-layout=%.0fms loaded=%d ", first, thread.items.count) + openGap)

        if phases.contains("idle") {
// Idle with the thread open.
        _ = dog.take()
        cpu0 = cpuSeconds(); t0 = now()
        await settle(4000)
        report("idle", cpu: cpuSeconds() - cpu0, wall: now() - t0, stalls: dog.take())

        }
        if phases.contains("stream-end") { await stream(store, server: server, bot: store.bot(long.id) ?? long, label: "end", deltas: deltaCount) }

        // Scroll up with the wheel, 60 points a frame (older pages load on the way).
        guard let sv = threadScrollView() else { print("FAIL no scroll view"); exit(1) }
        _ = dog.take()
        cpu0 = cpuSeconds(); t0 = now()
        var sync: [Double] = []
        let startY = sv.contentView.bounds.origin.y
        for _ in 0..<500 {
            let s0 = now()
            wheel(sv, by: 60)
            layoutNow()
            sync.append(now() - s0)
            await settle(16)
        }
        await settle(500)
        shot("2-scrolled-up")
        report("scroll-up", cpu: cpuSeconds() - cpu0, wall: now() - t0, stalls: dog.take(),
               extra: String(format: "moved=%.0fpt doc=%.0fpt frame p50=%.2fms p95=%.2fms max=%.1fms loaded=%d", startY - sv.contentView.bounds.origin.y,
                             sv.documentView?.frame.height ?? 0, pct(sync, 0.5), pct(sync, 0.95), sync.max() ?? 0, thread.items.count))

        if phases.contains("stream-readup") { await stream(store, server: server, bot: store.bot(long.id) ?? long, label: "readup", deltas: deltaCount) }

        // Scroll back down a bit (reading).
        _ = dog.take()
        cpu0 = cpuSeconds(); t0 = now()
        sync = []
        for _ in 0..<200 {
            let s0 = now()
            wheel(sv, by: -60)
            layoutNow()
            sync.append(now() - s0)
            await settle(16)
        }
        report("scroll-down", cpu: cpuSeconds() - cpu0, wall: now() - t0, stalls: dog.take(),
               extra: String(format: "frame p50=%.2fms p95=%.2fms max=%.1fms", pct(sync, 0.5), pct(sync, 0.95), sync.max() ?? 0))

        _ = dog.take()
        cpu0 = cpuSeconds(); t0 = now()
        await settle(4000)
        report("idle-readup", cpu: cpuSeconds() - cpu0, wall: now() - t0, stalls: dog.take())

        // Another bot, then the long thread again (its items are loaded now).
        app.selection = .bot(short.id)
        await settle(800)
        _ = dog.take()
        cpu0 = cpuSeconds(); t0 = now()
        app.selection = .bot(long.id)
        first = -1
        while now() - t0 < 10_000 {
            layoutNow()
            if (threadScrollView()?.documentView?.frame.height ?? 0) > 2000 { first = now() - t0; break }
            await settle(1)
        }
        let reGap = await gapTrace()
        await settle(500)
        shot("9-reopen")
        report("reopen", cpu: cpuSeconds() - cpu0, wall: now() - t0, stalls: dog.take(),
               extra: String(format: "first-layout=%.0fms loaded=%d ", first, thread.items.count) + reGap)
        // A search hit far up (an older page must load): it is scrolled to
        // the middle and glows.
        if phases.contains("jump"), let target = server.threads["thr_long"]?.first(where: { $0.seq > 120 && $0.kind == .assistantMessage }) {
            _ = dog.take()
            cpu0 = cpuSeconds(); t0 = now()
            let before = thread.items.count
            app.jumpTarget = AppModel.JumpTarget(botId: long.id, itemId: target.id, seq: target.seq)
            await settle(1200)
            layoutNow()
            shot("jump-\(target.seq)")
            report("jump", cpu: cpuSeconds() - cpu0, wall: now() - t0, stalls: dog.take(),
                   extra: String(format: "seq=%d loaded %d→%d", target.seq, before, thread.items.count))
        }
        print(String(format: "footprint=%.0fMB", footprintMB()))
    }
}

setvbuf(stdout, nil, _IOLBF, 0)
let nsapp = NSApplication.shared
nsapp.setActivationPolicy(.accessory)
let count = CommandLine.arguments.count > 1 ? Int(CommandLine.arguments[1]) ?? 2000 : 2000
/// Phases to run after opening (comma separated), default all.
/// BENCH_SCROLLERS=legacy|overlay: the scroll bars macOS shows with a mouse
/// (they take room from the text) or without one, for this process only.
func forceScrollers(_ name: String?) {
    guard let name, let method = class_getClassMethod(NSScroller.self, #selector(getter: NSScroller.preferredScrollerStyle)) else { return }
    let style = name == "legacy" ? NSScroller.Style.legacy : .overlay
    let block: @convention(block) (AnyObject) -> Int = { _ in style.rawValue }
    method_setImplementation(method, imp_implementationWithBlock(block))
}
forceScrollers(ProcessInfo.processInfo.environment["BENCH_SCROLLERS"])
setvbuf(stdout, nil, _IOLBF, 0)
print("scroll bars:", NSScroller.preferredScrollerStyle == .legacy ? "legacy" : "overlay")
let deltaCount = Int(ProcessInfo.processInfo.environment["BENCH_DELTAS"] ?? "") ?? 240
let phases = Set((CommandLine.arguments.count > 2 ? CommandLine.arguments[2] : "idle,stream-end,scroll-up,stream-readup,scroll-down,idle-readup,reopen,jump").split(separator: ",").map(String.init))
Task { @MainActor in
    let front = NSWorkspace.shared.frontmostApplication?.localizedName ?? "?"
    await Bench.run(items: count)
    print((NSWorkspace.shared.frontmostApplication?.localizedName ?? "?") == front && !NSApp.isActive ? "PASS front app stayed \(front)" : "NOTE focus changed")
    exit(0)
}
nsapp.run()
