import AppKit
import OffscreenWindow
import SwiftUI
import AcornKit
import AcornUI
import BenchKit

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

    static func views<V: NSView>(_ type: V.Type) -> [V] {
        var found: [V] = []
        func walk(_ v: NSView) {
            if let s = v as? V { found.append(s) }
            v.subviews.forEach(walk)
        }
        walk(window.contentView!.superview ?? window.contentView!)
        return found
    }

    static func film(_ name: String, ms: Double) -> Task<Void, any Error>? {
        guard let dir = ProcessInfo.processInfo.environment["BENCH_SHOTS"] else { return nil }
        let folder = URL(fileURLWithPath: dir).appendingPathComponent(name), number = window.windowNumber, begin = now()
        return Task.detached(priority: .userInitiated) {
            try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
            var frames: [(Double, CGImage)] = []
            while now() - begin < ms {
                if let image = OffscreenWindow.capture(number: number) { frames.append((now() - begin, image)) }
                try await Task.sleep(for: .milliseconds(8))
            }
            for (at, image) in frames { try OffscreenWindow.write(image, to: folder.appendingPathComponent(String(format: "%05.1f.png", at))) }
        }
    }

    static func threadScrollView() -> NSScrollView? {
        var found: [NSScrollView] = []
        func walk(_ v: NSView) {
            if let s = v as? NSScrollView { found.append(s) }
            v.subviews.forEach(walk)
        }
        walk(window.contentView!.superview ?? window.contentView!)
        return found.max { ($0.documentView?.frame.height ?? 0) < ($1.documentView?.frame.height ?? 0) }
    }

    static func shot(_ name: String) throws {
        guard let dir = ProcessInfo.processInfo.environment["BENCH_SHOTS"] else { return }
        guard let image = OffscreenWindow.capture(window) else { print("FAIL shot", name); return }
        try FileManager.default.createDirectory(atPath: dir, withIntermediateDirectories: true)
        try OffscreenWindow.write(image, to: URL(fileURLWithPath: dir).appendingPathComponent(name + ".png"))
    }

    static func endGap() -> Double {
        guard let sv = threadScrollView(), let doc = sv.documentView else { return -1 }
        let visible = sv.contentView.bounds
        return Double(doc.frame.height + sv.contentInsets.bottom - visible.maxY)
    }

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
}

enum Phase: String, CaseIterable {
    case idle
    case streamEnd = "stream-end"
    case scrollUp = "scroll-up"
    case streamReadup = "stream-readup"
    case scrollDown = "scroll-down"
    case idleReadup = "idle-readup"
    case reopen
    case jump
    case sidebarKey = "sidebar-key"
    case sidebarButton = "sidebar-button"
}

@MainActor struct Measure {
    let cpu0: Double, t0: Double
    init() {
        _ = Bench.dog.take()
        (cpu0, t0) = (cpuSeconds(), now())
    }
    func report(_ name: String, _ extra: String = "") {
        ThreadBench.report(name, cpu: cpuSeconds() - cpu0, wall: now() - t0, stalls: Bench.dog.take(), extra: extra)
    }
}

@MainActor struct Run {
    let server: BenchServer
    let store: AcornStore
    let app: AppModel
    let long: Bot, short: Bot
    var thread: ThreadStore { store.thread(for: long) }

    init(items: Int) async throws {
        server = BenchServer(longCount: items)
        let account = ServerAccount(serverURL: URL(string: "http://bench.invalid:1")!, token: "bench", deviceId: "bench", serverName: "bench")
        store = AcornStore(account: account, transport: server)
        await store.refreshAll()
        long = store.bot(Gen.longBot)!
        short = store.bot(Gen.shortBot)!
        app = AppModel(store: store)
        // BENCH_DETAILS=0: without the details panel. Off screen SwiftUI sometimes opens and
        // closes it without end (seen on 2026-12-22, with any build), and the numbers mean nothing.
        if ProcessInfo.processInfo.environment["BENCH_DETAILS"] == "0" { app.showsInspector = false }
        app.selection = .bot(short.id)
        let size = CGSize(width: Double(ProcessInfo.processInfo.environment["BENCH_WIDTH"] ?? "") ?? 1240, height: 820)
        Bench.host = NSHostingController(rootView: AnyView(AcornRootView().environment(app).mainWindowMinimum()))
        Bench.host.sceneBridgingOptions = .all
        Bench.window = NSWindow(contentRect: NSRect(origin: OffscreenWindow.origin, size: size), styleMask: OffscreenWindow.style, backing: .buffered, defer: false)
        OffscreenWindow.place(Bench.window, content: Bench.host, size: size, toolbar: true)
        await Bench.settle(1500)
        Bench.dog.start()
        print(String(format: "items=%d footprint=%.0fMB (short thread open)", items, footprintMB()))
        try await open("open", shot: "1-open")
    }

