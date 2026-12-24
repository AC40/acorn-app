import Testing
import Foundation
@testable import AcornKit
import AcornFixtures

@Suite("Meetings")
@MainActor
struct MeetingTests {
    func event(_ type: String, _ data: String) throws -> ServerEvent {
        try AcornJSON.decoder.decode(EventEnvelope.self, from: Data(#"{"type":"\#(type)","seq":1,"data":\#(data)}"#.utf8)).event
    }
    static func json(_ id: String, state: String = "done", minute: Int = 0, extra: String = "") -> String {
        #"{"id":"\#(id)","title":"Call \#(id)","state":"\#(state)","createdAt":"2026-12-22T10:00:00Z","updatedAt":"2026-12-22T10:0\#(minute):00Z"\#(extra)}"#
    }
    func store() -> AcornStore { AcornStore(account: Fixtures.account, transport: FixtureTransport()) }

    // MARK: Decoding

    @Test func fixturesDecode() {
        #expect(MeetingFixtures.meetings.count == 11)
        #expect(MeetingFixtures.decode(UpcomingMeetings.self, "meetings-upcoming").events.count == 4)
        #expect(MeetingFixtures.setup.joiner.seats.total == 2)
        #expect(MeetingFixtures.decode(MeetingSegments.self, "meeting-transcript").segments.count == 46)
        #expect(MeetingFixtures.meeting("mtg_live").elapsed() > 700)
    }

    @Test func whatTheServerAddedLaterDecodes() throws {
        let a = try AcornJSON.decoder.decode([MeetingAction].self, from: Data(#"[{"id":"a","text":"Call","given":true},{"id":"b","text":"Write"}]"#.utf8))
        #expect(a.map(\.given) == [true, false])
        let s = try AcornJSON.decoder.decode(MeetingSetup.self, from: Data(#"{"settings":{"allBotsRead":true},"cal":{"connected":true,"problem":{"code":"cal_key","message":"Cal.com refused the key.","hint":"Make a new one.","canRetry":false}},"feeds":[{"id":"f","kind":"feed","name":"Work","problem":"The address gives no calendar."}]}"#.utf8))
        #expect(s.settings.allBotsRead)
        #expect(s.cal.problem == "Cal.com refused the key. Make a new one.")
        #expect(s.feeds.first?.problem == "The address gives no calendar.")
        #expect(!MeetingSettings().allBotsRead && MeetingSettings().waitMinutes == 10 && MeetingSettings().autoJoinOnly == .withOthers)
        #expect(MeetingSettingsPatch(allBotsRead: true).applied(to: MeetingSettings()).allBotsRead)
        let patch = try JSONSerialization.jsonObject(with: AcornJSON.encoder.encode(MeetingSettingsPatch(allBotsRead: true))) as? [String: Bool]
        #expect(patch == ["allBotsRead": true])
    }

    @Test func theUsersOwnOpenActionsComeFirst() {
        let list = [MeetingAction(id: "a", text: "", owner: "Jonas"), MeetingAction(id: "b", text: "", owner: "Sam", done: true, mine: true),
                    MeetingAction(id: "c", text: "", owner: "Sam", mine: true), MeetingAction(id: "d", text: "")]
        #expect(list.ownFirst.map(\.id) == ["c", "a", "b", "d"])
        #expect(list[2].shownOwner == "You" && list[0].shownOwner == "Jonas")
    }

    /// Only a recording can be given up, and a bot's call can only be left.
    @Test func whatCanBeEnded() throws {
        func m(_ source: String, _ state: String) throws -> Meeting { try AcornJSON.decoder.decode(Meeting.self, from: Data(Self.json("m", state: state, extra: #","source":"\#(source)""#).utf8)) }
        let mac = try m("mac", "live"), room = try m("room", "paused"), over = try m("room", "done"), bot = try m("bot", "live")
        #expect(mac.isRecordingNow && !mac.canLeave)
        #expect(room.isRecordingNow && !over.isRecordingNow)
        #expect(!bot.isRecordingNow && bot.canLeave)
    }

    @Test func aSmallOrStrangeAnswerStillDecodes() throws {
        let m = try AcornJSON.decoder.decode(Meeting.self, from: Data(#"{"id":"m","createdAt":"2026-12-22T10:00:00Z","updatedAt":"2026-12-22T10:00:00Z","source":"hologram","platform":null,"speakers":null,"notes":{"state":"odd"}}"#.utf8))
        #expect(m.title.isEmpty && m.platform == .none && m.notes.state == .none && m.speakers.isEmpty)
        // One bad meeting does not take the list with it.
        let page = try AcornJSON.decoder.decode(MeetingPage.self, from: Data(#"{"meetings":[{"id":4},\#(Self.json("a"))],"more":true}"#.utf8))
        #expect(page.meetings.map(\.id) == ["a"] && page.more)
        let setup = try AcornJSON.decoder.decode(MeetingSetup.self, from: Data(#"{"joiner":{"state":"installing","progress":0.4,"step":"Getting the program"},"cal":{"connected":false,"problem":{"code":"x","message":"Wrong key."}}}"#.utf8))
        #expect(setup.joiner.state == .installing && setup.joiner.progress == 0.4 && setup.cal.problem == "Wrong key.")
    }

    @Test func theCardIsATypedItem() throws {
        let item = try AcornJSON.decoder.decode(Item.self, from: Data(#"{"id":"i","threadId":"t","seq":1,"kind":"meeting","author":{"type":"bot"},"createdAt":"2026-12-17T09:41:00Z","updatedAt":"2026-12-17T09:41:00Z","status":"done","data":{"meetingId":"m1","title":"Sync","state":"done","summary":"All good","actions":2}}"#.utf8))
        guard case .meeting(let d) = item.payload else { Issue.record("not a meeting"); return }
        #expect(d.meetingId == "m1" && d.actions == 2 && d.state == .done)
        #expect(AcornStore.isNews(item) && AcornStore.preview(for: item) == "Meeting: Sync")
        #expect(MeetingFixtures.cards.count == 5)
    }

    @Test func aCalendarThatWasNeverConnectedIsNotBroken() {
        let new = MeetingCalendar(id: "device", kind: .device, name: "Mac", problem: "No device offers Calendar yet.")
        let asleep = MeetingCalendar(id: "device", kind: .device, name: "Mac", readAt: Date(timeIntervalSinceNow: -3600), problem: "Not connected.")
        let gone = MeetingCalendar(id: "device", kind: .device, name: "Mac", readAt: Date(timeIntervalSinceNow: -90000), problem: "No access.")
        let feed = MeetingCalendar(id: "f", kind: .feed, name: "Work", problem: "The address gives no calendar.")
        #expect(!new.isConnected && !new.isBroken && !asleep.isBroken)
        #expect(gone.isBroken && feed.isConnected && feed.isBroken)
    }

    @Test func aPauseIsNotPartOfTheTime() throws {
        let start = Date(timeIntervalSince1970: 1_800_000_000)
        var m = Meeting(id: "m", title: "", state: .live, startedAt: start, createdAt: start)
        m.pausedMs = 60_000
        #expect(m.elapsed(at: start.addingTimeInterval(70)) == 10)
        m.state = .paused
        m.durationMs = 7000
        #expect(m.elapsed(at: start.addingTimeInterval(500)) == 7)
        let old = try AcornJSON.decoder.decode(Meeting.self, from: Data(Self.json("m", state: "live").utf8))
        #expect(old.pausedMs == nil)
    }

    @Test func aCancelledCallIsInThePast() {
        let now = Date()
        var m = Meeting(id: "m", title: "", state: .cancelled, joinAt: now.addingTimeInterval(7200), endedAt: now, createdAt: now.addingTimeInterval(-60))
        #expect(m.date == now)
        m.state = .scheduled
        #expect(m.date == m.joinAt)
    }

    @Test func links() {
        for l in [DeepLink.meeting("m1"), .meeting("m1", atMs: 61_000), .meetings] { #expect(DeepLink(url: l.url) == l) }
        #expect(DeepLink(url: URL(string: "acorn://meeting/m1?at=x")!) == .meeting("m1"))
        #expect(MeetingLink.platform(of: "Join: https://meet.google.com/abc-defg-hij.") == .meet)
        #expect(MeetingLink.platform(of: "meet.google.com/abc-defg-hij") == .meet)
        #expect(MeetingLink.platform(of: "https://us02web.zoom.us/j/123?pwd=x") == .zoom)
        #expect(MeetingLink.platform(of: "https://teams.live.com/meet/1") == .teams)
        #expect(MeetingLink.platform(of: "https://app.cal.com/video/x") == .cal)
        #expect(MeetingLink.platform(of: "https://eur01.safelinks.protection.outlook.com/?url=https%3A%2F%2Fteams.live.com%2Fmeet%2F1&data=x") == .teams)
        #expect(MeetingLink.isOther("https://example.com/hello"))
        #expect(!MeetingLink.isOther("https://meet.google.com/abc-defg-hij") && !MeetingLink.isOther("https://exam") && !MeetingLink.isOther("hello"))
        #expect(MeetingLink.platform(of: "https://notzoom.us.example.com/x") == .none && MeetingLink.platform(of: "hello") == .none)
    }

    @Test func times() {
        #expect(MeetingTime.clock(ms: 247_900) == "4:07" && MeetingTime.clock(ms: 3_847_000) == "1:04:07")
        #expect(MeetingTime.length(ms: 42 * 60_000) == "42 min" && MeetingTime.length(ms: 65 * 60_000) == "1 h 5 min" && MeetingTime.length(ms: 30_000) == "30 s")
        #expect(MeetingTime.spoken(ms: 61_000) == "1 minute 1 second")
        let parts = MeetingHit(meeting: MeetingFixtures.meetings[0], field: .notes, snippet: "a [[b]] c [[d]]").parts
        #expect(parts.map(\.text) == ["a ", "b", " c ", "d"] && parts.map(\.isMatch) == [false, true, false, true])
    }

    // MARK: The store

    @Test func listGroupsAndEvents() async throws {
        let s = store(), m = s.meetings
        await m.load()
        #expect(m.now.map(\.id) == ["mtg_live", "mtg_waiting"] && m.planned.map(\.id) == ["mtg_planned"])
        #expect(m.past.first?.id == "mtg_processing")
        s.apply(try event("meeting.updated", Self.json("x", state: "live", minute: 5)))
        // An older word that comes late does not count.
        s.apply(try event("meeting.updated", Self.json("x", state: "joining", minute: 3)))
        #expect(m.meeting("x")?.state == .live)
        s.apply(try event("meeting.deleted", #"{"id":"x"}"#))
        #expect(m.meeting("x") == nil && m.deleted == ["x"])
        m.upsert(try AcornJSON.decoder.decode(Meeting.self, from: Data(Self.json("x", minute: 6).utf8)))
        #expect(m.meeting("x") == nil)
        // Restored from the deleted things.
        s.apply(try event("meeting.updated", Self.json("x", minute: 7)))
        #expect(m.meeting("x") != nil && m.deleted.isEmpty)
    }

    @Test func notesStayWhenAnEventComesWithoutThem() async throws {
        let s = store(), m = s.meetings
        await m.load()
        #expect(m.markdown(of: "mtg_kitchen") == nil && m.isStale(m.meeting("mtg_kitchen")!))
        try await m.open("mtg_kitchen")
        #expect(m.markdown(of: "mtg_kitchen")?.contains("oak fronts") == true)
        var e = m.meeting("mtg_kitchen")!
        e.notes.markdown = ""
        e.updatedAt += 5
        s.apply(.meetingUpdated(e))
        #expect(m.meeting("mtg_kitchen")!.notes.markdown.contains("oak fronts") && !m.isStale(e))
        e.notes.updatedAt = Date()
        e.updatedAt += 5
        s.apply(.meetingUpdated(e))
        #expect(m.isStale(e))
    }

    @Test func transcriptCatchesUp() async throws {
        let api = Scripted()
        let s = AcornStore(account: Fixtures.account, transport: api)
        func seg(_ id: String, _ ms: Int, _ text: String = "a") -> MeetingSegment { MeetingSegment(id: id, speakerId: "s1", startMs: ms, endMs: ms + 5, text: text) }
        api.answers["/api/meetings/m/transcript"] = [
            #"{"segments":[{"id":"b","speakerId":"s1","startMs":20,"endMs":30,"text":"two","final":true},{"id":"a","speakerId":"s1","startMs":10,"endMs":20,"text":"one","final":true}],"rev":4,"removed":[]}"#,
            #"{"segments":[{"id":"d","speakerId":"s1","startMs":40,"endMs":50,"text":"four","final":true}],"rev":7,"removed":["a"]}"#,
        ]
        let l = s.meetings.transcript("m")
        await l.load()
        #expect(l.segments.map(\.id) == ["a", "b"] && l.rev == 4)
        s.apply(.meetingSegments(MeetingSegments(meetingId: "m", segments: [seg("c", 30), seg("b", 20, "zwei")], rev: 5)))
        #expect(l.segments.map(\.id) == ["a", "b", "c"] && l.segments[1].text == "zwei")
        s.apply(.meetingSegments(MeetingSegments(meetingId: "m", segments: [seg("old", 1)], rev: 5)))
        #expect(l.segments.count == 3)
        // One was missed: it asks for what came after the last known one.
        s.apply(.meetingSegments(MeetingSegments(meetingId: "m", segments: [], rev: 7)))
        while l.rev != 7 { try await Task.sleep(for: .milliseconds(5)) }
        #expect(l.segments.map(\.id) == ["b", "c", "d"])
        #expect(api.queries.last == "after=5")
    }

    /// A page that changes its layout ends the task of the old view while the new one already waits.
    @Test func aViewThatGoesAwayDoesNotStopTheRead() async throws {
        let api = Scripted()
        api.delay = .milliseconds(80)
        api.answers["/api/meetings/m/transcript"] = [#"{"segments":[{"id":"a","speakerId":"s1","startMs":10,"endMs":20,"text":"one","final":true}],"rev":1,"removed":[]}"#]
        let l = AcornStore(account: Fixtures.account, transport: api).meetings.transcript("m")
        let old = Task { await l.load() }
        while !l.isLoading { try await Task.sleep(for: .milliseconds(2)) }
        old.cancel()
        await old.value
        #expect(l.error == nil && l.segments.map(\.id) == ["a"])
    }

    @Test func theLineAtATime() {
        let list = MeetingFixtures.longTranscript().segments
        #expect(MeetingLines.index(at: 0, in: list) == 0 && MeetingLines.index(at: 3_599, in: list) == 0 && MeetingLines.index(at: 3_600, in: list) == 1)
        #expect(MeetingLines.index(at: 99_999_999, in: list) == 2999 && MeetingLines.index(at: 5, in: []) == nil)
    }

    @Test func aRefusedChangeGoesBack() async throws {
        let api = Scripted()
        api.status = 500
        let s = AcornStore(account: Fixtures.account, transport: api)
        s.apply(.meetingUpdated(MeetingFixtures.meeting("mtg_kitchen")))
        await #expect(throws: AcornError.self) { try await s.meetings.rename("mtg_kitchen", title: "New") }
        #expect(s.meetings.meeting("mtg_kitchen")?.title == "Kitchen plans with Mira and Jonas")
        await #expect(throws: AcornError.self) { try await s.meetings.deleteAction("mtg_kitchen", "a1") }
        #expect(s.meetings.meeting("mtg_kitchen")?.notes.actions.count == 3)
    }

    @Test func readsWithoutAConnection() async throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: dir) }
        let online = MeetingStore(api: store().api, directory: dir)
        await online.load()
        await online.loadUpcoming()
        await online.loadSetup()
        try await online.open("mtg_kitchen")
        await online.transcript("mtg_kitchen").load()
        online.saveNow()
        let dead = Scripted()
        dead.offline = true
        let offline = MeetingStore(api: APIClient(baseURL: Fixtures.serverURL, transport: dead), directory: dir)
        await offline.load()
        #expect(offline.meetings.count == 11 && offline.upcoming.count == 4 && offline.setup != nil && offline.error?.isConnectivity == true)
        #expect(offline.transcript("mtg_kitchen").segments.count == 46)
        offline.restoreText("mtg_kitchen")
        #expect(offline.markdown(of: "mtg_kitchen")?.contains("oak fronts") == true)
    }

    // MARK: Upload

    func file(_ bytes: Int) throws -> URL {
        let url = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString + ".m4a")
        try Data((0..<bytes).map { UInt8(truncatingIfNeeded: $0 / 1000) }).write(to: url)
        return url
    }

    @Test func uploadGoesOnWhereItStopped() async throws {
        let url = try file(5_000_000)
        defer { try? FileManager.default.removeItem(at: url) }
        let server = AudioServer()
        // An earlier try left something, one piece gets lost, and the server once has less than thought.
        server.data["mix"] = try Data(contentsOf: url).prefix(1_000_000)
        server.breaks = [2]
        server.forgets = [4]
        let api = APIClient(baseURL: Fixtures.serverURL, transport: server)
        let seen = Seen()
        let size = try await api.uploadAudio("m", part: .mix, file: url, contentType: "audio/mp4", pause: { _ in }, progress: { seen.add($0) })
        let sent = try Data(contentsOf: url)
        #expect(size == 5_000_000 && server.data["mix"] == sent)
        #expect(seen.values.last == 1 && server.type == "audio/mp4")
    }

    @Test func uploadGivesUpOnARefusal() async throws {
        let url = try file(10)
        defer { try? FileManager.default.removeItem(at: url) }
        let api = Scripted()
        api.status = 507
        api.answers["/api/meetings/m/audio/mix"] = [#"{"error":{"code":"disk_full","message":"The server's disk is full."}}"#]
        await #expect(throws: AcornError.self) {
            try await APIClient(baseURL: Fixtures.serverURL, transport: api).uploadAudio("m", part: .mix, file: url, contentType: "audio/mp4", pause: { _ in })
        }
    }

    // MARK: Recording

    @Test func aRecordingReachesTheServer() async throws {
        let server = AudioServer(), s = AcornStore(account: Fixtures.account, transport: server)
        let desk = RecordingDesk(directory: nil), rec = FakeRecorder()
        desk.wait = { _ in }
        desk.attach(s)
        desk.recorder = rec
        await desk.start(.room, title: "Talk")
        #expect(desk.isRecording && desk.current?.phase == .recording)
        rec.say("Hello")
        while server.lines.isEmpty { try await Task.sleep(for: .milliseconds(20)) }
        #expect(server.lines.contains("Hello"))
        rec.file = try file(3_000_000)
        desk.stop()
        while desk.lastSent == nil { try await Task.sleep(for: .milliseconds(20)) }
        #expect(server.finished?.contains(#""mix":3000000"#) == true && desk.jobs.isEmpty && rec.discarded.count == 1 && !desk.isRecording)
    }

    @Test func aRefusedPermissionLeavesNothing() async throws {
        let server = AudioServer(), desk = RecordingDesk(directory: nil), rec = FakeRecorder()
        let s = AcornStore(account: Fixtures.account, transport: server)
        rec.refuses = true
        desk.attach(s)
        desk.recorder = rec
        #expect(await desk.start(.room) == nil)
        #expect(desk.problem?.message == "No microphone." && desk.jobs.isEmpty && !desk.isRecording && server.made == 0)
    }

    @Test func aCrashLeavesAnUnfinishedRecording() async throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: dir) }
        let server = AudioServer(), s = AcornStore(account: Fixtures.account, transport: server)
        let rec = FakeRecorder()
        do {
            let desk = RecordingDesk(directory: dir)
            desk.attach(s)
            desk.recorder = rec
            await desk.start(.room, title: "Talk")
        }
        let again = FakeRecorder()
        again.stored = rec.stored
        again.file = try file(2000)
        let desk = RecordingDesk(directory: dir)
        desk.wait = { _ in }
        desk.attach(s)
        desk.recorder = again
        #expect(desk.visible.map(\.phase) == [.unfinished] && desk.visible[0].title == "Talk")
        desk.finish(desk.visible[0])
        while desk.lastSent == nil { try await Task.sleep(for: .milliseconds(20)) }
        #expect(desk.jobs.isEmpty && server.data["mix"]?.count == 2000)
    }

    @Test func aFileWaitsForTheServer() async throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        defer { try? FileManager.default.removeItem(at: dir) }
        let server = AudioServer(), s = AcornStore(account: Fixtures.account, transport: server)
        let desk = RecordingDesk(directory: dir)
        desk.wait = { _ in }
        desk.attach(s)
        server.refuses = true
        let url = try file(500)
        let job = try desk.add(file: url, title: "Old tape", contentType: "audio/mpeg", durationMs: 9000, recordedAt: nil)
        try FileManager.default.removeItem(at: url)
        while !{ if case .failed = job.phase { true } else { false } }() { try await Task.sleep(for: .milliseconds(10)) }
        server.refuses = false
        desk.retry(job)
        while desk.lastSent == nil { try await Task.sleep(for: .milliseconds(10)) }
        #expect(server.data["mix"]?.count == 500 && server.type == "audio/mpeg")
        #expect(try FileManager.default.contentsOfDirectory(atPath: dir.path) == ["jobs.json"])
    }
}

// MARK: - Stand-ins

final class Seen: @unchecked Sendable {
    private let lock = NSLock()
    private var list: [Double] = []
    func add(_ v: Double) { lock.withLock { list.append(v) } }
    var values: [Double] { lock.withLock { list } }
}

/// Gives prepared answers, in order; the last one stays.
final class Scripted: HTTPTransport, @unchecked Sendable {
    var answers: [String: [String]] = [:]
    var status = 200
    var offline = false
    var delay: Duration?
    var queries: [String] = []
    private let lock = NSLock()

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        if offline { throw URLError(.notConnectedToInternet) }
        if let delay { try await Task.sleep(for: delay) }
        return lock.withLock {
            queries.append(request.url!.query ?? "")
            let path = request.url!.path
            let text = answers[path]?.first ?? "{}"
            if let n = answers[path]?.count, n > 1 { answers[path]!.removeFirst() }
            return (Data(text.utf8), HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: nil)!)
        }
    }
}

/// Takes audio as the server does.
final class AudioServer: HTTPTransport, @unchecked Sendable {
    var data: [String: Data] = [:]
    var breaks: Set<Int> = [], forgets: Set<Int> = []
    var type: String?, finished: String?, lines = "", made = 0
    var refuses = false
    private var puts = 0
    private let lock = NSLock()

    func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
        try lock.withLock {
            func answer(_ s: String, _ status: Int = 200) -> (Data, HTTPURLResponse) {
                (Data(s.utf8), HTTPURLResponse(url: request.url!, statusCode: status, httpVersion: nil, headerFields: nil)!)
            }
            if refuses { return answer(#"{"error":{"code":"disk_full","message":"The server's disk is full."}}"#, 507) }
            let path = request.url!.path
            let body = String(decoding: request.httpBody ?? Data(), as: UTF8.self)
            let q = Dictionary(uniqueKeysWithValues: (URLComponents(url: request.url!, resolvingAgainstBaseURL: false)?.queryItems ?? []).map { ($0.name, $0.value ?? "") })
            let meeting = #"{"id":"m","title":"Talk","state":"live","createdAt":"2026-12-22T10:00:00Z","updatedAt":"2026-12-22T10:00:00Z"}"#
            if path.hasSuffix("/recordings") { made += 1; return answer(meeting, 201) }
            if path.hasSuffix("/segments") { lines += body; return answer("", 204) }
            if path.hasSuffix("/finish") { finished = body; return answer(meeting) }
            guard path.contains("/audio/") else { return answer("{}") }
            let part = request.url!.lastPathComponent
            if q["state"] == "1" { return answer(#"{"received":\#(data[part]?.count ?? 0)}"#) }
            puts += 1
            if breaks.contains(puts) { throw URLError(.networkConnectionLost) }
            if forgets.contains(puts) { data[part] = data[part]?.prefix(100) }
            let have = data[part]?.count ?? 0
            guard Int(q["offset"]!) == have else { return answer(#"{"error":{"code":"wrong_offset","message":"no","details":{"received":\#(have)}}}"#, 409) }
            type = request.value(forHTTPHeaderField: "Content-Type")
            data[part, default: Data()].append(request.httpBody!)
            return answer(#"{"received":\#(data[part]!.count)}"#)
        }
    }
}

@MainActor
final class FakeRecorder: MeetingRecording {
    var sources: Set<RecordingSource> = [.mac, .room]
    var state = RecordingState.idle
    var levels = RecordingLevels()
    var elapsed: TimeInterval = 0
    var warning: String?
    let output: AsyncStream<RecordingOutput>
    private let out: AsyncStream<RecordingOutput>.Continuation
    var refuses = false
    var file: URL?
    var stored: [StoredRecording] = []
    var discarded: [String] = []
    var call: DetectedCall?
    var offersCalls = true
    private var id = ""

    init() { (output, out) = AsyncStream.makeStream() }
    func permission(_ p: RecordingPermission) -> RecordingPermission.Status { refuses ? .denied : .allowed }
    func openSettings(for p: RecordingPermission) {}
    func start(source: RecordingSource, meetingId: String, language: String?, app: String?) async {
        if refuses { state = .failed("No microphone."); return }
        id = meetingId
        state = .recording
        stored.append(StoredRecording(id: id, source: source, startedAt: Date(), durationMs: 4000))
    }
    func pause() { state = .paused }
    func resume() { state = .recording }
    func stop() {
        state = .idle
        Task { out.yield(.finished(try await close(id))) }
    }
    func say(_ text: String) { out.yield(.segments(meetingId: id, [RecordedSegment(key: "1", startMs: 0, endMs: 900, speaker: .me, text: text, final: true)])) }
    func close(_ id: String) async throws -> FinishedRecording {
        FinishedRecording(meetingId: id, files: file.map { [RecordedFile(part: .mix, url: $0)] } ?? [], durationMs: 4000, endedAt: Date())
    }
    func discard(_ id: String) { discarded.append(id); stored.removeAll { $0.id == id } }
    func dismissCall() { call = nil }
}
