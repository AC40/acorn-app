import Foundation
import AcornKit

/// Meetings for previews and tests, with their times moved to the real now:
/// the live call began minutes ago, "tomorrow" is tomorrow.
public nonisolated enum MeetingFixtures {
    /// The time the JSON was written for (Tools/make-meeting-fixtures.py).
    static let writtenFor = RFC3339.parse("2026-12-17T09:41:00Z")!

    public static func data(_ name: String, now: Date = Date()) -> Data {
        let shift = now.timeIntervalSince(writtenFor)
        let text = String(decoding: Fixtures.data(name), as: UTF8.self)
        return Data(text.replacing(/[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9:.]+Z/) { m in
            RFC3339.parse(String(m.0)).map { RFC3339.format($0.addingTimeInterval(shift)) } ?? String(m.0)
        }.utf8)
    }

    public static func decode<T: Decodable>(_ type: T.Type, _ name: String) -> T {
        do { return try AcornJSON.decoder.decode(T.self, from: data(name)) } catch { fatalError("Fixture \(name).json does not decode as \(T.self): \(error)") }
    }

    public static var meetings: [Meeting] { decode(MeetingPage.self, "meetings").meetings }
    public static func meeting(_ id: String) -> Meeting { meetings.first { $0.id == id }! }
    public static var setup: MeetingSetup { decode(MeetingSetup.self, "meeting-setup") }

    /// A transcript as long as three hours of talk.
    public static func longTranscript(_ count: Int = 3000) -> MeetingSegments {
        let base = decode(MeetingSegments.self, "meeting-transcript").segments
        return MeetingSegments(segments: (0..<count).map { i in
            var s = base[i % base.count]
            s.id = "x\(i)"
            s.startMs = i * 3600
            s.endMs = s.startMs + 3300
            return s
        }, rev: count)
    }

    /// The cards of a chat, one for each state a meeting goes through.
    public static var cards: [MeetingCardData] {
        ["mtg_waiting", "mtg_live", "mtg_processing", "mtg_kitchen", "mtg_failed"].map { id in
            let m = meeting(id)
            return MeetingCardData(meetingId: m.id, title: m.title, platform: m.platform, source: m.source, state: m.state, detail: m.detail, startedAt: m.startedAt,
                                   durationMs: m.durationMs, summary: m.notes.summary, actions: m.notes.actions.count, problem: m.problem)
        }
    }

    /// The answer to a request under `/api/meetings`, nil for another path.
    static func answer(_ method: String, _ path: String, query: [URLQueryItem], body: Data?, fresh: Bool) -> (Data, Int)? {
        guard path == "/api/meetings" || path.hasPrefix("/api/meetings/") else { return nil }
        let parts = path.split(separator: "/").dropFirst(2).map(String.init)
        func json(_ o: Any) -> Data { (try? JSONSerialization.data(withJSONObject: o)) ?? Data() }
        let body = body.flatMap { try? JSONSerialization.jsonObject(with: $0) as? [String: Any] } ?? [:]
        let all = fresh ? [] : ((try? JSONSerialization.jsonObject(with: data("meetings"))) as? [String: Any])?["meetings"] as? [[String: Any]] ?? []
        func missing() -> (Data, Int) { (Data(#"{"error":{"code":"not_found","message":"This meeting is gone."}}"#.utf8), 404) }
        func q(_ name: String) -> String? { query.first { $0.name == name }?.value }
        switch parts.first {
        case nil where method == "GET":
            if let text = q("q") {
                let hits: [[String: Any]] = all.compactMap { m in
                    guard let title = m["title"] as? String, let r = title.range(of: text, options: .caseInsensitive) else { return nil }
                    return ["meeting": m, "field": "title", "snippet": title.replacingCharacters(in: r, with: "[[\(title[r])]]")]
                }
                let said = all.first { $0["id"] as? String == "mtg_kitchen" }.map { m -> [[String: Any]] in
                    [["meeting": m, "field": "transcript", "snippet": "Then take the [[light]] one. Twenty millimetres is enough", "atMs": 104_000]]
                } ?? []
                return (json(["hits": hits + ("light".hasPrefix(text.lowercased()) ? said : []), "more": false]), 200)
            }
            let bot = q("botId")
            let list = q("before") != nil ? [] : all.filter { bot == nil || $0["botId"] as? String == bot }.map { m in
                var m = m
                if var n = m["notes"] as? [String: Any] { n["markdown"] = ""; m["notes"] = n }
                return m
            }
            return (json(["meetings": list, "more": false]), 200)
        case nil, "recordings":
            var m = all.first { $0["id"] as? String == "mtg_waiting" } ?? [:]
            m["id"] = "mtg_new"
            m["title"] = body["title"] ?? "New call"
            m["createdAt"] = RFC3339.format(Date())
            m["updatedAt"] = RFC3339.format(Date())
            if let s = body["source"] { m["source"] = s; m["state"] = "live" }
            return (json(m), 201)
        case "upcoming":
            if parts.count > 1 {
                let e = ((try? JSONSerialization.jsonObject(with: data("meetings-upcoming"))) as? [String: Any])?["events"] as? [[String: Any]] ?? []
                guard var one = e.first(where: { $0["id"] as? String == parts[1] }) else { return missing() }
                for (k, v) in body { one[k] = v }
                return (json(one), 200)
            }
            return fresh ? (Data(#"{"events":[],"sources":[]}"#.utf8), 200) : (data("meetings-upcoming"), 200)
        case "setup", "settings", "joiner", "cal", "feeds":
            if method == "DELETE" { return (Data(), 204) }
            var s = (try? JSONSerialization.jsonObject(with: data("meeting-setup"))) as? [String: Any] ?? [:]
            if parts[0] == "settings", var now = s["settings"] as? [String: Any] {
                for (k, v) in body { now[k] = v }
                s["settings"] = now
            }
            if fresh {
                s["joiner"] = ["state": "not_set_up", "canInstall": true, "command": "acorn meetings setup"]
                s["feeds"] = []
                s["storage"] = ["bytes": 0, "meetings": 0]
            }
            return (json(s), 200)
        default:
            guard var m = all.first(where: { $0["id"] as? String == parts[0] }) else { return missing() }
            if parts.count == 1 {
                if method == "DELETE" { return (Data(), 204) }
                if let t = body["title"] { m["title"] = t }
                return (json(m), 200)
            }
            if parts[1] == "transcript" {
                if q("after") != nil { return (Data(#"{"segments":[],"removed":[],"rev":0}"#.utf8), 200) }
                switch parts[0] {
                case "mtg_live": return (data("meeting-live"), 200)
                case "mtg_kitchen", "mtg_captions", "mtg_file", "mtg_slack", "mtg_cal": return (data("meeting-transcript"), 200)
                default: return (Data(#"{"segments":[],"removed":[],"rev":0}"#.utf8), 200)
                }
            }
            if parts[1] == "export" { return (Data("# \(m["title"] as? String ?? "")\n".utf8), 200) }
            if method == "DELETE" || parts[1] == "segments" && method == "POST" { return (Data(), 204) }
            return (json(m), 200)
        }
    }
}