    private func open(_ name: String, shot: String) async throws {
        let m = Measure()
        app.selection = .bot(long.id)
        var first: Double = -1
        while first < 0, now() - m.t0 < 10_000 {
            Bench.layoutNow()
            if thread.loaded, (Bench.threadScrollView()?.documentView?.frame.height ?? 0) > 2000 { first = now() - m.t0 } else { await Bench.settle(1) }
        }
        let gap = await Bench.gapTrace()
        await Bench.settle(500)
        try Bench.shot(shot)
        m.report(name, String(format: "first-layout=%.0fms loaded=%d ", first, thread.items.count) + gap)
    }

    func measure(_ phase: Phase) async throws {
        switch phase {
        case .idle, .idleReadup:
            let m = Measure()
            await Bench.settle(4000)
            m.report(phase.rawValue)
        case .streamEnd: try await stream("end")
        case .streamReadup: try await stream("readup")
        case .scrollUp: try await scroll(phase, frames: 500, by: 60)
        case .scrollDown: try await scroll(phase, frames: 200, by: -60)
        case .reopen:
            app.selection = .bot(short.id)
            await Bench.settle(800)
            try await open(phase.rawValue, shot: "9-reopen")
        case .jump: try await jump()
        case .sidebarKey: try await slide(phase, byKey: true)
        case .sidebarButton: try await slide(phase, byKey: false)
        }
    }

    private func slide(_ phase: Phase, byKey: Bool) async throws {
        guard let split = Bench.views(NSSplitView.self).first(where: { $0.arrangedSubviews.count > 1 && $0.delegate is NSSplitViewController }),
              let owner = split.delegate as? NSSplitViewController else { throw Stop("no split view") }
        var trips: [String] = []
        let m = Measure()
        for trip in 0..<6 {
            let film = trip < 2 ? Bench.film("\(phase.rawValue)-\(trip)", ms: 400) : nil
            let t0 = now()
            if byKey { _ = app.perform(.sidebar) } else { owner.toggleSidebar(nil) }
            let start = split.arrangedSubviews.map(\.frame)
            var last = start, moves: [Double] = []
            while now() - t0 < 600 {
                let frames = split.arrangedSubviews.map(\.frame)
                if frames != last { moves.append(now() - t0); last = frames }
                await Bench.settle(2)
            }
            try await film?.value
            let gaps = zip(moves.dropFirst(), moves).map { $0 - $1 }
            trips.append(String(format: "%.0f/%.0f/%d/%.0f", moves.first ?? -1, moves.last ?? -1, moves.count, gaps.max() ?? 0))
            await Bench.settle(300)
        }
        try Bench.shot(phase.rawValue)
        m.report(phase.rawValue, "first-move/end/frames/worst-gap(ms) " + trips.joined(separator: " "))
    }

    private func scroll(_ phase: Phase, frames: Int, by points: Int32) async throws {
        guard let sv = Bench.threadScrollView() else { throw Stop("no scroll view") }
        let m = Measure()
        var sync: [Double] = []
        let startY = sv.contentView.bounds.origin.y
        for _ in 0..<frames {
            let s0 = now()
            Bench.wheel(sv, by: points)
            Bench.layoutNow()
            sync.append(now() - s0)
            await Bench.settle(16)
        }
        await Bench.settle(500)
        try Bench.shot(phase.rawValue)
        m.report(phase.rawValue, String(format: "moved=%.0fpt doc=%.0fpt frame p50=%.2fms p95=%.2fms max=%.1fms loaded=%d", startY - sv.contentView.bounds.origin.y,
                                        sv.documentView?.frame.height ?? 0, pct(sync, 0.5), pct(sync, 0.95), sync.max() ?? 0, thread.items.count))
    }

