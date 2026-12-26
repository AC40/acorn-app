import Foundation

/// Stands in for a server in the demo: made-up data from Resources/Demo
/// (Tools/make-demo.py), answers from a script, and nothing that lasts.
@MainActor final class DemoServer {
    private struct Script: Decodable {
        struct Plan: Decodable { var minutes: [Int]; var days: [Int] }
        struct Decided: Decodable { var yes: String; var no: String }
        var files: [String: String]
        /// What a bot says, by id; "" for all when it said its own lines.
        var replies: [String: [String]]
        var decided: [String: Decided]
        /// When a routine runs: minutes of the day, weekdays (1 = Sunday).
        var plans: [String: Plan]
    }

    /// Tells the store what happened, as the live connection does.
    var emit: (ServerEvent) -> Void = { _ in }
    /// How long a bot thinks, and how long one word takes.
    var pace: (think: Duration, word: Duration) = (.milliseconds(900), .milliseconds(35))

    private var get: [String: Any]
    private let script: Script
    private var bots: [Bot]
    private var approvals: [ApprovalRequest]
    private var items: [String: [Item]] = [:]
    private var said: [String: Int] = [:]
    /// What bots say, by thread: the one that speaks first, then those that wait for it.
    private var talks: [String: [Task<Void, Never>]] = [:]
    private let calendar: Calendar = {
        var c = Calendar(identifier: .gregorian)
        c.timeZone = .current
        return c
    }()

    static var file: URL? { Bundle.module.url(forResource: "demo", withExtension: "json", subdirectory: "Demo") }

    init?(now: Date = Date()) {
        guard let url = Self.file, let raw = try? String(contentsOf: url, encoding: .utf8) else { return nil }
        let data = Self.moved(raw, to: now)
        guard let all = try? JSONSerialization.jsonObject(with: data) as? [String: Any], let get = all["get"] as? [String: Any],
              let script = try? AcornJSON.decoder.decode(Script.self, from: data),
              let bots = Self.decode([Bot].self, get["/api/bots"]), let approvals = Self.decode([ApprovalRequest].self, get["/api/approvals"]) else { return nil }
        self.get = get
        self.script = script
        self.bots = bots
        self.approvals = approvals
        for bot in bots { items[bot.threadId] = Self.decode(ItemPage.self, get["/api/threads/\(bot.threadId)/items"])?.items ?? [] }
    }