    private func jump() async throws {
        guard let target = server.threads["thr_long"]?.first(where: { $0.seq > 120 && $0.kind == .assistantMessage }) else { throw Stop("the thread is too short for jump") }
        let m = Measure()
        let before = thread.items.count
        app.jumpTarget = AppModel.JumpTarget(botId: long.id, itemId: target.id, seq: target.seq)
        await Bench.settle(1200)
        Bench.layoutNow()
        try Bench.shot("jump-\(target.seq)")
        m.report("jump", String(format: "seq=%d loaded %d→%d", target.seq, before, thread.items.count))
    }

    private func stream(_ label: String) async throws {
        let bot = store.bot(long.id) ?? long
        let deltas = deltaCount
        let thread = store.thread(for: bot)
        let base = (thread.items.last?.seq ?? 0) + 1
        let turn = "turn_live_\(label)"
        var status = BotStatus(state: .thinking, currentTurnId: turn)
        let m = Measure()
        store.apply(.botStatus(Ev.status(bot.id, status)))
        let user = Item(id: "live_u_\(label)", threadId: bot.threadId, seq: base, turnId: turn, kind: .userMessage, author: Author(type: .user, name: "You"),
                        createdAt: Date(), status: .done, text: "Please write it up.", data: ["attachments": [], "voice": false])
        let startY = Bench.threadScrollView()?.contentView.bounds.origin.y ?? 0
        if label != "readup" {
            server.append(user)
            store.apply(.itemCreated(user))
        }
        await Bench.settle(16)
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
            Bench.layoutNow()
            sync.append(now() - s0)
            await Bench.settle(16)
        }
        answer.text = String(chars[0..<min(i, chars.count)])
        answer.status = .done
        store.apply(.itemUpdated(answer))
        store.apply(.botStatus(Ev.status(bot.id, BotStatus(state: .idle))))
        await Bench.settle(300)
        Bench.layoutNow()
        let gapAfter = Bench.endGap()
        let shift = (Bench.threadScrollView()?.contentView.bounds.origin.y ?? 0) - startY
        let cpu = cpuSeconds() - m.cpu0
        try Bench.shot("stream-" + label)
        m.report("stream-" + label, String(format: "deltas=%d cpu/delta=%.2fms sync/delta p50=%.2fms p95=%.2fms max=%.1fms items=%d", n, cpu * 1000 / Double(n),
                             pct(sync, 0.5), pct(sync, 0.95), sync.max() ?? 0, thread.items.count) + String(format: " gap-after=%.0f view-moved=%.0fpt", gapAfter, shift))
    }
}

struct Stop: Error, CustomStringConvertible {
    var description: String
    init(_ s: String) { description = s }
}

setvbuf(stdout, nil, _IOLBF, 0)
let nsapp = NSApplication.shared
nsapp.setActivationPolicy(.accessory)

func forceScrollers(_ name: String?) {
    guard let name, let method = class_getClassMethod(NSScroller.self, #selector(getter: NSScroller.preferredScrollerStyle)) else { return }
    let style = name == "legacy" ? NSScroller.Style.legacy : .overlay
    let block: @convention(block) (AnyObject) -> Int = { _ in style.rawValue }
    method_setImplementation(method, imp_implementationWithBlock(block))
}
forceScrollers(ProcessInfo.processInfo.environment["BENCH_SCROLLERS"])
print("scroll bars:", NSScroller.preferredScrollerStyle == .legacy ? "legacy" : "overlay")
let deltaCount = Int(ProcessInfo.processInfo.environment["BENCH_DELTAS"] ?? "") ?? 240

let args = CommandLine.arguments
let names = args.count > 2 ? args[2].split(separator: ",").map(String.init) : Phase.allCases.map(\.rawValue)
let phases = names.compactMap(Phase.init(rawValue:))
guard let items = args.count > 1 ? Int(args[1]) : 2000, phases.count == names.count else {
    print("usage: ThreadBench [items] [phases], with phases from " + Phase.allCases.map(\.rawValue).joined(separator: ","))
    exit(2)
}
Task { @MainActor in
    let front = NSWorkspace.shared.frontmostApplication?.localizedName ?? "?"
    do {
        let run = try await Run(items: items)
        for phase in phases { try await run.measure(phase) }
    } catch {
        print("FAIL \(error)")
        exit(1)
    }
    print(String(format: "footprint=%.0fMB", footprintMB()))
    print((NSWorkspace.shared.frontmostApplication?.localizedName ?? "?") == front && !NSApp.isActive ? "PASS front app stayed \(front)" : "NOTE focus changed")
    exit(0)
}
nsapp.run()