    /// The data was written for one moment; all its times move to now.
    private static func moved(_ text: String, to now: Date) -> Data {
        guard let m = text.firstMatch(of: /"writtenFor":"([^"]+)"/), let then = RFC3339.parse(String(m.1)) else { return Data(text.utf8) }
        let shift = now.timeIntervalSince(then)
        var utc = Calendar(identifier: .gregorian)
        utc.timeZone = .gmt
        let days = utc.dateComponents([.day], from: utc.startOfDay(for: then), to: utc.startOfDay(for: now)).day ?? 0
        return Data(text
            .replacing(/[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.]+Z/) { m in
                RFC3339.parse(String(m.0)).map { RFC3339.format($0.addingTimeInterval(shift)) } ?? String(m.0)
            }
            .replacing(/"([0-9]{4}-[0-9]{2}-[0-9]{2})"/) { m in
                let day = RFC3339.parse(m.1 + "T00:00:00Z").map { RFC3339.format($0.addingTimeInterval(Double(days) * 86_400)).prefix(10) } ?? m.1
                return "\"\(day)\""
            }
            .replacingOccurrences(of: "Europe/Berlin", with: TimeZone.current.identifier).utf8)
    }

    private static func decode<T: Decodable>(_ type: T.Type, _ json: Any?) -> T? {
        guard let json, let data = try? JSONSerialization.data(withJSONObject: json, options: .fragmentsAllowed) else { return nil }
        return try? AcornJSON.decoder.decode(T.self, from: data)
    }

    // MARK: Requests

    func answer(_ method: String, _ path: String, query: [URLQueryItem], body: Data?) throws -> Data {
        let parts = path.split(separator: "/").map(String.init)
        let sent = body.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] } ?? [:]
        func value(_ name: String) -> String? { query.first { $0.name == name }?.value }
        func json(_ o: Any) throws -> Data { try JSONSerialization.data(withJSONObject: o, options: .fragmentsAllowed) }

        switch (method, parts.count > 1 ? parts[1] : "", parts.count) {
        case ("GET", "bots", 2): return try AcornJSON.encoder.encode(bots)
        case ("GET", "bots", 3):
            guard let bot = bots.first(where: { $0.id == parts[2] }) else { break }
            return try AcornJSON.encoder.encode(bot)
        case ("GET", "approvals", 2): return try AcornJSON.encoder.encode(approvals)
        case ("GET", "threads", 4) where parts[3] == "items":
            let after = value("after").flatMap(Int.init) ?? 0
            let list = value("before") == nil ? (items[parts[2]] ?? []).filter { $0.seq > after } : []
            return Data(#"{"hasMore":false,"items":"#.utf8) + (try AcornJSON.encoder.encode(list)) + Data("}".utf8)
        case ("GET", "routines", 2):
            let list = routines()
            return try json(value("botId").map { bot in list.filter { $0["botId"] as? String == bot } } ?? list)
        case ("GET", "routines", 3) where parts[2] == "week": return try json(week(bot: value("botId"), start: value("start")))
        case ("GET", "routines", 4) where parts[3] == "runs": return try json(runs(parts[2]))
        case ("GET", "routines", 4) where parts[3] == "reports": return Data("[]".utf8)
        case ("GET", "files", 3) where parts[2] == "content":
            guard let text = script.files[value("path") ?? ""] else { break }
            return Data(text.utf8)
        case ("GET", _, _):
            if let found = held(path, query) { return try json(found) }
        case ("POST", "threads", 4) where parts[3] == "messages":
            guard let bot = bots.first(where: { $0.threadId == parts[2] }) else { break }
            return try AcornJSON.encoder.encode(message(sent, to: bot))
        case ("POST", "threads", 4) where parts[3] == "cancel":
            talks[parts[2]]?.forEach { $0.cancel() }
            return Data()
        case ("POST", "threads", 4) where parts[3] == "read":
            if let i = bots.firstIndex(where: { $0.threadId == parts[2] }), bots[i].unreadCount > 0 {
                bots[i].unreadCount = 0
                emit(.botUpdated(bots[i]))
            }
            return Data()
        case ("POST", "notifications", 3) where parts[2] == "read": return Data()
        case ("POST", "approvals", 3):
            try decide(parts[2], sent["decision"] as? String ?? "", inWords: (sent["note"] as? String)?.isEmpty == false)
            return Data()
        case ("PATCH", "chat-list", 4) where parts[2] == "chats": return try json(place(parts[3], sent))
        default: throw Demo.refusal
        }
        throw AcornError(code: "not_found", message: "The demo does not have this.", hint: "Set up your server to see it.", status: 404)
    }

    /// The prepared answer: for this query, for a search, or for the path. A
    /// list of things of all bots is cut to the bot that was asked for.
    private func held(_ path: String, _ query: [URLQueryItem]) -> Any? {
        let known = query.filter { $0.name != "botId" && $0.name != "limit" }.sorted { $0.name < $1.name }.map { "\($0.name)=\($0.value ?? "")" }.joined(separator: "&")
        if let exact = get["\(path)?\(known)"] { return exact }
        if query.contains(where: { $0.name == "q" }), let none = get["\(path)?q"] { return none }
        guard let bot = query.first(where: { $0.name == "botId" })?.value else { return get[path] }
        func mine(_ list: [[String: Any]]) -> [[String: Any]] { list.filter { $0["botId"] == nil || $0["botId"] as? String == bot } }
        if let list = get[path] as? [[String: Any]] { return mine(list) }
        guard var page = get[path] as? [String: Any] else { return nil }
        for (k, v) in page { if let list = v as? [[String: Any]] { page[k] = mine(list) } }
        return page
    }

    /// Pin, mute and hide work: they only change this list.
    private func place(_ id: String, _ patch: [String: Any]) -> [String: Any] {
        var list = get["/api/chat-list"] as? [String: Any] ?? [:]
        var pins = list["pins"] as? [String] ?? [], chats = list["chats"] as? [String: Any] ?? [:]
        var chat = chats[id] as? [String: Any] ?? [:]
        for k in ["hidden", "muted"] { if let v = patch[k] { chat[k] = v } }
        if let pinned = patch["pinned"] as? Bool {
            pins.removeAll { $0 == id }
            if pinned { pins.append(id); chat["hidden"] = false }
        }
        chats[id] = chat
        list["pins"] = pins
        list["chats"] = chats
        get["/api/chat-list"] = list
        return list
    }

    // MARK: Chats

    private func message(_ sent: [String: Any], to bot: Bot) -> Item {
        var data: [String: JSONValue] = ["attachments": .array([]), "voice": .bool(false)]
        if let id = sent["clientId"] as? String { data["clientId"] = .string(id) }
        let item = Item(id: "itm_\(UUID().uuidString)", threadId: bot.threadId, seq: nextSeq(bot.threadId), kind: .userMessage, author: Author(type: .user, name: "You"),
                        createdAt: Date(), status: .done, text: sent["text"] as? String, data: .object(data))
        put(item, news: item.text.map { "You: " + $0 })
        let n = said[bot.id, default: 0]
        said[bot.id] = n + 1
        let own = script.replies[bot.id] ?? [], all = script.replies[""] ?? []
        if let line = n < own.count ? own[n] : all.last { say(line, by: bot) }
        return item
    }

    private func nextSeq(_ thread: String) -> Int { (items[thread]?.last?.seq ?? 0) + 1 }

    private func put(_ item: Item, news: String? = nil) {
        var list = items[item.threadId] ?? []
        if let i = list.firstIndex(where: { $0.id == item.id }) { list[i] = item } else { list.append(item) }
        items[item.threadId] = list
        guard let news, let i = bots.firstIndex(where: { $0.threadId == item.threadId }) else { return }
        bots[i].lastItemPreview = news
        bots[i].lastActivityAt = item.createdAt
    }

    /// A bot writes, word by word, after what it is saying already.
    private func say(_ text: String, by bot: Bot) {
        let before = talks[bot.threadId]?.last, pace = pace
        talks[bot.threadId, default: []].append(Task { [weak self] in
            await before?.value
            defer { self?.talks[bot.threadId]?.removeFirst() }
            // Stopped while it waited.
            if Task.isCancelled { return }
            self?.set(.working, bot.id)
            try? await Task.sleep(for: pace.think)
            guard let self, !Task.isCancelled else { self?.set(nil, bot.id); return }
            var item = Item(id: "itm_\(UUID().uuidString)", threadId: bot.threadId, seq: nextSeq(bot.threadId), kind: .assistantMessage,
                            author: Author(type: .bot, id: bot.id, name: bot.name), createdAt: Date(), status: .streaming, text: "", data: .object([:]))
            for word in text.split(separator: " ", omittingEmptySubsequences: false) {
                item.text = (item.text ?? "") + (item.text?.isEmpty == false ? " " : "") + word
                put(item)
                emit(.itemUpdated(item))
                try? await Task.sleep(for: pace.word)
                if Task.isCancelled { break }
            }
            item.status = .done
            item.updatedAt = Date()
            put(item, news: item.text)
            emit(.itemUpdated(item))
            set(nil, bot.id)
        })
    }

    /// Nil: what the bot does when nobody asks it something.
    private func set(_ state: BotState?, _ id: String) {
        guard let i = bots.firstIndex(where: { $0.id == id }) else { return }
        let open = approvals.first { $0.botId == id }
        bots[i].status.state = state ?? (open == nil ? .idle : .waitingApproval)
        bots[i].status.detail = state == nil && open?.kind == .question ? BotStatus.asksDetail : nil
        emit(.botUpdated(bots[i]))
    }

    private func decide(_ id: String, _ decision: String, inWords: Bool) throws {
        guard let i = approvals.firstIndex(where: { $0.id == id }) else {
            throw AcornError(code: "already_decided", message: "This was decided already.", status: 409)
        }
        var a = approvals.remove(at: i)
        let yes = !["deny", "reject", "keep"].contains(decision)
        a.state = yes || a.kind == .question ? .allowed : .denied
        if let itemId = a.itemId, var item = items[a.threadId]?.first(where: { $0.id == itemId }), let data = try? JSONValue(encoding: a) {
            item.data = data
            put(item)
        }
        emit(.approvalResolved(a))
        guard let bot = bots.first(where: { $0.id == a.botId }) else { return }
        // An answer in the user's own words fits none of the prepared lines.
        let line = script.decided[id].map { yes ? $0.yes : $0.no }
        if let line = inWords ? script.replies[""]?.last : line { say(line, by: bot) } else { set(nil, bot.id) }
    }

    // MARK: Routines

    private func times(_ id: String, _ from: Date, _ to: Date) -> [Date] {
        guard let plan = script.plans[id] else { return [] }
        var out: [Date] = [], day = calendar.startOfDay(for: from)
        while day < to {
            if plan.days.contains(calendar.component(.weekday, from: day)) {
                out += plan.minutes.compactMap { calendar.date(bySettingHour: $0 / 60, minute: $0 % 60, second: 0, of: day) }
            }
            guard let next = calendar.date(byAdding: .day, value: 1, to: day) else { break }
            day = next
        }
        return out.filter { $0 >= from && $0 < to }
    }

    private func routines(now: Date = Date()) -> [[String: Any]] {
        (get["/api/routines"] as? [[String: Any]] ?? []).map { r in
            var r = r
            let id = r["id"] as? String ?? "", week = 8 * 86_400.0
            let state = ["nextRunAt": times(id, now, now + week).first, "lastRunAt": times(id, now - week, now).last].compactMapValues { $0.map(RFC3339.format) }
            r.merge(state) { $1 }
            r["triggers"] = (r["triggers"] as? [[String: Any]] ?? []).map { t in
                var t = t
                t["state"] = ["nextRunAt": state["nextRunAt"], "lastFiredAt": state["lastRunAt"]].compactMapValues { $0 }
                return t
            }
            return r
        }
    }

    private func run(_ id: String, at: Date) -> [String: Any] {
        ["id": "run_\(id)_\(Int(at.timeIntervalSince1970))", "routineId": id, "startedAt": RFC3339.format(at), "finishedAt": RFC3339.format(at + 42), "status": "ok",
         "scheduledFor": RFC3339.format(at), "trigger": "schedule"]
    }

    private func runs(_ id: String, now: Date = Date()) -> [[String: Any]] { times(id, now - 15 * 86_400, now).suffix(10).reversed().map { run(id, at: $0) } }

    /// As the server does it: more than twelve runs on a day are one band.
    private func week(bot: String?, start: String?, now: Date = Date()) -> [String: Any] {
        var first = calendar.startOfDay(for: now)
        if let p = start?.split(separator: "-").compactMap({ Int($0) }), p.count == 3 {
            first = calendar.date(from: DateComponents(year: p[0], month: p[1], day: p[2])) ?? first
        }
        let days = (0...7).compactMap { calendar.date(byAdding: .day, value: $0, to: first) }
        var marks: [[String: Any]] = [], bands: [[String: Any]] = []
        for r in get["/api/routines"] as? [[String: Any]] ?? [] where bot == nil || r["botId"] as? String == bot {
            let id = r["id"] as? String ?? ""
            for (from, to) in zip(days, days.dropFirst()) {
                let all = times(id, from, to)
                for (past, list) in [(true, all.filter { $0 < now }), (false, all.filter { $0 >= now })] {
                    if all.count > 12, let a = list.first, let b = list.last {
                        bands.append(["routineId": id, "first": RFC3339.format(a), "last": RFC3339.format(b), "count": list.count,
                                      "everySeconds": Int(all[1].timeIntervalSince(all[0])), "past": past, "failed": 0])
                    } else {
                        marks += list.map { ["routineId": id, "at": RFC3339.format($0)].merging(past ? ["run": run(id, at: $0)] : [:] as [String: Any]) { $1 } }
                    }
                }
            }
        }
        return ["from": RFC3339.format(days[0]), "to": RFC3339.format(days[7]), "timezone": calendar.timeZone.identifier, "runs": marks, "bands": bands]
    }
}

/// Brings the requests of the app to `DemoServer`. Nothing leaves the device.
nonisolated struct DemoTransport: HTTPTransport {
    let server: DemoServer

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        guard let url = request.url, let parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
              let ok = HTTPURLResponse(url: url, statusCode: 200, httpVersion: nil, headerFields: ["Content-Type": "application/json"]) else { throw Demo.refusal }
        return (try await server.answer(request.httpMethod ?? "GET", parts.path, query: parts.queryItems ?? [], body: request.httpBody), ok)
    }
}
